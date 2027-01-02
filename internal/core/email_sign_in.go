package core

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/appattest"
	"github.com/useopendesk/opendesk/internal/core/oauthgrant"
	"github.com/useopendesk/opendesk/internal/crypto"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/displayname"
	"github.com/useopendesk/opendesk/internal/emails"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/ids"
	"github.com/useopendesk/opendesk/internal/jobs"
)

// Email sign-in (contracts/api.md "Sign in by email"): one email with a six-digit code and a
// link. The code works only with the secret the asking browser was given; the link works
// anywhere. Both prove the address, so an unknown address can become an account.
const (
	emailSignInTTL = 10 * time.Minute
	// emailSignUpTTL is how long a proven address without an account may take to create one.
	emailSignUpTTL = 30 * time.Minute
	// codeAttempts bounds guesses at one six-digit code, and with the limits on asking for
	// one, at an address.
	codeAttempts        = 5
	emailCodePerIP      = 20
	emailCodePerAddress = 5
	emailCodePerDay     = 20
	emailVerifyPerIP    = 60
)

// errCodeExpired answers a code or link that can no longer work.
var errCodeExpired = httpx.E(400, "code_expired", "This code has expired. Ask for a new one.")

func errWrongCode() *httpx.Error {
	return httpx.E(400, "invalid_code", "That code is not right. Check it and try again.")
}

func errEmailSignInOff() *httpx.Error {
	return httpx.E(404, "email_sign_in_off", "This server does not sign people in by email.")
}

// newCode returns a uniformly random six-digit code.
func newCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// codeHash is the stored form of a short code. It is keyed and bound to its row, because a
// plain hash of six digits is as good as the digits.
func (s *svc) codeHash(id uuid.UUID, code string) []byte {
	m := hmac.New(sha256.New, append([]byte("email-code:"), s.d.Cfg.AuthSecret...))
	m.Write(id[:])
	m.Write([]byte(cleanCode(code)))
	return m.Sum(nil)
}

// cleanCode drops what people add when they type or read out a code.
func cleanCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, code)
}

type emailCodeStartBody struct {
	Email          string          `json:"email" maxLength:"320"`
	RedirectTo     string          `json:"redirect_to,omitempty" maxLength:"1000" doc:"App path to continue to after signing in"`
	TurnstileToken string          `json:"turnstile_token,omitempty" maxLength:"4096"`
	AppAttest      *appAttestProof `json:"app_attest,omitempty" doc:"Native requests: an App Attest proof (action login) in place of turnstile_token"`
}

type emailCodeStarted struct {
	Session   string `json:"session" doc:"Kept by the caller: the code works only together with it"`
	ExpiresIn int    `json:"expires_in" doc:"Seconds the code and the link work for"`
}

type emailCodeVerifyBody struct {
	Session string `json:"session,omitempty" maxLength:"200" doc:"From start, with code"`
	Code    string `json:"code,omitempty" maxLength:"32"`
	Link    string `json:"link,omitempty" maxLength:"200" doc:"The secret of the emailed link, instead of session and code"`
}

func (s *svc) registerEmailSignIn(api huma.API) {
	tags := []string{"Auth"}

	register(s, api, huma.Operation{OperationID: "auth-email-code-start", Method: http.MethodPost, Path: "/v1/auth/email-code/start",
		Summary: "Email a sign-in code", Tags: tags, Security: []map[string][]string{},
		Description: "Emails a six-digit code and a link that sign the address in, or start its account. The answer is the same for every address."},
		func(ctx context.Context, in *struct{ Body emailCodeStartBody }) (*struct {
			CacheControl string `header:"Cache-Control"`
			Body         emailCodeStarted
		}, error) {
			out, err := s.startEmailCode(ctx, &in.Body)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct {
				CacheControl string `header:"Cache-Control"`
				Body         emailCodeStarted
			}{"no-store", *out}, nil
		})

	register(s, api, huma.Operation{OperationID: "auth-email-code-verify", Method: http.MethodPost, Path: "/v1/auth/email-code/verify",
		Summary: "Sign in with an emailed code or link", Tags: tags, Security: []map[string][]string{},
		Description: "Answers like a password sign-in. An address without an account answers signup_required with a signup_token for /v1/auth/email-code/register."},
		func(ctx context.Context, in *struct{ Body emailCodeVerifyBody }) (*authOut, error) {
			return s.verifyEmailCode(ctx, &in.Body)
		})

	register(s, api, huma.Operation{OperationID: "auth-email-code-register", Method: http.MethodPost, Path: "/v1/auth/email-code/register",
		Summary: "Create an account for a proven email address", Tags: tags, Security: []map[string][]string{}},
		func(ctx context.Context, in *struct {
			Body struct {
				SignupToken string `json:"signup_token" maxLength:"200"`
				Name        string `json:"name" maxLength:"200"`
			}
		}) (*authOut, error) {
			return s.registerWithEmail(ctx, in.Body.SignupToken, in.Body.Name)
		})
}

