package collab

import (
	"context"
	"crypto/sha256"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	xhtml "golang.org/x/net/html"

	"github.com/useopendesk/opendesk/internal/audit"
	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/httpx"
)

// Sending from an AI client (contracts/collab.md): the client's person is shown the saved
// draft and asked, and their yes sends exactly that version, once.

// draftFieldsHash covers what the person is shown and where the mail goes.
const draftFieldsHash = `sha256(convert_to(jsonb_build_array(m.from_addr,m.to_addrs,m.cc_addrs,m.bcc_addrs,
 m.reply_to,m.subject,m.body_html,m.body_text,m.attachments,m.message_id,m.thread_id,m.remote_id)::text,'UTF8'))`

// unsentDraft is the draft's current version, unchanged since it was saved here and not yet
// submitted. $1 workspace, $2 draft, $3 account, $4 when the version was saved.
const unsentDraft = ` FROM collab_messages m
 WHERE d.workspace_id = $1 AND d.draft_id = $2 AND d.account_id = $3 AND d.attempted_at IS NULL
 AND m.workspace_id = d.workspace_id AND m.account_id = d.account_id AND m.id = d.draft_id
 AND m.draft AND m.created_at = $4 AND d.fields_sha256 = ` + draftFieldsHash

var (
	errAskFirst = httpx.E(403, "ask_first", "An API key sends mail only through the MCP server, which asks the person first.")
	errNotReady = httpx.E(409, "draft_not_sendable", "Save this draft again, then send the new version.")
	// errSendAttempted: the provider may have taken the version, even when it did not answer.
	errSendAttempted = httpx.E(409, "draft_send_attempted", "This draft was already submitted for delivery. Check Sent before you save a new version.")
	errAskAgain      = httpx.E(409, "confirmation_expired", "The answer no longer applies to this draft. Ask again.")
)

// SendReview is what the person is shown before a draft goes out, and the token that sends it.
type SendReview struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Bcc     []string `json:"bcc"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	// Links are the addresses its links open that Text does not show.
	Links    []string  `json:"links"`
	Files    []string  `json:"files"`
	ThreadID uuid.UUID `json:"thread_id"`
	// NeedsCheck is why the draft's AI client asked for a check ("Check before sending"), "" for none.
	NeedsCheck   string `json:"needs_check"`
	Confirmation string `json:"confirmation"`
}

func (s *service) registerClientSends(api huma.API) {
	collabOp(api, huma.Operation{OperationID: "review-collab-draft-send", Method: http.MethodPost, Path: "/v1/collab/drafts/{id}/send-review",
		Summary: "What a person is asked before an AI client sends a draft"},
		func(ctx context.Context, in *struct {
			DraftIDInput
			Body struct {
				Version string `json:"draft_version" minLength:"1" maxLength:"32"`
			}
		}) (*struct{ Body SendReview }, error) {
			p, m, a, err := s.clientDraft(ctx, in.ID)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if in.Body.Version != draftVersion(m.CreatedAt) {
				return nil, errDraftChanged
			}
			if len(m.To)+len(m.Cc)+len(m.Bcc) == 0 {
				return nil, httpx.Validation("Add a recipient.")
			}
			if err := s.sendable(ctx, m, a); err != nil {
				return nil, httpx.Wrap(err)
			}
			check, err := draftNeedsCheck(ctx, s.d.DB.Pool, m)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			token, _, err := s.d.Tokens.Sign(auth.Claims{Purpose: auth.PurposeMailSend, Workspace: p.WorkspaceID.String(),
				Data:             map[string]string{"version": in.Body.Version},
				RegisteredClaims: jwt.RegisteredClaims{ID: m.ID.String()}}, p.APIKeyID.String(), auth.MailSendTTL)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct{ Body SendReview }{SendReview{From: m.From.Email, To: emails(m.To), Cc: emails(m.Cc), Bcc: emails(m.Bcc),
				Subject: m.Subject, Text: m.BodyText, Links: hiddenLinks(m.BodyHTML, m.BodyText), Files: fileNames(m.Attachments), ThreadID: m.ThreadID, NeedsCheck: check, Confirmation: token}}, nil
		})

	collabOp(api, huma.Operation{OperationID: "send-confirmed-collab-draft", Method: http.MethodPost, Path: "/v1/collab/drafts/{id}/send-confirmed",
		Summary: "Send the draft a person confirmed in their AI client"},
		func(ctx context.Context, in *struct {
			DraftIDInput
			Body struct {
				Confirmation string `json:"confirmation" minLength:"1" maxLength:"2000"`
			}
		}) (*struct{ Body ConfirmedSend }, error) {
			id, err := s.sendConfirmed(ctx, in.ID, in.Body.Confirmation)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct{ Body ConfirmedSend }{ConfirmedSend{id}}, nil
		})
}

type ConfirmedSend struct {
	MessageID uuid.UUID `json:"message_id"`
}

func emails(list []Address) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Email)
	}
	return out
}

func fileNames(list []storedAttachment) []string {
	out := []string{}
	for _, f := range list {
		if !f.Inline {
			out = append(out, f.Filename)
		}
	}
	return out
}

// hiddenLinks lists where a message's links go when its text does not say.
func hiddenLinks(html, text string) []string {
	out := []string{}
	for z := xhtml.NewTokenizer(strings.NewReader(html)); ; {
		switch z.Next() {
		case xhtml.ErrorToken:
			return out
		case xhtml.StartTagToken:
			t := z.Token()
			if t.Data != "a" && t.Data != "area" {
				continue
			}
			for _, at := range t.Attr {
				link := strings.TrimSpace(at.Val)
				if at.Key == "href" && link != "" && !strings.Contains(text, strings.TrimPrefix(link, "mailto:")) && !slices.Contains(out, link) {
					out = append(out, link)
				}
			}
		}
	}
}

// clientDraft loads a draft for a key that may send from its account.
func (s *service) clientDraft(ctx context.Context, id string) (*auth.Principal, *messageRow, *accountRow, error) {
	if !auth.AskedInClient(ctx) {
		return nil, nil, nil, errAskFirst
	}
	p, accounts, err := s.collabKeyMember(ctx, s.d.DB.Pool, auth.RoleAgent, auth.ScopeCollabSend, false)
	if err != nil {
		return nil, nil, nil, err
	}
	m, a, _, err := s.loadDraft(ctx, p, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := grantedAccount(ctx, s.d.DB.Pool, p, accounts, a.ID); err != nil {
		return nil, nil, nil, err
	}
	return p, m, a, nil
}

// sendable refuses a version that was submitted before, or whose saved copy is not opendesk's own.
func (s *service) sendable(ctx context.Context, m *messageRow, a *accountRow) error {
	attempted, err := s.sendAttempted(ctx, m)
	if err != nil {
		return err
	}
	if attempted {
		return errSendAttempted
	}
	var ok bool
	if err := s.d.DB.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM collab_draft_sends d, LATERAL (SELECT 1`+unsentDraft+`) x)`,
		m.WorkspaceID, m.ID, a.ID, m.CreatedAt).Scan(&ok); err != nil {
		return err
	}
	if !ok || m.RawKey == "" {
		return errNotReady
	}
	return nil
}

