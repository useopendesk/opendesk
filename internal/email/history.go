package email

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/audit"
	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/events"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/jobs"
)

// Older email (contracts/api.md "Older email"): an admin brings over the mail a mailbox had
// before its live sync, as closed tickets, without telling anyone. The import first lists the
// emails of the chosen folders and of the Sent folder (history_list.go), then brings them over
// conversation by conversation, newest first (history_import.go), in short runs of a job of
// its own that go on where the last one stopped (history_run.go).

// Older email import statuses.
const (
	HistoryWaiting  = "waiting" // its next run is due, or backing off after a failure
	HistoryRunning  = "running"
	HistoryPaused   = "paused"
	HistoryDone     = "done"
	HistoryFailed   = "failed"
	HistoryCanceled = "canceled"
	HistoryUndoing  = "undoing"
	HistoryUndone   = "undone"
)

// Import phases.
const (
	historyListing   = "listing"
	historyImporting = "importing"
)

// MailboxHistory is the API shape of a mailbox's import of older email.
type MailboxHistory struct {
	Status         string          `json:"status" enum:"waiting,running,paused,done,failed,canceled,undoing,undone"`
	Phase          string          `json:"phase" enum:"listing,importing" doc:"listing finds the emails, importing brings them over"`
	Since          *time.Time      `json:"since" doc:"Mail from then on; null = all of it"`
	Folders        []string        `json:"folders" doc:"The mailbox's folders it covers"`
	SentFolder     *string         `json:"sent_folder" doc:"The folder the team's own answers are read from; null while it looks for one, or when the server has none it knows"`
	SkippedFolders []string        `json:"skipped_folders" doc:"Folders the server refused to open"`
	RequestedBy    *domain.UserRef `json:"requested_by"`
	StartedAt      time.Time       `json:"started_at"`
	FinishedAt     *time.Time      `json:"finished_at"`
	Reached        *time.Time      `json:"reached" doc:"How far back it got: conversations newer than this are over"`
	Conversations  int             `json:"conversations" doc:"Conversations brought over"`
	Imported       int             `json:"imported" doc:"Emails brought over"`
	Read           int             `json:"read" doc:"Emails looked at so far"`
	Total          int             `json:"total" doc:"Emails found; still growing while phase is listing"`
	Present        int             `json:"present" doc:"Emails opendesk already had"`
	Skipped        int             `json:"skipped" doc:"Automatic mail, blocked contacts and sent mail without a conversation"`
	TooLarge       int             `json:"too_large"`
	Unreadable     int             `json:"unreadable"`
	FilesLeftOut   int             `json:"files_left_out" doc:"Attachments over the plan's import limits"`
	LastError      string          `json:"last_error"`
	CanUndo        bool            `json:"can_undo"`
}

// MailboxHistoryState is what a mailbox's settings show about its older email.
type MailboxHistoryState struct {
	Available bool            `json:"available" doc:"Whether opendesk can read this mailbox's older email: false for one that receives by forwarding"`
	Folders   []string        `json:"folders" doc:"The folders an import can cover"`
	History   *MailboxHistory `json:"history" doc:"The mailbox's import; null before the first"`
}

// historyRow is a stored import (mailbox_history).
type historyRow struct {
	MailboxID   uuid.UUID
	WorkspaceID uuid.UUID
	RequestedBy *uuid.UUID
	MailboxHistory
	sent     string
	cursor   map[string]historyPlace
	failures int
}

// historyPlace is how far one folder was listed.
type historyPlace struct {
	// Validity is the UIDVALIDITY the emails found carry; 0 for a provider's API.
	Validity int64 `json:"validity,omitempty"`
	// Low is the lowest IMAP UID listed, Page the provider's next page.
	Low  uint32 `json:"low,omitempty"`
	Page string `json:"page,omitempty"`
	Done bool   `json:"done,omitempty"`
}

const historyColumns = `mailbox_id, workspace_id, requested_by, status, phase, since, folders, sent_folder, skipped_folders, cursor,
	started_at, finished_at, failures, last_error, reached, conversations, total, imported, present, skipped, too_large, unreadable, files_left_out`