func (s *svc) startEmailCode(ctx context.Context, in *emailCodeStartBody) (*emailCodeStarted, error) {
	if !s.d.Cfg.EmailSignIn {
		return nil, errEmailSignInOff()
	}
	ri := requestInfo(ctx)
	if err := s.limitShared(ctx, "emailcode:ip:"+ri.IP, emailCodePerIP, time.Hour); err != nil {
		return nil, err
	}
	if err := s.humanCheck(ctx, ri, appattest.ActionLogin, in.TurnstileToken, in.AppAttest); err != nil {
		return nil, err
	}
	email := normEmail(in.Email)
	if email == "" {
		return nil, httpx.E(422, "invalid_email", "Enter a valid email address.")
	}
	// Asked for any address alike, so the limit says nothing about who has an account.
	if err := s.limitShared(ctx, "emailcode:email:"+email, emailCodePerAddress, loginWindow); err != nil {
		return nil, err
	}
	if err := s.limitShared(ctx, "emailcode:day:"+email, emailCodePerDay, 24*time.Hour); err != nil {
		return nil, err
	}
	session := crypto.RandomToken(32)
	id := ids.New()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO email_sign_ins (id, email, session_hash, redirect_to, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			id, email, crypto.HashToken(session), safeRedirectPath(s.d.Cfg.AppURL, in.RedirectTo), time.Now().Add(emailSignInTTL)); err != nil {
			return err
		}
		_, err := s.d.Jobs.InsertTx(ctx, tx, emailCodeArgs{ID: id}, &river.InsertOpts{Queue: jobs.QueueEmail, MaxAttempts: 5})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &emailCodeStarted{Session: session, ExpiresIn: int(emailSignInTTL.Seconds())}, nil
}

// emailCodeArgs makes and sends the code of one request. The worker looks the address up,
// so the endpoint takes the same time whether or not it has an account.
type emailCodeArgs struct {
	ID uuid.UUID `json:"id"`
}

func (emailCodeArgs) Kind() string { return "core.email_code" }

type emailCodeWorker struct {
	river.WorkerDefaults[emailCodeArgs]
	s *svc
}

func (w *emailCodeWorker) Work(ctx context.Context, job *river.Job[emailCodeArgs]) error {
	s := w.s
	return s.tx(ctx, func(tx pgx.Tx) error {
		var email string
		err := tx.QueryRow(ctx, `SELECT email FROM email_sign_ins WHERE id = $1 AND used_at IS NULL AND expires_at > now() FOR UPDATE`, job.Args.ID).Scan(&email)
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		known, err := userExists(ctx, tx, email)
		if err != nil {
			return err
		}
		if !known {
			open, err := s.signupOpen(ctx, tx, email)
			if err != nil || !open {
				return err
			}
		}
		code, link := newCode(), crypto.RandomToken(32)
		if _, err := tx.Exec(ctx, `UPDATE email_sign_ins SET code_hash = $2, link_hash = $3, attempts = 0 WHERE id = $1`,
			job.Args.ID, s.codeHash(job.Args.ID, code), crypto.HashToken(link)); err != nil {
			return err
		}
		// The secret goes in the fragment, which browsers send to no server.
		return s.enqueueMail(ctx, tx, email, emails.SignInCode(s.site(), code, s.d.Cfg.AppURL+"/auth/email#"+link))
	})
}

