package core

import (
	"context"
	"crypto/rand"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/audit"
	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/collab"
	"github.com/useopendesk/opendesk/internal/core/oauthgrant"
	"github.com/useopendesk/opendesk/internal/crypto"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/displayname"
	"github.com/useopendesk/opendesk/internal/emails"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/ids"
	"github.com/useopendesk/opendesk/internal/jobs"
)

// Sign-up from an agent (contracts/agent.md "Sign-up from an agent"): an AI agent asks for
// an API key for the person it works for. No human check guards the start, since the caller
// is not one; every way to a key goes through a person instead. They read the agent the
// code emailed to them, which only ever opens a new account, or an admin approves the
// request in the app with the checks that creating a key asks for.
const (
	agentRequestTTL = 10 * time.Minute
	agentPollEvery  = 5 * time.Second
	// agentKeyTTL is how long a key made for an agent works.
	agentKeyTTL          = 365 * 24 * time.Hour
	agentStartPerIP      = 20
	agentStartPerAddress = 5
	agentStartPerHour    = 300
	agentVerifyPerIP     = 60
	agentPollPerIP       = 120
	agentLookupPerUser   = 60
)

// agentScopes are what an agent may ask for: every API key scope but collab:notes, which
// collab:draft covers. Mail scopes are granted for the accounts the person picks while approving.
func agentScopes() []string {
	return slices.DeleteFunc(slices.Clone(auth.AllScopes), func(s string) bool { return s == auth.ScopeCollabNotes })
}

func errAgentExpired() *httpx.Error {
	return httpx.E(http.StatusGone, "request_expired", "This request has expired or was already answered. Ask your agent to start again.")
}

func errAgentApproval() *httpx.Error {
	return httpx.E(409, "agent_approval_required", "This address already has an account. Its owner has to open the approval link instead.")
}

type agentStartBody struct {
	ClientName    string   `json:"client_name" maxLength:"200" doc:"What the agent is called, such as Claude Code; the person sees it"`
	Email         string   `json:"email,omitempty" maxLength:"320" doc:"The person's address: a new one is emailed a code, one with an account the approval link"`
	WorkspaceName string   `json:"workspace_name,omitempty" maxLength:"200" doc:"Name of the workspace a new account starts with"`
	Scopes        []string `json:"scopes,omitempty" maxItems:"20" doc:"API key scopes; the default is what an AI client gets with OAuth. A code never grants more than the default, an approval does"`
}

type agentStarted struct {
	DeviceCode              string   `json:"device_code" doc:"Secret of this request: keep it, and send it with verify and poll"`
	UserCode                string   `json:"user_code" doc:"Shown on the approval page, for the person to compare"`
	VerificationURI         string   `json:"verification_uri"`
	VerificationURIComplete string   `json:"verification_uri_complete" doc:"Give this link to the person"`
	CodeEmailed             bool     `json:"code_emailed" doc:"An email is on its way to the address: a code for a new address, the approval link for one with an account"`
	Scopes                  []string `json:"scopes"`
	ExpiresIn               int      `json:"expires_in"`
	Interval                int      `json:"interval" doc:"Seconds between polls"`
}

type agentWorkspace struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// agentAccess answers verify and poll. The key is in it once, when the status is approved.
type agentAccess struct {
	Status    string          `json:"status" enum:"pending,approved,denied"`
	APIKey    string          `json:"api_key,omitempty" doc:"Shown once. Send it as Authorization: Bearer"`
	Scopes    []string        `json:"scopes,omitempty"`
	ExpiresAt *time.Time      `json:"expires_at,omitempty" doc:"When the key stops working"`
	Workspace *agentWorkspace `json:"workspace,omitempty"`
	Email     string          `json:"email,omitempty" doc:"The account the key was made by"`
	MCPURL    string          `json:"mcp_url,omitempty"`
	APIURL    string          `json:"api_url,omitempty"`
	AppURL    string          `json:"app_url,omitempty"`
}

type agentAccessOut struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentAccess
}

// agentRequestInfo is what the approval page shows.
type agentRequestInfo struct {
	UserCode   string            `json:"user_code"`
	ClientName string            `json:"client_name" doc:"The name the agent gave itself"`
	Email      string            `json:"email" doc:"The address the agent was given, or empty"`
	IP         string            `json:"ip" doc:"Where the request came from"`
	Scopes     []string          `json:"scopes"`
	Workspaces []agentWorkspaceC `json:"workspaces"`
	ExpiresAt  time.Time         `json:"expires_at"`
}

