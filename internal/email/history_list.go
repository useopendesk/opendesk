package email

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// The first phase of an import of older email: every email in scope gets a row
// (mailbox_history_messages) from its headers alone. Knowing all of them before the first is
// brought over is what makes each conversation one ticket, whichever folder its parts are in,
// and lets the import say how many there are.

// list takes the next step of listing: one page of the first folder that is not done.
func (r *historyRun) list(ctx context.Context, rd historyReader) error {
	if r.h.sent == "" && !r.h.cursor[historySentLooked].Done {
		name, err := rd.sentFolder(ctx)
		if err != nil {
			return err
		}
		r.h.sent = name
		r.h.cursor[historySentLooked] = historyPlace{Done: true}
	}
	folders := slices.DeleteFunc(slices.Clone(r.h.Folders), func(f string) bool {
		// A folder the mailbox stopped reading meanwhile is left alone.
		return f == r.h.sent || !slices.Contains(r.m.historyFolders(), f)
	})
	if r.h.sent != "" {
		folders = append(folders, r.h.sent)
	}
	for _, folder := range folders {
		place := r.h.cursor[folder]
		if place.Done {
			continue
		}
		found, next, err := rd.list(ctx, folder, place, r.h.Since, func(validity int64, ids []string) (map[string]bool, error) {
			return r.known(ctx, folder, validity, ids)
		})
		if skip, ok := err.(errFolderSkipped); ok {
			r.s.log.Info("older email folder skipped", "mailbox_id", r.h.MailboxID, "workspace_id", r.h.WorkspaceID, "reason", skip.msg)
			r.h.SkippedFolders = append(r.h.SkippedFolders, folder)
			if open := slices.ContainsFunc(folders, func(f string) bool { return f != r.h.sent && !slices.Contains(r.h.SkippedFolders, f) }); !open && folder != r.h.sent {
				return errHistoryEnds{skip.msg}
			}
			place.Done = true
			r.h.cursor[folder] = place
			return r.stage(ctx, folder, place, nil)
		}
		if err != nil {
			return err
		}
		return r.stage(ctx, folder, next, found)
	}
	r.h.Phase = historyImporting
	return r.stage(ctx, "", historyPlace{}, nil)
}

// historySentLooked marks, among the places, that the Sent folder was looked for. No folder
// has an empty name.
const historySentLooked = ""

// known is which of a folder's emails the import has found before.
func (r *historyRun) known(ctx context.Context, folder string, validity int64, ids []string) (map[string]bool, error) {
	rows, err := r.s.d.DB.Pool.Query(ctx, `SELECT remote_id FROM mailbox_history_messages
		WHERE workspace_id = $1 AND mailbox_id = $2 AND folder = $3 AND validity = $4 AND remote_id = ANY($5)`,
		r.h.WorkspaceID, r.h.MailboxID, folder, validity, ids)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, id := range list {
		out[id] = true
	}
	return out, nil
}

// stage stores a page of a folder's emails with its place, in one transaction. An email the
// import knows under the folder's old UIDs takes its new one and keeps what became of it.
func (r *historyRun) stage(ctx context.Context, folder string, place historyPlace, found []foundMail) error {
	own, err := r.s.ownAddresses(ctx, r.h.WorkspaceID)
	if err != nil {
		return err
	}
	self := r.m.addresses()
	previous, had := r.h.cursor[folder]
	if folder != "" {
		r.h.cursor[folder] = place
	}
	err = r.s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := r.hold(ctx, tx); err != nil {
			return err
		}
		var c historyCounts
		for _, f := range found {
			if r.h.Since != nil && f.dated.Before(*r.h.Since) {
				continue
			}
			if f.emailID != "" && place.Validity != 0 {
				tag, err := tx.Exec(ctx, `UPDATE mailbox_history_messages SET validity = $5, remote_id = $6 WHERE id = (
					SELECT id FROM mailbox_history_messages WHERE workspace_id = $1 AND mailbox_id = $2 AND folder = $3 AND email_id = $4
						AND validity <> $5 AND dated = $7 LIMIT 1)`,
					r.h.WorkspaceID, r.h.MailboxID, folder, f.emailID, place.Validity, f.id, f.dated.Truncate(time.Microsecond))
				if err != nil {
					return err
				}
				if tag.RowsAffected() > 0 {
					continue
				}
			}
			mine := slicesContainsFold(self, f.from)
			sent := folder == r.h.sent || mine && !f.list && slices.ContainsFunc(f.to, func(a string) bool { return !r.s.workspaceAddress(a, own) })
			state, reason := "pending", ""
			if sent && !mine && f.from != "" {
				// The account also sends as an address that is not this mailbox's.
				state, reason = "skipped", "other_sender"
			}
			refs, to := f.refs, f.to
			if refs == nil {
				refs = []string{}
			}
			if to == nil {
				to = []string{}
			}
			tag, err := tx.Exec(ctx, `INSERT INTO mailbox_history_messages (mailbox_id, workspace_id, folder, validity, remote_id, remote_thread, sent,
				email_id, refs, from_email, to_emails, dated, size, state, reason) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
				ON CONFLICT DO NOTHING`, r.h.MailboxID, r.h.WorkspaceID, folder, place.Validity, f.id, f.thread, sent,
				f.emailID, refs, f.from, to, f.dated, f.size, state, reason)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				c.total++
				if state == "skipped" {
					c.skipped++
				}
			}
		}
		if place.Done && place.Validity != 0 {
			// Listed again after its UIDs changed: what is not in the folder any more goes.
			tag, err := tx.Exec(ctx, `DELETE FROM mailbox_history_messages WHERE workspace_id = $1 AND mailbox_id = $2 AND folder = $3
				AND validity <> $4 AND state = 'pending'`, r.h.WorkspaceID, r.h.MailboxID, folder, place.Validity)
			if err != nil {
				return err
			}
			c.total -= int(tag.RowsAffected())
		}
		if err := r.savePlaces(ctx, tx); err != nil {
			return err
		}
		return r.count(ctx, tx, c)
	})
	if err != nil && folder != "" {
		// Nothing of the page was kept.
		delete(r.h.cursor, folder)
		if had {
			r.h.cursor[folder] = previous
		}
	}
	return err
}

// relist lists a folder again from the top, because its UIDs changed.
func (r *historyRun) relist(ctx context.Context, folder string) error {
	r.h.cursor[folder] = historyPlace{}
	r.h.Phase = historyListing
	return r.stage(ctx, "", historyPlace{}, nil)
}