func scanHistory(row pgx.Row) (*historyRow, error) {
	var h historyRow
	var cursor []byte
	err := row.Scan(&h.MailboxID, &h.WorkspaceID, &h.RequestedBy, &h.Status, &h.Phase, &h.Since, &h.Folders, &h.sent, &h.SkippedFolders, &cursor,
		&h.StartedAt, &h.FinishedAt, &h.failures, &h.LastError, &h.Reached, &h.Conversations, &h.Total, &h.Imported, &h.Present, &h.Skipped,
		&h.TooLarge, &h.Unreadable, &h.FilesLeftOut)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cursor, &h.cursor)
	if h.cursor == nil {
		h.cursor = map[string]historyPlace{}
	}
	if h.sent != "" {
		h.SentFolder = &h.sent
	}
	h.Read = h.Imported + h.Present + h.Skipped + h.TooLarge + h.Unreadable
	h.CanUndo = h.Imported > 0 && !h.active()
	return &h, nil
}

// loadMailboxHistory loads a mailbox's import, nil when it has none.
func loadMailboxHistory(ctx context.Context, q db.Querier, wid, mailboxID uuid.UUID) (*historyRow, error) {
	h, err := scanHistory(q.QueryRow(ctx, `SELECT `+historyColumns+` FROM mailbox_history WHERE workspace_id = $1 AND mailbox_id = $2`, wid, mailboxID))
	if db.IsNotFound(err) {
		return nil, nil
	}
	return h, err
}

// active reports an import that still has work to do by itself.
func (h *historyRow) active() bool {
	return h.Status == HistoryWaiting || h.Status == HistoryRunning || h.Status == HistoryUndoing
}

// out is the API shape, with who asked for it.
func (h *historyRow) out(ctx context.Context, q db.Querier) (*MailboxHistory, error) {
	o := h.MailboxHistory
	if h.RequestedBy != nil {
		u, err := domain.LoadUserRef(ctx, q, *h.RequestedBy)
		if err != nil && !db.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			o.RequestedBy = &u
		}
	}
	return &o, nil
}

// publishHistory tells the workspace's admins how an import stands. Nobody else sees a
// mailbox's settings, and no webhook gets it.
func publishHistory(ctx context.Context, tx pgx.Tx, wid, mailboxID uuid.UUID) error {
	h, err := loadMailboxHistory(ctx, tx, wid, mailboxID)
	if err != nil {
		return err
	}
	var out *MailboxHistory
	if h != nil {
		if out, err = h.out(ctx, tx); err != nil {
			return err
		}
	}
	_, err = events.Publish(ctx, tx, events.Event{WorkspaceID: wid, Type: "mailbox_history.updated", Admins: true,
		Data: map[string]any{"mailbox_id": mailboxID, "history": out}})
	return err
}

