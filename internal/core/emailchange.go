package core

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/emails"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/images"
)

// Changing the sign-in email (contracts/api.md "Changing the sign-in email"): the account
// keeps its address until the link sent to the new one is opened.

// changeEmailTTL is how long the link to the new address works.
const changeEmailTTL = 24 * time.Hour

// changeFrom is the token's data key for the address the account had when it was made.
const changeFrom = "from"

var errAddressInUse = httpx.E(409, "email_taken", "Another account already uses this email address.")

// CoreEmailChange is the account's sign-in email and the one waiting to be confirmed.
type CoreEmailChange struct {
	Email        string     `json:"email"`
	PendingEmail *string    `json:"pending_email" doc:"The new address whose confirmation link has not been opened yet"`
	ExpiresAt    *time.Time `json:"expires_at" doc:"When that link stops working"`
}

func loadEmailChange(ctx context.Context, q db.Querier, uid uuid.UUID) (CoreEmailChange, error) {
	var c CoreEmailChange
	err := q.QueryRow(ctx, `SELECT u.email::text, t.email::text, t.expires_at FROM users u
		LEFT JOIN LATERAL (SELECT email, expires_at FROM one_time_tokens WHERE user_id = u.id AND purpose = $2
			AND used_at IS NULL AND expires_at > now() ORDER BY created_at DESC LIMIT 1) t ON true
		WHERE u.id = $1`, uid, ottChangeEmail).Scan(&c.Email, &c.PendingEmail, &c.ExpiresAt)
	return c, err
}

