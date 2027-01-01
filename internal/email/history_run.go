package email

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/jobs"
	"github.com/useopendesk/opendesk/internal/products"
)

// One run of an import of older email. A run holds the import by its run_id for as long as it
// keeps writing (lease_until); every write checks that it still does, so a pause or a stop
// takes effect at once, and an import whose worker died is taken up again when the lease ends.
// Every email is one transaction with its place and the counts, so a run cut off anywhere goes
// on with the next email.

const (
	// historyRunTime is how long a run works before the next one takes over: short enough
	// for its own short IMAP session, and for other mailboxes to get their turn.
	historyRunTime = 50 * time.Second
	// historyLease is how long an import is held after each write.
	historyLease = 3 * time.Minute
	// historyRetries is how many runs in a row may fail before the import stops and says why;
	// a refused sign-in stops it sooner, so a changed password does not lock the account.
	historyRetries     = 12
	historyAuthRetries = 3
	// historyMailRetries is how often one email may fail before it is left out as unreadable.
	historyMailRetries = 3
	// historyParked is how long an import waits while its mailbox cannot be read at all: turned
	// off, its workspace suspended or without Tickets.
	historyParked = 10 * time.Minute
	// historyPublishEvery bounds how often admins are told how far it got.
	historyPublishEvery = 2 * time.Second
)

type mailboxHistoryWorker struct {
	river.WorkerDefaults[jobs.MailboxHistoryArgs]
	s *service
}

func (w *mailboxHistoryWorker) Timeout(*river.Job[jobs.MailboxHistoryArgs]) time.Duration {
	return sessionTimeout + time.Minute
}

func (w *mailboxHistoryWorker) Work(ctx context.Context, job *river.Job[jobs.MailboxHistoryArgs]) error {
	return w.s.runHistory(ctx, job.Args.MailboxID)
}

// enqueueHistory queues a run for every import whose next one is due or whose last run died.
func (s *service) enqueueHistory(ctx context.Context) error {
	rows, err := s.d.DB.Pool.Query(ctx, `SELECT mailbox_id FROM mailbox_history WHERE status IN ('waiting', 'running', 'undoing')
		AND (next_run_at IS NULL OR next_run_at <= now()) AND (lease_until IS NULL OR lease_until < now())
		AND NOT EXISTS (SELECT 1 FROM river_job j WHERE j.kind = $1 AND j.state = 'available' AND j.args->>'mailbox_id' = mailbox_history.mailbox_id::text)`,
		jobs.MailboxHistoryArgs{}.Kind())
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(list) == 0 {
		return err
	}
	params := make([]river.InsertManyParams, 0, len(list))
	for _, id := range list {
		params = append(params, river.InsertManyParams{Args: jobs.MailboxHistoryArgs{MailboxID: id}, InsertOpts: historyInsertOpts()})
	}
	_, err = s.d.Jobs.InsertMany(ctx, params)
	return err
}

// historyRun is one run's hold on an import.
type historyRun struct {
	s        *service
	id       uuid.UUID
	h        *historyRow
	m        *mailboxRow
	deadline time.Time
	// published is when admins were last told how far it got.
	published time.Time
	files     historyFiles
}

// errHistoryWait leaves the import waiting for a while, which is not a failure.
type errHistoryWait struct{ after time.Duration }

func (e errHistoryWait) Error() string { return "the import waits" }

// errHistoryEnds stops an import with a reason an admin can act on.
type errHistoryEnds struct{ msg string }

func (e errHistoryEnds) Error() string { return e.msg }

// more reports whether the run may take another step.
func (r *historyRun) more(ctx context.Context) bool {
	return ctx.Err() == nil && timeNow().Before(r.deadline)
}