type agentWorkspaceC struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Role       auth.Role `json:"role"`
	CanApprove bool      `json:"can_approve" doc:"Admins and owners approve agents"`
	// MailAccounts are the approver's to pick from.
	MailAccounts []collab.ConnectableAccount `json:"mail_accounts" doc:"The mail accounts the person can let the agent work in. Empty without mail scopes to grant"`
}

func (s *svc) registerAgentSignIn(api huma.API, r chi.Router) {
	anon := []map[string][]string{}
	tags := []string{"Agents"}

	r.Get("/auth.md", s.agentGuide)

	register(s, api, huma.Operation{OperationID: "agent-start", Method: http.MethodPost, Path: "/v1/auth/agent/start",
		Summary: "Ask for access as an AI agent", Tags: tags, Security: anon,
		Description: "Starts a request for an API key. Give the person verification_uri_complete, or, for a new address, ask them for the code it was emailed. The answer is the same for every address."},
		func(ctx context.Context, in *struct{ Body agentStartBody }) (*struct {
			CacheControl string `header:"Cache-Control"`
			Body         agentStarted
		}, error) {
			out, err := s.startAgent(ctx, &in.Body)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct {
				CacheControl string `header:"Cache-Control"`
				Body         agentStarted
			}{"no-store", *out}, nil
		})

	register(s, api, huma.Operation{OperationID: "agent-verify", Method: http.MethodPost, Path: "/v1/auth/agent/verify",
		Summary: "Open an account with the emailed code", Tags: tags, Security: anon,
		Description: "Creates the person's account and workspace and answers with an API key, once. 409 agent_approval_required when the address has an account."},
		func(ctx context.Context, in *struct {
			Body struct {
				DeviceCode string `json:"device_code" maxLength:"200"`
				Code       string `json:"code" maxLength:"32"`
				Name       string `json:"name,omitempty" maxLength:"200" doc:"The person's name; guessed from the address when missing"`
			}
		}) (*agentAccessOut, error) {
			out, err := s.verifyAgent(ctx, in.Body.DeviceCode, in.Body.Code, in.Body.Name)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &agentAccessOut{"no-store", *out}, nil
		})

	register(s, api, huma.Operation{OperationID: "agent-poll", Method: http.MethodPost, Path: "/v1/auth/agent/poll",
		Summary: "Collect the key once approved", Tags: tags, Security: anon,
		Description: "Answers pending until the person decides, then approved with the key, once, or denied. 410 request_expired when the time ran out."},
		func(ctx context.Context, in *struct {
			Body struct {
				DeviceCode string `json:"device_code" maxLength:"200"`
			}
		}) (*agentAccessOut, error) {
			out, err := s.pollAgent(ctx, in.Body.DeviceCode)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &agentAccessOut{"no-store", *out}, nil
		})

	register(s, api, huma.Operation{OperationID: "get-agent-request", Method: http.MethodPost, Path: "/v1/agent-requests/lookup",
		Summary: "Get an agent's request", Tags: tags},
		func(ctx context.Context, in *struct {
			Body struct {
				Code string `json:"code" maxLength:"40"`
			}
		}) (*struct{ Body agentRequestInfo }, error) {
			p, err := auth.RequireUser(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if err := s.limit("agent:lookup:"+p.UserID.String(), agentLookupPerUser, time.Hour); err != nil {
				return nil, err
			}
			ar, err := loadAgentRequest(ctx, s.d.DB.Pool, in.Body.Code, false)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			rows, err := s.d.DB.Pool.Query(ctx, `SELECT w.id, w.name, m.role FROM members m JOIN workspaces w ON w.id = m.workspace_id
				WHERE m.user_id = $1 ORDER BY lower(w.name), w.id`, p.UserID)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (agentWorkspaceC, error) {
				var w agentWorkspaceC
				err := r.Scan(&w.ID, &w.Name, &w.Role)
				w.CanApprove = w.Role.AtLeast(auth.RoleAdmin)
				return w, err
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if list == nil {
				list = []agentWorkspaceC{}
			}
			_, mail := oauthgrant.SplitMail(ar.Scopes)
			for i := range list {
				list[i].MailAccounts = []collab.ConnectableAccount{}
				if list[i].CanApprove && len(mail) > 0 {
					if list[i].MailAccounts, err = collab.ConnectableAccounts(ctx, s.d, list[i].ID, p.UserID); err != nil {
						return nil, httpx.Wrap(err)
					}
				}
			}
			return &struct{ Body agentRequestInfo }{agentRequestInfo{UserCode: ar.UserCode, ClientName: ar.Client, Email: ar.Email,
				IP: ar.IP, Scopes: ar.Scopes, Workspaces: list, ExpiresAt: ar.ExpiresAt}}, nil
		})

	register(s, api, huma.Operation{OperationID: "approve-agent-request", Method: http.MethodPost, Path: "/v1/agent-requests/approve",
		Summary: "Approve an agent's request", Tags: tags, DefaultStatus: http.StatusNoContent,
		Description: "Lets the agent collect an API key for the current workspace. Asks for what creating a key does: an admin, the second factor when on, and a recent sign-in."},
		func(ctx context.Context, in *struct {
			Body struct {
				Code           string      `json:"code" maxLength:"40"`
				MailAccountIDs []uuid.UUID `json:"mail_account_ids,omitempty" maxItems:"100" doc:"The mail accounts the agent may work in. Without any, its key gets none of the mail scopes"`
			}
		}) (*struct{}, error) {
			p, err := requireUserWorkspace(ctx, auth.RoleAdmin)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if err := s.requireMFA(ctx, p); err != nil {
				return nil, httpx.Wrap(err)
			}
			if err := requireRecentLogin(ctx, s.d.DB.Pool, p); err != nil {
				return nil, httpx.Wrap(err)
			}
			err = s.tx(ctx, func(tx pgx.Tx) error {
				ar, err := loadAgentRequest(ctx, tx, in.Body.Code, true)
				if err != nil {
					return err
				}
				rest, mail := oauthgrant.SplitMail(ar.Scopes)
				accounts, err := collab.PickAccounts(ctx, tx, s.d, p.WorkspaceID, p.UserID, mail, in.Body.MailAccountIDs)
				if err != nil {
					return err
				}
				if len(rest) == 0 && len(accounts) == 0 {
					return httpx.Validation("Choose at least one mail account.")
				}
				// The agent gets the full time to collect, however late the approval came.
				if _, err := tx.Exec(ctx, `UPDATE agent_requests SET status = 'approved', user_id = $2, workspace_id = $3, decided_at = now(), expires_at = $4,
					mail_account_ids = $5 WHERE id = $1`, ar.ID, p.UserID, p.WorkspaceID, time.Now().Add(agentRequestTTL), accounts); err != nil {
					return err
				}
				return audit.Log(ctx, tx, p, p.WorkspaceID, "agent.approved", "agent_request", &ar.ID,
					map[string]any{"name": ar.Client, "scopes": agentGrant(ar.Scopes, accounts), "mail_account_ids": accounts})
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return nil, nil
		})

	register(s, api, huma.Operation{OperationID: "deny-agent-request", Method: http.MethodPost, Path: "/v1/agent-requests/deny",
		Summary: "Deny an agent's request", Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *struct {
			Body struct {
				Code string `json:"code" maxLength:"40"`
			}
		}) (*struct{}, error) {
			p, err := auth.RequireUser(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if err := s.limit("agent:lookup:"+p.UserID.String(), agentLookupPerUser, time.Hour); err != nil {
				return nil, err
			}
			err = s.tx(ctx, func(tx pgx.Tx) error {
				ar, err := loadAgentRequest(ctx, tx, in.Body.Code, true)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `UPDATE agent_requests SET status = 'denied', user_id = $2, decided_at = now() WHERE id = $1`, ar.ID, p.UserID)
				return err
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return nil, nil
		})
}

type agentRequest struct {
	ID                                uuid.UUID
	UserCode, Client, Email, Name, IP string
	Scopes                            []string
	Status                            string
	CodeHash                          []byte
	Attempts                          int
	UserID, WorkspaceID               *uuid.UUID
	MailAccounts                      []uuid.UUID
	ExpiresAt                         time.Time
}

const agentRequestSelect = `SELECT id, user_code, client_name, email, workspace_name, ip, scopes, status, code_hash, attempts, user_id, workspace_id, mail_account_ids, expires_at
	FROM agent_requests WHERE expires_at > now() AND `

func scanAgentRequest(r pgx.Row) (*agentRequest, error) {
	a := &agentRequest{}
	err := r.Scan(&a.ID, &a.UserCode, &a.Client, &a.Email, &a.Name, &a.IP, &a.Scopes, &a.Status, &a.CodeHash, &a.Attempts, &a.UserID, &a.WorkspaceID, &a.MailAccounts, &a.ExpiresAt)
	if db.IsNotFound(err) {
		return nil, errAgentExpired()
	}
	return a, err
}

// loadAgentRequest reads a request that waits for a decision, by the code its person sees.
func loadAgentRequest(ctx context.Context, q db.Querier, code string, lock bool) (*agentRequest, error) {
	sql := agentRequestSelect + `status = 'pending' AND user_code = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	return scanAgentRequest(q.QueryRow(ctx, sql, normUserCode(code)))
}

// userCodeAlphabet leaves out letters and digits that read alike, and vowels.
const userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ23456789"

func newUserCode() string {
	b := make([]byte, 0, 9)
	for i := range 8 {
		if i == 4 {
			b = append(b, '-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(userCodeAlphabet))))
		if err != nil {
			panic(err)
		}
		b = append(b, userCodeAlphabet[n.Int64()])
	}
	return string(b)
}

// normUserCode is a code as stored, whatever case or separators it was typed with.
func normUserCode(s string) string {
	s = strings.Map(func(r rune) rune {
		if r = unicode.ToUpper(r); strings.ContainsRune(userCodeAlphabet, r) {
			return r
		}
		return -1
	}, s)
	if len(s) != 8 {
		return ""
	}
	return s[:4] + "-" + s[4:]
}

func (s *svc) startAgent(ctx context.Context, in *agentStartBody) (*agentStarted, error) {
	ri := requestInfo(ctx)
	if err := s.limitShared(ctx, "agent:start:ip:"+ri.IP, agentStartPerIP, time.Hour); err != nil {
		return nil, err
	}
	client, err := displayname.Validate("client_name", in.ClientName, displayname.Person, false)
	if err != nil {
		return nil, err
	}
	workspace, err := displayname.Validate("workspace_name", in.WorkspaceName, displayname.Workspace, true)
	if err != nil {
		return nil, err
	}
	scopes := slices.Clone(oauthgrant.Scopes)
	if len(in.Scopes) > 0 {
		if scopes, err = validScopes(in.Scopes); err != nil {
			return nil, err
		}
		for _, sc := range scopes {
			if !slices.Contains(agentScopes(), sc) {
				return nil, httpx.Validation("An agent can't ask for " + sc + ". Create a key for it in Settings, API keys.")
			}
		}
	}
	email := ""
	if in.Email != "" {
		if email = normEmail(in.Email); email == "" {
			return nil, httpx.E(422, "invalid_email", "Enter a valid email address.")
		}
		if err := s.limitShared(ctx, "agent:start:email:"+email, agentStartPerAddress, 24*time.Hour); err != nil {
			return nil, err
		}
		// Each of these sends an email without a human check, so the instance has a ceiling.
		if err := s.limitShared(ctx, "agent:start:all", agentStartPerHour, time.Hour); err != nil {
			return nil, err
		}
	}
	mailed := email != "" && s.d.Cfg.EmailSignIn
	device, userCode, id := crypto.RandomToken(32), newUserCode(), ids.New()
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO agent_requests (id, device_hash, user_code, client_name, email, workspace_name, scopes, ip, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, id, crypto.HashToken(device), userCode, client, email, workspace, scopes, ri.IP,
			time.Now().Add(agentRequestTTL)); err != nil {
			return err
		}
		if !mailed {
			return nil
		}
		_, err := s.d.Jobs.InsertTx(ctx, tx, agentCodeArgs{ID: id}, &river.InsertOpts{Queue: jobs.QueueEmail, MaxAttempts: 5})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &agentStarted{DeviceCode: device, UserCode: userCode, VerificationURI: s.d.Cfg.AppURL + "/connect",
		VerificationURIComplete: s.connectLink(userCode), CodeEmailed: mailed, Scopes: scopes,
		ExpiresIn: int(agentRequestTTL.Seconds()), Interval: int(agentPollEvery.Seconds())}, nil
}

func (s *svc) connectLink(userCode string) string { return s.appLink("/connect", "code", userCode) }

// agentCodeArgs emails the person an agent named. Which email it is, a code or the approval
// link, depends on whether the address has an account, which the endpoint never says.
type agentCodeArgs struct {
	ID uuid.UUID `json:"id"`
}

func (agentCodeArgs) Kind() string { return "core.agent_code" }

type agentCodeWorker struct {
	river.WorkerDefaults[agentCodeArgs]
	s *svc
}

func (w *agentCodeWorker) Work(ctx context.Context, job *river.Job[agentCodeArgs]) error {
	s := w.s
	return s.tx(ctx, func(tx pgx.Tx) error {
		var email, client, userCode string
		err := tx.QueryRow(ctx, `SELECT email, client_name, user_code FROM agent_requests WHERE id = $1 AND status = 'pending' AND expires_at > now() FOR UPDATE`,
			job.Args.ID).Scan(&email, &client, &userCode)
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
		if known {
			return s.enqueueMail(ctx, tx, email, emails.AgentApproval(s.site(), client, userCode, s.connectLink(userCode)))
		}
		if !s.d.Cfg.SignupEnabled {
			return nil
		}
		code := newCode()
		if _, err := tx.Exec(ctx, `UPDATE agent_requests SET code_hash = $2, attempts = 0 WHERE id = $1`, job.Args.ID, s.codeHash(job.Args.ID, code)); err != nil {
			return err
		}
		return s.enqueueMail(ctx, tx, email, emails.AgentCode(s.site(), client, code, s.connectLink(userCode)))
	})
}

// verifyAgent opens the account of a new address with the code its owner read to the agent.
func (s *svc) verifyAgent(ctx context.Context, device, code, rawName string) (*agentAccess, error) {
	ri := requestInfo(ctx)
	if err := s.limitShared(ctx, "agent:verify:"+ri.IP, agentVerifyPerIP, time.Hour); err != nil {
		return nil, err
	}
	name, err := displayname.Validate("name", rawName, displayname.Person, true)
	if err != nil {
		return nil, err
	}
	var out *agentAccess
	var wrong bool
	uid := ids.New()
	err = s.tx(ctx, func(tx pgx.Tx) error {
		ar, err := scanAgentRequest(tx.QueryRow(ctx, agentRequestSelect+`status = 'pending' AND attempts < $2 AND device_hash = $1 FOR UPDATE`,
			crypto.HashToken(device), codeAttempts))
		if err != nil {
			return err
		}
		ok, err := s.checkCode(ctx, tx, "agent_requests", codeRow{ID: ar.ID, Hash: ar.CodeHash, Attempts: ar.Attempts}, code)
		if err != nil {
			return err
		}
		if !ok {
			wrong = true
			return nil
		}
		if !s.d.Cfg.SignupEnabled {
			return httpx.E(403, "signup_disabled", "Sign up is by invitation only on this instance.")
		}
		if name == "" {
			name = nameFromEmail(ar.Email)
		}
		if err := insertProvenUser(ctx, tx, uid, ar.Email, name); err != nil {
			if err == errEmailTaken {
				return errAgentApproval()
			}
			return err
		}
		p := userPrincipal(uid, ri)
		wname := ar.Name
		if wname == "" {
			first, _, _ := strings.Cut(name, " ")
			wname = displayname.CleanOr(first+"'s workspace", displayname.Workspace, "My workspace")
		}
		w, err := s.createWorkspace(ctx, tx, p, uid, wname)
		if err != nil {
			return err
		}
		// Reading a code aloud grants no more than an AI client gets with OAuth, and no mail:
		// a new account has none to pick.
		scopes, _ := oauthgrant.SplitMail(oauthgrant.Effective(ar.Scopes, auth.RoleOwner))
		if len(scopes) == 0 {
			scopes, _ = oauthgrant.SplitMail(oauthgrant.Scopes)
		}
		if _, err := tx.Exec(ctx, `UPDATE agent_requests SET status = 'collected', user_id = $2, workspace_id = $3, decided_at = now() WHERE id = $1`, ar.ID, uid, w.ID); err != nil {
			return err
		}
		out, err = s.agentKey(ctx, tx, p, w.ID, ar.Client, scopes, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	if wrong {
		return nil, errWrongCode()
	}
	s.d.Analytics.Capture(uid.String(), "", "user_signed_up", map[string]any{"method": "agent"})
	s.d.Analytics.Capture(uid.String(), out.Workspace.ID.String(), "workspace_created", nil)
	s.d.Analytics.Capture(uid.String(), out.Workspace.ID.String(), "agent_connected", map[string]any{"via": "code", "scope_count": len(out.Scopes)})
	return out, nil
}

func (s *svc) pollAgent(ctx context.Context, device string) (*agentAccess, error) {
	ri := requestInfo(ctx)
	if err := s.limit("agent:poll:"+ri.IP, agentPollPerIP, time.Minute); err != nil {
		return nil, err
	}
	var out *agentAccess
	var uid uuid.UUID
	err := s.tx(ctx, func(tx pgx.Tx) error {
		ar, err := scanAgentRequest(tx.QueryRow(ctx, agentRequestSelect+`status <> 'collected' AND device_hash = $1 FOR UPDATE`, crypto.HashToken(device)))
		if err != nil {
			return err
		}
		if ar.Status != "approved" {
			out = &agentAccess{Status: ar.Status}
			return nil
		}
		// The approver's standing counts when the key is made, not only when they approved.
		uid = *ar.UserID
		var role auth.Role
		err = tx.QueryRow(ctx, `SELECT m.role FROM members m JOIN users u ON u.id = m.user_id
			WHERE m.workspace_id = $1 AND m.user_id = $2 AND u.suspended_at IS NULL`, *ar.WorkspaceID, uid).Scan(&role)
		if db.IsNotFound(err) || (err == nil && !role.AtLeast(auth.RoleAdmin)) {
			return errAgentExpired()
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE agent_requests SET status = 'collected' WHERE id = $1`, ar.ID); err != nil {
			return err
		}
		out, err = s.agentKey(ctx, tx, userPrincipal(uid, ri), *ar.WorkspaceID, ar.Client, agentGrant(ar.Scopes, ar.MailAccounts), ar.MailAccounts)
		return err
	})
	if err != nil {
		return nil, err
	}
	if out.APIKey != "" {
		s.d.Analytics.Capture(uid.String(), out.Workspace.ID.String(), "agent_connected", map[string]any{"via": "approval", "scope_count": len(out.Scopes)})
	}
	return out, nil
}

// agentGrant is what an approved agent gets of the scopes it asked for: those over mail only
// with the accounts picked for it.
func agentGrant(asked []string, accounts []uuid.UUID) []string {
	if len(accounts) > 0 {
		return asked
	}
	rest, _ := oauthgrant.SplitMail(asked)
	return rest
}

// agentKey makes the API key an agent collects. Its mail scopes reach accounts alone.
func (s *svc) agentKey(ctx context.Context, tx pgx.Tx, p *auth.Principal, wid uuid.UUID, client string, scopes []string, accounts []uuid.UUID) (*agentAccess, error) {
	var drafts []uuid.UUID
	if accounts == nil {
		accounts = []uuid.UUID{}
	} else if slices.Contains(scopes, auth.ScopeCollabDraft) {
		drafts = accounts
	}
	only := func(scope string) []uuid.UUID {
		if slices.Contains(scopes, scope) {
			return accounts
		}
		return []uuid.UUID{}
	}
	secret, hash, prefix := newAPIKey()
	id, expires := ids.New(), time.Now().Add(agentKeyTTL)
	if _, err := tx.Exec(ctx, `INSERT INTO api_keys (id, workspace_id, name, prefix, key_hash, scopes, created_by, expires_at, draft_account_ids, mail_account_ids, send_account_ids)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, id, wid, client, prefix, hash, scopes, p.UserID, expires,
		drafts, only(auth.ScopeCollabOrganize), only(auth.ScopeCollabSend)); err != nil {
		return nil, err
	}
	if err := audit.Log(ctx, tx, p, wid, "api_key.created", "api_key", &id,
		map[string]any{"name": client, "scopes": scopes, "prefix": prefix, "agent": true, "mail_account_ids": accounts}); err != nil {
		return nil, err
	}
	out := &agentAccess{Status: "approved", APIKey: secret, Scopes: scopes, ExpiresAt: &expires, Workspace: &agentWorkspace{ID: wid},
		MCPURL: s.d.Cfg.APIURL + "/mcp", APIURL: s.d.Cfg.APIURL + "/v1", AppURL: s.d.Cfg.AppURL}
	err := tx.QueryRow(ctx, `SELECT w.name, u.email FROM workspaces w, users u WHERE w.id = $1 AND u.id = $2`, wid, p.UserID).Scan(&out.Workspace.Name, &out.Email)
	return out, err
}

// nameFromEmail guesses a person's name from their address: jane.doe@ is Jane Doe.
func nameFromEmail(email string) string {
	words := strings.Fields(displayname.FromEmail(email))
	for i, w := range words {
		r, n := utf8.DecodeRuneInString(w)
		words[i] = string(unicode.ToUpper(r)) + w[n:]
	}
	return displayname.CleanOr(strings.Join(words, " "), displayname.Person, "New member")
}