func userExists(ctx context.Context, q db.Querier, email string) (ok bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE email = $1)`, email).Scan(&ok)
	return ok, err
}

// signupOpen reports whether a proven address may open an account: sign-up is on, or an
// invitation waits for it.
func (s *svc) signupOpen(ctx context.Context, q db.Querier, email string) (ok bool, err error) {
	if s.d.Cfg.SignupEnabled {
		return true, nil
	}
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM invitations WHERE email = $1 AND accepted_at IS NULL AND expires_at > now())`, email).Scan(&ok)
	return ok, err
}

// codeRow is a row holding a short code, locked while a guess at it is judged.
type codeRow struct {
	ID       uuid.UUID
	Hash     []byte
	Attempts int
}

// checkCode judges one guess. A wrong one is counted, and the caller must commit it.
func (s *svc) checkCode(ctx context.Context, tx pgx.Tx, r codeRow, code string) (bool, error) {
	if r.Hash != nil && subtle.ConstantTimeCompare(r.Hash, s.codeHash(r.ID, code)) == 1 {
		return true, nil
	}
	_, err := tx.Exec(ctx, `UPDATE email_sign_ins SET attempts = attempts + 1 WHERE id = $1`, r.ID)
	return false, err
}

func (s *svc) verifyEmailCode(ctx context.Context, in *emailCodeVerifyBody) (*authOut, error) {
	if !s.d.Cfg.EmailSignIn {
		return nil, errEmailSignInOff()
	}
	ri := requestInfo(ctx)
	if err := s.limitShared(ctx, "emailcode:verify:"+ri.IP, emailVerifyPerIP, time.Hour); err != nil {
		return nil, err
	}
	var email, redirect string
	var uid uuid.UUID
	var wrong, totp, claimed bool
	var signup string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		const open = `SELECT id, email, redirect_to, code_hash, attempts FROM email_sign_ins WHERE used_at IS NULL AND expires_at > now() AND `
		var r codeRow
		var err error
		if in.Link != "" {
			err = tx.QueryRow(ctx, open+`link_hash = $1 FOR UPDATE`, crypto.HashToken(in.Link)).Scan(&r.ID, &email, &redirect, &r.Hash, &r.Attempts)
		} else {
			err = tx.QueryRow(ctx, open+`session_hash = $1 AND attempts < $2 FOR UPDATE`, crypto.HashToken(in.Session), codeAttempts).
				Scan(&r.ID, &email, &redirect, &r.Hash, &r.Attempts)
		}
		if db.IsNotFound(err) {
			return errCodeExpired
		}
		if err != nil {
			return err
		}
		if in.Link == "" {
			ok, err := s.checkCode(ctx, tx, r, in.Code)
			if err != nil {
				return err
			}
			if !ok {
				wrong = true
				if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&uid); !db.IsNotFound(err) {
					return err
				}
				return nil
			}
		}
		var verified bool
		err = tx.QueryRow(ctx, `SELECT id, totp_enabled, email_verified_at IS NOT NULL FROM users WHERE email = $1 FOR UPDATE`, email).Scan(&uid, &totp, &verified)
		if db.IsNotFound(err) {
			open, err := s.signupOpen(ctx, tx, email)
			if err != nil {
				return err
			}
			if !open {
				return httpx.E(403, "signup_disabled", "Sign up is by invitation only on this instance.")
			}
			signup = crypto.RandomToken(32)
			_, err = tx.Exec(ctx, `UPDATE email_sign_ins SET used_at = now(), signup_hash = $2, expires_at = $3 WHERE id = $1`,
				r.ID, crypto.HashToken(signup), time.Now().Add(emailSignUpTTL))
			return err
		}
		if err != nil {
			return err
		}
		if !verified {
			totp, claimed = false, true
			had, err := s.claimAddress(ctx, tx, uid, ri)
			if err != nil {
				return err
			}
			if had {
				if err := s.notifySecurity(ctx, tx, uid, emails.AddressClaimed, ""); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE email_sign_ins SET used_at = now() WHERE id = $1`, r.ID)
		return err
	})
	switch {
	case err != nil:
		return nil, httpx.Wrap(err)
	case wrong:
		s.loginFailed(ctx, uid, ri, "email")
		return nil, errWrongCode()
	case signup != "":
		return &authOut{CacheControl: "no-store", Body: CoreAuthResult{SignupRequired: true, SignupToken: signup, Email: email, RedirectTo: redirect}}, nil
	}
	if claimed {
		s.disconnect(uid, uuid.Nil)
	}
	return s.completeFirstFactor(ctx, uid, totp, "email", redirect, false, ri)
}

// claimAddress gives an account whose address was never confirmed to the person who just
// proved they own it: what was set up before then to get in stops working. Every way of
// proving an address runs it (an emailed code or link, a password reset, a sign-in provider)
// and sends its own security email; had reports that there was something to remove. The
// caller disconnects the user once tx commits.
func (s *svc) claimAddress(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ri reqInfo) (had bool, err error) {
	if err := tx.QueryRow(ctx, `SELECT password_hash IS NOT NULL OR totp_enabled OR EXISTS (SELECT 1 FROM passkeys WHERE user_id = $1)
		FROM users WHERE id = $1`, uid).Scan(&had); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email_verified_at = now(), password_hash = NULL, password_expires_at = NULL,
		totp_enabled = false, totp_secret_enc = NULL, updated_at = now() WHERE id = $1`, uid); err != nil {
		return false, err
	}
	for _, q := range []string{
		`DELETE FROM totp_recovery_codes WHERE user_id = $1`,
		`DELETE FROM passkeys WHERE user_id = $1`,
		`UPDATE one_time_tokens SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`,
	} {
		if _, err := tx.Exec(ctx, q, uid); err != nil {
			return false, err
		}
	}
	if err := revokeOtherSessions(ctx, tx, uid, uuid.Nil); err != nil {
		return false, err
	}
	p := userPrincipal(uid, ri)
	if _, err := oauthgrant.Revoke(ctx, tx, p, uid, uuid.Nil, uuid.Nil, oauthgrant.ReasonSignedOut); err != nil {
		return false, err
	}
	if _, err := auditUser(ctx, tx, p, uid, "email.claimed", nil); err != nil {
		return false, err
	}
	return had, nil
}