// sendAttempted reports a version an AI client already submitted: the provider may have sent it.
func (s *service) sendAttempted(ctx context.Context, m *messageRow) (attempted bool, err error) {
	err = s.d.DB.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM collab_draft_sends
		WHERE workspace_id = $1 AND draft_id = $2 AND attempted_at IS NOT NULL)`, m.WorkspaceID, m.ID).Scan(&attempted)
	return attempted, err
}

func (s *service) sendConfirmed(ctx context.Context, id, confirmation string) (uuid.UUID, error) {
	p, m, _, err := s.clientDraft(ctx, id)
	if err != nil {
		return uuid.Nil, err
	}
	c, err := s.d.Tokens.Verify(confirmation, auth.PurposeMailSend)
	if err != nil || c.Subject != p.APIKeyID.String() || c.Workspace != p.WorkspaceID.String() || c.ID != m.ID.String() {
		return uuid.Nil, errAskAgain
	}
	if !s.d.Limiter.Allow("collab-send:"+p.UserID.String(), sendPerMinute, time.Minute) {
		return uuid.Nil, httpx.RateLimited()
	}
	version := c.Data["version"]
	if version == "" {
		return uuid.Nil, errAskAgain
	}
	m, a, t, unlock, err := s.lockDraft(ctx, p, id, version, "")
	if err != nil {
		return uuid.Nil, err
	}
	defer unlock()
	if err := s.sendable(ctx, m, a); err != nil {
		return uuid.Nil, err
	}
	raw, err := s.loadRaw(ctx, a, m, t.RemoteID)
	if err != nil {
		return uuid.Nil, errNotReady
	}
	digest := sha256.Sum256(raw)
	recipients := recipientsOf(raw)
	if len(recipients) == 0 || len(recipients) > maxRecipients {
		return uuid.Nil, httpx.Validation("Check the draft recipients.")
	}
	prov, dp, err := s.drafter(ctx, a)
	if err != nil {
		return uuid.Nil, err
	}
	defer prov.Close()

	// The attempt is stored before the provider is called: after a timeout nobody knows
	// whether the mail went out, so the version stays spent.
	err = s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		member, accounts, err := s.collabKeyMember(ctx, tx, auth.RoleAgent, auth.ScopeCollabSend, true)
		if err != nil {
			return err
		}
		account, err := grantedAccount(ctx, tx, member, accounts, a.ID)
		if err != nil {
			return err
		}
		idents, err := accountIdentities(ctx, tx, account)
		if err != nil {
			return err
		}
		if _, ok := usableSender(account, idents, m.From.Email); !ok {
			return errNotReady
		}
		tag, err := tx.Exec(ctx, `UPDATE collab_draft_sends d SET attempted_at = now()`+unsentDraft+` AND d.raw_sha256 = $5`,
			member.WorkspaceID, m.ID, a.ID, m.CreatedAt, digest[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errNotReady
		}
		return audit.Log(ctx, tx, member, member.WorkspaceID, "collab.ai_client_sent", "collab_message", &m.ID,
			map[string]any{"api_key_id": member.APIKeyID, "account_id": a.ID, "version": version})
	})
	if err != nil {
		return uuid.Nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	// The confirmed bytes, never the provider's own draft, which can be edited elsewhere.
	ref, err := prov.Send(sctx, raw, SendInfo{From: m.From.Email, Recipients: recipients, ThreadRemoteID: t.RemoteID})
	if err != nil {
		return uuid.Nil, errSend(safeError(err))
	}
	if err := dp.DeleteDraft(sctx, m.ref(t.RemoteID), bare(m.MessageID)); err != nil {
		s.log.Info("collab sent draft not removed from Drafts", "account_id", a.ID, "reason", safeError(err))
	}
	return s.storeSentDraft(ctx, a, raw, ref, p.UserID, m, afterSend{})
}