// endHistory drops a mailbox's import, because the mailbox no longer reads the mail it was
// about: it moved to another account, server or way of receiving. The tickets stay.
func endHistory(ctx context.Context, tx pgx.Tx, wid, mailboxID uuid.UUID) error {
	tag, err := tx.Exec(ctx, `DELETE FROM mailbox_history WHERE workspace_id = $1 AND mailbox_id = $2`, wid, mailboxID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return publishHistory(ctx, tx, wid, mailboxID)
}

// historyFolders are the folders an import of m can cover: the ones it reads, or the inbox
// alone through a provider's API.
func (m *mailboxRow) historyFolders() []string {
	if m.readsAPI() {
		return []string{inboxFolder}
	}
	return m.folders()
}

// historyAvailable reports whether m's older email can be read: over IMAP, or with the
// permissions a Gmail or Microsoft connection that reads the inbox already has.
func (s *service) historyAvailable(ctx context.Context, q db.Querier, m *mailboxRow) (bool, error) {
	if !m.polled() {
		return false, nil
	}
	a, err := s.access(ctx, q, m.WorkspaceID)
	if err != nil {
		return false, err
	}
	if m.readsAPI() {
		return s.apiReceives(m.InboundKind, a), nil
	}
	return s.imapReceives(m, a), nil
}

func (s *service) historyState(ctx context.Context, q db.Querier, m *mailboxRow) (*historyOutput, error) {
	out := &historyOutput{}
	var err error
	if out.Body.Available, err = s.historyAvailable(ctx, q, m); err != nil {
		return nil, err
	}
	out.Body.Folders = []string{}
	if m.polled() {
		out.Body.Folders = m.historyFolders()
	}
	h, err := loadMailboxHistory(ctx, q, m.WorkspaceID, m.ID)
	if err != nil || h == nil {
		return out, err
	}
	out.Body.History, err = h.out(ctx, q)
	return out, err
}

// queueHistory queues a run of the import.
func (s *service) queueHistory(ctx context.Context, tx pgx.Tx, mailboxID uuid.UUID) error {
	_, err := s.d.Jobs.InsertTx(ctx, tx, jobs.MailboxHistoryArgs{MailboxID: mailboxID}, historyInsertOpts())
	return err
}

func historyInsertOpts() *river.InsertOpts {
	return &river.InsertOpts{Queue: jobs.QueueHistory, MaxAttempts: 1}
}

// historySince checks the start of an import's scope: in the past, from 1970 on.
func historySince(since *time.Time) (*time.Time, error) {
	if since == nil {
		return nil, nil
	}
	if !since.Before(time.Now()) || since.Year() < 1970 {
		return nil, httpx.Validation("Choose a date in the past.")
	}
	t := since.UTC()
	return &t, nil
}

// Routes.

type historyOutput struct {
	Body MailboxHistoryState
}

type historyStartInput struct {
	ID   string `path:"id"`
	Body struct {
		Since   *time.Time `json:"since,omitempty" doc:"Mail received from then on; null or left out brings over all of it"`
		Folders []string   `json:"folders,omitempty" maxItems:"10" doc:"Some of the mailbox's folders; empty or left out covers all of them"`
	}
}

type historyPauseInput struct {
	ID   string `path:"id"`
	Body struct {
		Paused bool `json:"paused"`
	}
}

// errNoHistory answers a change of an import that was never started.
func errNoHistory() error { return httpx.NotFound("Older email import") }

func (s *service) registerHistoryRoutes(api huma.API) {
	tags := []string{"Mailboxes"}
	// admin loads the mailbox an admin asks about.
	admin := func(ctx context.Context, rawID string, scope string) (*auth.Principal, *mailboxRow, error) {
		p, err := auth.RequireWorkspace(ctx, auth.RoleAdmin, scope)
		if err != nil {
			return nil, nil, httpx.Wrap(err)
		}
		id, err := parseID(rawID)
		if err != nil {
			return nil, nil, err
		}
		m, err := loadMailbox(ctx, s.d.DB.Pool, p.WorkspaceID, id)
		if err != nil {
			return nil, nil, wrapMailboxErr(err)
		}
		return p, m, nil
	}
	// change runs fn on the locked import and answers the mailbox's state after it.
	change := func(ctx context.Context, rawID string, fn func(ctx context.Context, tx pgx.Tx, p *auth.Principal, m *mailboxRow, h *historyRow) error) (*historyOutput, error) {
		p, m, err := admin(ctx, rawID, auth.ScopeSettingsWrite)
		if err != nil {
			return nil, err
		}
		err = s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
			if err := lockWorkspaceForMailboxWrite(ctx, tx, p.WorkspaceID); err != nil {
				return err
			}
			h, err := scanHistory(tx.QueryRow(ctx, `SELECT `+historyColumns+` FROM mailbox_history WHERE workspace_id = $1 AND mailbox_id = $2 FOR UPDATE`,
				p.WorkspaceID, m.ID))
			if db.IsNotFound(err) {
				return errNoHistory()
			}
			if err != nil {
				return err
			}
			return fn(ctx, tx, p, m, h)
		})
		if err != nil {
			return nil, httpx.Wrap(err)
		}
		out, err := s.historyState(ctx, s.d.DB.Pool, m)
		if err != nil {
			return nil, httpx.Wrap(err)
		}
		return out, nil
	}
	log := func(ctx context.Context, tx pgx.Tx, p *auth.Principal, m *mailboxRow, action string, since *time.Time, folders []string) error {
		return audit.Log(ctx, tx, p, p.WorkspaceID, "mailbox.history_import", "mailbox", &m.ID,
			map[string]any{"action": action, "since": since, "folders": folders, "email": m.Email})
	}

	huma.Register(api, huma.Operation{OperationID: "get-mailbox-history", Method: http.MethodGet, Path: "/v1/mailboxes/{id}/history",
		Summary: "Get a mailbox's import of older email", Tags: tags},
		func(ctx context.Context, in *idInput) (*historyOutput, error) {
			_, m, err := admin(ctx, in.ID, auth.ScopeSettingsRead)
			if err != nil {
				return nil, err
			}
			out, err := s.historyState(ctx, s.d.DB.Pool, m)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "start-mailbox-history", Method: http.MethodPut, Path: "/v1/mailboxes/{id}/history",
		Summary: "Import a mailbox's older email", Tags: tags,
		Description: "Brings conversations from before the live sync over as closed tickets, newest first, with the team's answers from the Sent folder. Nobody is notified, nothing is sent and nothing changes on the mail server. Starting again with an earlier date goes on further back and brings nothing over twice. 422 history_unavailable for a mailbox whose inbox opendesk does not read."},
		func(ctx context.Context, in *historyStartInput) (*historyOutput, error) {
			p, m, err := admin(ctx, in.ID, auth.ScopeSettingsWrite)
			if err != nil {
				return nil, err
			}
			since, err := historySince(in.Body.Since)
			if err != nil {
				return nil, err
			}
			ok, err := s.historyAvailable(ctx, s.d.DB.Pool, m)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if !ok {
				return nil, httpx.E(http.StatusUnprocessableEntity, "history_unavailable", "opendesk can only bring over older email of a mailbox whose inbox it reads.")
			}
			folders := []string{}
			for _, f := range m.historyFolders() {
				if len(in.Body.Folders) == 0 || slices.Contains(in.Body.Folders, f) {
					folders = append(folders, f)
				}
			}
			for _, f := range in.Body.Folders {
				if !slices.Contains(folders, f) {
					return nil, httpx.Validation("Choose from the folders this mailbox takes email from.")
				}
			}
			err = s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
				if err := lockWorkspaceForMailboxWrite(ctx, tx, p.WorkspaceID); err != nil {
					return err
				}
				// Found before, it goes on with what is left: folders are listed again for mail
				// further back, and sent mail that had no conversation yet may have one now.
				tag, err := tx.Exec(ctx, `INSERT INTO mailbox_history (mailbox_id, workspace_id, requested_by, status, since, folders)
					VALUES ($1, $2, $3, 'waiting', $4, $5)
					ON CONFLICT (mailbox_id) DO UPDATE SET requested_by = $3, status = 'waiting', phase = 'listing', since = $4, folders = $5,
						sent_folder = '', skipped_folders = '{}', started_at = now(), finished_at = NULL, next_run_at = NULL, run_id = NULL, lease_until = NULL,
						cursor = (SELECT COALESCE(jsonb_object_agg(key, jsonb_build_object('validity', value->'validity')), '{}') FROM jsonb_each(mailbox_history.cursor)),
						failures = 0, last_error = '', reached = NULL, updated_at = now()
					WHERE mailbox_history.status <> 'undoing'`, m.ID, p.WorkspaceID, p.ActorUserID(), since, folders)
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					return httpx.Conflict("The last import is still being undone. Try again when it is done.")
				}
				if _, err := tx.Exec(ctx, `WITH again AS (UPDATE mailbox_history_messages SET state = 'pending', reason = ''
						WHERE workspace_id = $1 AND mailbox_id = $2 AND state = 'skipped' AND reason = 'no_conversation' RETURNING 1)
					UPDATE mailbox_history SET skipped = skipped - (SELECT count(*) FROM again) WHERE workspace_id = $1 AND mailbox_id = $2`,
					p.WorkspaceID, m.ID); err != nil {
					return err
				}
				if err := log(ctx, tx, p, m, "started", since, folders); err != nil {
					return err
				}
				if err := s.queueHistory(ctx, tx, m.ID); err != nil {
					return err
				}
				return publishHistory(ctx, tx, p.WorkspaceID, m.ID)
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			out, err := s.historyState(ctx, s.d.DB.Pool, m)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "pause-mailbox-history", Method: http.MethodPatch, Path: "/v1/mailboxes/{id}/history",
		Summary: "Pause or resume an import of older email", Tags: tags,
		Description: "paused false also tries a failed import again, from where it stopped."},
		func(ctx context.Context, in *historyPauseInput) (*historyOutput, error) {
			return change(ctx, in.ID, func(ctx context.Context, tx pgx.Tx, p *auth.Principal, m *mailboxRow, h *historyRow) error {
				status, action := HistoryPaused, "paused"
				switch {
				case h.Status == HistoryDone || h.Status == HistoryCanceled || h.Status == HistoryUndoing || h.Status == HistoryUndone,
					in.Body.Paused && h.Status == HistoryFailed:
					return httpx.Validation("This import has ended. Start it again instead.")
				case in.Body.Paused == (h.Status == HistoryPaused) && h.Status != HistoryFailed:
					return nil // already so
				case !in.Body.Paused:
					status, action = HistoryWaiting, "resumed"
				}
				if _, err := tx.Exec(ctx, `UPDATE mailbox_history SET status = $3, last_error = '', failures = 0, next_run_at = NULL, run_id = NULL,
					lease_until = NULL, finished_at = NULL, updated_at = now() WHERE workspace_id = $1 AND mailbox_id = $2`, p.WorkspaceID, m.ID, status); err != nil {
					return err
				}
				if err := log(ctx, tx, p, m, action, h.Since, h.Folders); err != nil {
					return err
				}
				if status == HistoryWaiting {
					if err := s.queueHistory(ctx, tx, m.ID); err != nil {
						return err
					}
				}
				return publishHistory(ctx, tx, p.WorkspaceID, m.ID)
			})
		})

	huma.Register(api, huma.Operation{OperationID: "stop-mailbox-history", Method: http.MethodDelete, Path: "/v1/mailboxes/{id}/history",
		Summary: "Stop an import of older email", Description: "What it brought over stays.", Tags: tags},
		func(ctx context.Context, in *idInput) (*historyOutput, error) {
			return change(ctx, in.ID, func(ctx context.Context, tx pgx.Tx, p *auth.Principal, m *mailboxRow, h *historyRow) error {
				if h.Status != HistoryWaiting && h.Status != HistoryRunning && h.Status != HistoryPaused && h.Status != HistoryFailed {
					return nil
				}
				if _, err := tx.Exec(ctx, `UPDATE mailbox_history SET status = 'canceled', finished_at = now(), run_id = NULL, lease_until = NULL,
					last_error = '', updated_at = now() WHERE workspace_id = $1 AND mailbox_id = $2`, p.WorkspaceID, m.ID); err != nil {
					return err
				}
				if err := log(ctx, tx, p, m, "canceled", h.Since, h.Folders); err != nil {
					return err
				}
				return publishHistory(ctx, tx, p.WorkspaceID, m.ID)
			})
		})

	huma.Register(api, huma.Operation{OperationID: "undo-mailbox-history", Method: http.MethodPost, Path: "/v1/mailboxes/{id}/history/undo",
		Summary: "Undo an import of older email", Tags: tags,
		Description: "Removes the tickets and contacts the import created, except those somebody worked on since, and the older emails it added to other tickets. Nothing changes on the mail server."},
		func(ctx context.Context, in *idInput) (*historyOutput, error) {
			return change(ctx, in.ID, func(ctx context.Context, tx pgx.Tx, p *auth.Principal, m *mailboxRow, h *historyRow) error {
				if h.active() {
					return httpx.Conflict("Pause or stop the import first.")
				}
				if h.Imported == 0 {
					return httpx.Validation("There is nothing to undo.")
				}
				if _, err := tx.Exec(ctx, `UPDATE mailbox_history SET status = 'undoing', finished_at = NULL, failures = 0, last_error = '',
					next_run_at = NULL, run_id = NULL, lease_until = NULL, updated_at = now() WHERE workspace_id = $1 AND mailbox_id = $2`, p.WorkspaceID, m.ID); err != nil {
					return err
				}
				if err := log(ctx, tx, p, m, "undone", h.Since, h.Folders); err != nil {
					return err
				}
				if err := s.queueHistory(ctx, tx, m.ID); err != nil {
					return err
				}
				return publishHistory(ctx, tx, p.WorkspaceID, m.ID)
			})
		})
}

// errHistoryStopped: the import was paused, stopped, undone or taken over by another run
// while this one worked. What was being written is rolled back.
var errHistoryStopped = errors.New("the import changed meanwhile")