// claimHistory takes the import for a run, nil when it has nothing to do or is held.
func (s *service) claimHistory(ctx context.Context, mailboxID uuid.UUID) (*historyRun, error) {
	r := &historyRun{s: s, id: uuid.New(), deadline: timeNow().Add(historyRunTime)}
	err := s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		const due = ` FROM mailbox_history WHERE mailbox_id = $1 AND status IN ('waiting', 'running', 'undoing')
			AND (next_run_at IS NULL OR next_run_at <= now()) AND (lease_until IS NULL OR lease_until < now())`
		var wid uuid.UUID
		var status string
		err := tx.QueryRow(ctx, `SELECT workspace_id`+due, mailboxID).Scan(&wid)
		if err != nil {
			return err
		}
		if err := lockWorkspaceForMailboxWrite(ctx, tx, wid); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT status`+due+` FOR UPDATE`, mailboxID).Scan(&status); err != nil {
			return err
		}
		if r.h, err = scanHistory(tx.QueryRow(ctx, `UPDATE mailbox_history SET run_id = $2, lease_until = now() + $3::interval, next_run_at = NULL,
			status = CASE WHEN status = 'undoing' THEN status ELSE 'running' END, updated_at = now()
			WHERE mailbox_id = $1 RETURNING `+historyColumns, mailboxID, r.id, interval(historyLease))); err != nil {
			return err
		}
		if r.m, err = loadMailbox(ctx, tx, wid, mailboxID); err != nil {
			return err
		}
		if status == HistoryWaiting && r.h.LastError == "" {
			r.published = timeNow()
			return publishHistory(ctx, tx, wid, mailboxID)
		}
		return nil
	})
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func interval(d time.Duration) string { return fmt.Sprintf("%d seconds", int(d.Seconds())) }

// hold makes sure, in a write's transaction, that the run still has the import, and keeps it a
// while longer. Everything that changes an import locks the workspace first, in the order
// mailbox changes and ticket numbers take their locks. A run that lost the import gets errHistoryStopped and writes nothing.
func (r *historyRun) hold(ctx context.Context, tx pgx.Tx) error {
	if err := lockWorkspaceForMailboxWrite(ctx, tx, r.h.WorkspaceID); err != nil {
		if db.IsNotFound(err) {
			return errHistoryStopped
		}
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE mailbox_history SET lease_until = now() + $4::interval
		WHERE workspace_id = $1 AND mailbox_id = $2 AND run_id = $3 AND status IN ('running', 'undoing')`,
		r.h.WorkspaceID, r.h.MailboxID, r.id, interval(historyLease))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errHistoryStopped
	}
	return nil
}

// historyCounts is what one write adds to an import's counts.
type historyCounts struct {
	conversations, total, imported, present, skipped, tooLarge, unreadable, filesLeftOut int
	reached                                                                              *time.Time
}

// count adds to the import's counts in a write's transaction and, now and then, tells admins.
func (r *historyRun) count(ctx context.Context, tx pgx.Tx, c historyCounts) error {
	if _, err := tx.Exec(ctx, `UPDATE mailbox_history SET conversations = conversations + $3, total = total + $4, imported = imported + $5,
		present = present + $6, skipped = skipped + $7, too_large = too_large + $8, unreadable = unreadable + $9, files_left_out = files_left_out + $10,
		reached = LEAST(reached, $11), failures = 0, last_error = '', updated_at = now() WHERE workspace_id = $1 AND mailbox_id = $2`,
		r.h.WorkspaceID, r.h.MailboxID, c.conversations, c.total, c.imported, c.present, c.skipped, c.tooLarge, c.unreadable, c.filesLeftOut, c.reached); err != nil {
		return err
	}
	r.h.failures = 0
	if timeNow().Sub(r.published) < historyPublishEvery {
		return nil
	}
	r.published = timeNow()
	return publishHistory(ctx, tx, r.h.WorkspaceID, r.h.MailboxID)
}