func (s *svc) registerWithEmail(ctx context.Context, token, rawName string) (*authOut, error) {
	ri := requestInfo(ctx)
	if err := s.limitShared(ctx, "register:ip:"+ri.IP, registerPerIP, time.Hour); err != nil {
		return nil, err
	}
	name, err := displayname.Validate("Name", rawName, displayname.Person, false)
	if err != nil {
		return nil, httpx.Wrap(err)
	}
	var out *authOut
	uid := ids.New()
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var email, redirect string
		err := tx.QueryRow(ctx, `UPDATE email_sign_ins SET signup_hash = NULL WHERE signup_hash = $1 AND expires_at > now() RETURNING email, redirect_to`,
			crypto.HashToken(token)).Scan(&email, &redirect)
		if db.IsNotFound(err) {
			return errCodeExpired
		}
		if err != nil {
			return err
		}
		if err := insertProvenUser(ctx, tx, uid, email, name); err != nil {
			return err
		}
		if out, err = s.issueSession(ctx, tx, uid, false, ri); err != nil {
			return err
		}
		out.Body.RedirectTo = redirect
		return nil
	})
	if err != nil {
		return nil, httpx.Wrap(err)
	}
	s.d.Analytics.Capture(uid.String(), "", "user_signed_up", map[string]any{"method": "email"})
	return out, nil
}

// insertProvenUser creates an account without a password for an address its owner proved.
func insertProvenUser(ctx context.Context, tx pgx.Tx, uid uuid.UUID, email, name string) error {
	_, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, email_verified_at) VALUES ($1, $2, $3, now())`, uid, email, name)
	if db.IsUniqueViolation(err, "") {
		return errEmailTaken
	}
	return err
}