// spendTokens uses up the person's open links of the given purposes; it reports whether
// there were any.
func spendTokens(ctx context.Context, tx pgx.Tx, uid uuid.UUID, purposes ...string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE one_time_tokens SET used_at = now() WHERE user_id = $1 AND purpose = ANY($2) AND used_at IS NULL`,
		uid, purposes)
	return tag.RowsAffected() > 0, err
}

// startEmailChange sends the confirmation link to the new address and tells the current
// one. A link sent before stops working. byAdmin: an instance admin asked for it.
func (s *svc) startEmailChange(ctx context.Context, tx pgx.Tx, uid uuid.UUID, email string, byAdmin bool) error {
	var current string
	var test, taken bool
	err := tx.QueryRow(ctx, `SELECT u.email::text, u.test_account, EXISTS (SELECT 1 FROM users o WHERE o.email = $2 AND o.id <> u.id)
		FROM users u WHERE u.id = $1 FOR UPDATE OF u`, uid, email).Scan(&current, &test, &taken)
	if db.IsNotFound(err) {
		return httpx.NotFound("User")
	}
	if err != nil {
		return err
	}
	switch {
	case test:
		return httpx.E(409, "test_account", "A test account keeps the address it was made with.")
	case strings.EqualFold(current, email):
		return httpx.E(422, "email_unchanged", "This is already the account's email address.")
	case taken:
		return errAddressInUse
	}
	if _, err := spendTokens(ctx, tx, uid, ottChangeEmail); err != nil {
		return err
	}
	tok, err := createOneTime(ctx, tx, ottChangeEmail, &uid, email, map[string]string{changeFrom: current}, changeEmailTTL)
	if err != nil {
		return err
	}
	if err := s.enqueueMail(ctx, tx, email, emails.ConfirmNewEmail(s.site(), s.appLink("/verify", "token", tok))); err != nil {
		return err
	}
	return s.enqueueMail(ctx, tx, current, emails.EmailChangeRequested(s.site(), email, byAdmin))
}

// confirmEmailChange moves the account to the address its link was sent to. The links sent
// to the old address stop working, and the old address is told.
func (s *svc) confirmEmailChange(ctx context.Context, tx pgx.Tx, ri reqInfo, token string) error {
	o, err := consumeOneTime(ctx, tx, ottChangeEmail, token)
	if db.IsNotFound(err) || (err == nil && o.UserID == nil) {
		return errInvalidToken()
	}
	if err != nil {
		return err
	}
	uid, from := *o.UserID, o.Data[changeFrom]
	tag, err := tx.Exec(ctx, `UPDATE users SET email = $2, email_verified_at = now(), updated_at = now() WHERE id = $1 AND email = $3`,
		uid, o.Email, from)
	if db.IsUniqueViolation(err, "") {
		return errAddressInUse
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errInvalidToken()
	}
	if _, err := spendTokens(ctx, tx, uid, ottVerifyEmail, ottReset, ottChangeEmail); err != nil {
		return err
	}
	if _, err := auditUser(ctx, tx, userPrincipal(uid, ri), uid, "email.changed", map[string]any{"from": from, "to": o.Email}); err != nil {
		return err
	}
	// The members lists of their workspaces show the new address.
	if err := images.Changed(ctx, tx, images.Owner{Type: images.OwnerUser, ID: uid}); err != nil {
		return err
	}
	return s.enqueueMail(ctx, tx, from, emails.EmailChanged(s.site(), o.Email))
}

func (s *svc) registerEmailChange(api huma.API) {
	tags := []string{"Account"}

	register(s, api, huma.Operation{OperationID: "get-email-change", Method: http.MethodGet, Path: "/v1/me/email",
		Summary: "Get your sign-in email and the one waiting to be confirmed", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body CoreEmailChange }, error) {
			p, err := auth.RequireUser(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			c, err := loadEmailChange(ctx, s.d.DB.Pool, p.UserID)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct{ Body CoreEmailChange }{c}, nil
		})

	register(s, api, huma.Operation{OperationID: "change-email", Method: http.MethodPost, Path: "/v1/me/email",
		Summary: "Change your sign-in email", Tags: tags,
		Description: "Sends a confirmation link to the new address and tells the current one. The account keeps its address until the link is opened, within 24 hours."},
		func(ctx context.Context, in *struct {
			Body struct {
				Email    string `json:"email" maxLength:"254"`
				Password string `json:"password,omitempty" maxLength:"1024" doc:"Required when the account has a password"`
				Code     string `json:"code,omitempty" maxLength:"64" doc:"Required with two-factor authentication on: a current code or a recovery code"`
			}
		}) (*struct{ Body CoreEmailChange }, error) {
			p, err := auth.RequireUser(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if err := s.limitShared(ctx, "email:change:"+p.UserID.String(), 10, time.Hour); err != nil {
				return nil, err
			}
			email := normEmail(in.Body.Email)
			if email == "" {
				return nil, httpx.E(422, "invalid_email", "Enter a valid email address.")
			}
			var hash *string
			var totp bool
			if err := s.d.DB.Pool.QueryRow(ctx, `SELECT `+auth.PasswordHashSQL+`, totp_enabled FROM users WHERE id = $1`, p.UserID).Scan(&hash, &totp); err != nil {
				return nil, httpx.Wrap(err)
			}
			if hash != nil {
				if !auth.VerifyPassword(in.Body.Password, *hash) {
					s.credentialFailed(ctx, p, "current_password")
					return nil, httpx.E(401, "invalid_credentials", "Your password is incorrect.")
				}
			} else if err := requireRecentLogin(ctx, s.d.DB.Pool, p); err != nil {
				return nil, httpx.Wrap(err)
			}
			// Counted once the caller proved who they are: nobody's inbox fills up with links.
			if err := s.limitShared(ctx, "email:change:to:"+email, 5, 24*time.Hour); err != nil {
				return nil, err
			}
			var c CoreEmailChange
			err = s.tx(ctx, func(tx pgx.Tx) error {
				if totp {
					if in.Body.Code == "" {
						return httpx.E(403, "mfa_required", "Enter a code from your authenticator app.")
					}
					if _, err := s.checkSecondFactor(ctx, tx, p.UserID, in.Body.Code); err != nil {
						return err
					}
				}
				if err := s.startEmailChange(ctx, tx, p.UserID, email, false); err != nil {
					return err
				}
				if _, err := auditUser(ctx, tx, p, p.UserID, "email.change_requested", nil); err != nil {
					return err
				}
				var err error
				c, err = loadEmailChange(ctx, tx, p.UserID)
				return err
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct{ Body CoreEmailChange }{c}, nil
		})

	register(s, api, huma.Operation{OperationID: "cancel-email-change", Method: http.MethodDelete, Path: "/v1/me/email",
		Summary: "Cancel a sign-in email change that is not confirmed yet", Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			p, err := auth.RequireUser(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			err = s.tx(ctx, func(tx pgx.Tx) error {
				open, err := spendTokens(ctx, tx, p.UserID, ottChangeEmail)
				if err != nil || !open {
					return err
				}
				_, err = auditUser(ctx, tx, p, p.UserID, "email.change_cancelled", nil)
				return err
			})
			return nil, httpx.Wrap(err)
		})
}