// savePlaces stores how far the folders were listed.
func (r *historyRun) savePlaces(ctx context.Context, tx pgx.Tx) error {
	b, err := json.Marshal(r.h.cursor)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE mailbox_history SET cursor = $3, sent_folder = $4, skipped_folders = $5, phase = $6
		WHERE workspace_id = $1 AND mailbox_id = $2`, r.h.WorkspaceID, r.h.MailboxID, b, r.h.sent, r.h.SkippedFolders, r.h.Phase)
	return err
}

// runHistory works on a mailbox's import (or its undo) for a while and stores how it went.
func (s *service) runHistory(ctx context.Context, mailboxID uuid.UUID) error {
	r, err := s.claimHistory(ctx, mailboxID)
	if err != nil || r == nil {
		return err
	}
	done := false
	if r.h.Status == HistoryUndoing {
		done, err = r.undo(ctx)
	} else if err = r.ready(ctx); err == nil {
		done, err = r.step(ctx)
	}
	if ctx.Err() != nil && err != nil {
		err = nil // stopped with the worker: the next run goes on
	}
	// The run's end is stored even when the job's own time ran out.
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return r.end(bg, done, err)
}

// ready reports, as an error, why the mailbox's mail cannot be read now. Nothing is asked of
// its server then.
func (r *historyRun) ready(ctx context.Context) error {
	s := r.s
	if r.m.Status == "disabled" {
		return errHistoryWait{historyParked}
	}
	if suspended, err := domain.WorkspaceSuspended(ctx, s.d.DB.Pool, r.m.WorkspaceID); err != nil || suspended {
		if err != nil {
			return err
		}
		return errHistoryWait{historyParked}
	}
	if err := products.Hold(ctx, s.d.DB.Pool, r.m.WorkspaceID); err != nil {
		if errors.Is(err, products.ErrHeld) {
			return errHistoryWait{historyParked}
		}
		return err
	}
	ok, err := s.historyAvailable(ctx, s.d.DB.Pool, r.m)
	if err != nil {
		return err
	}
	if !ok {
		return errHistoryWait{historyParked}
	}
	return nil
}

// end stores how a run went: the next one is queued, or due later, or the import is over.
func (r *historyRun) end(ctx context.Context, done bool, runErr error) error {
	s := r.s
	if errors.Is(runErr, errHistoryStopped) {
		return nil
	}
	status, lastError, failures := r.h.Status, "", 0
	var after time.Duration
	var wait errHistoryWait
	var ends errHistoryEnds
	undoing := r.h.Status == HistoryUndoing
	switch {
	case runErr == nil && done && undoing:
		status = HistoryUndone
	case runErr == nil && done:
		status = HistoryDone
	case runErr == nil:
	case errors.As(runErr, &wait):
		status, after = HistoryWaiting, wait.after
	case errors.As(runErr, &ends):
		status, lastError = HistoryFailed, ends.msg
	default:
		// safeError never holds more than the server's own words.
		s.log.Warn("older email import run failed", "mailbox_id", r.h.MailboxID, "workspace_id", r.h.WorkspaceID, "failures", r.h.failures+1, "err", runErr)
		lastError, failures = safeError(runErr), r.h.failures+1
		after = min(time.Minute<<min(failures-1, 6), time.Hour)
		var ie *imapError
		refused := errors.Is(runErr, errReconnect) || errors.As(runErr, &ie) && ie.auth
		switch {
		case undoing: // an undo is always seen through
		case failures >= historyRetries || refused && failures >= historyAuthRetries:
			status = HistoryFailed
		default:
			status = HistoryWaiting
		}
	}
	return s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := lockWorkspaceForMailboxWrite(ctx, tx, r.h.WorkspaceID); err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE mailbox_history SET status = $4, last_error = $5, failures = $6, run_id = NULL, lease_until = NULL,
			next_run_at = CASE WHEN $7 > 0 THEN now() + make_interval(secs => $7) END,
			finished_at = CASE WHEN $4 IN ('done', 'failed', 'undone') THEN now() END, updated_at = now()
			WHERE workspace_id = $1 AND mailbox_id = $2 AND run_id = $3`,
			r.h.WorkspaceID, r.h.MailboxID, r.id, status, lastError, failures, after.Seconds())
		if err != nil || tag.RowsAffected() == 0 {
			return err // paused, stopped or started again meanwhile
		}
		if runErr == nil && !done {
			if err := s.queueHistory(ctx, tx, r.h.MailboxID); err != nil {
				return err
			}
		}
		return publishHistory(ctx, tx, r.h.WorkspaceID, r.h.MailboxID)
	})
}

// step lists folders, then brings conversations over, until the run's time is up (false) or
// everything is done (true).
func (r *historyRun) step(ctx context.Context) (bool, error) {
	rd, err := r.s.historyReader(ctx, r.m, r.h)
	if err != nil {
		return false, err
	}
	defer rd.close()
	for r.more(ctx) {
		if r.h.Phase == historyListing {
			if err := r.list(ctx, rd); err != nil {
				return false, err
			}
			continue
		}
		done, err := r.bring(ctx, rd)
		if errors.Is(err, errHistoryRelist) {
			continue
		}
		if err != nil || done {
			return done, err
		}
	}
	return false, nil
}
