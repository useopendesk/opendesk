package email

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Undoing an import of older email, by the rules the help desk importers undo by
// (contracts/imports.md "Undo"): what it created goes, except what somebody worked on since.

// historyUndoBatch is how many rows one undo transaction removes.
const historyUndoBatch = 100

// undo removes what the import wrote until the run's time is up, or reports it is all gone.
func (r *historyRun) undo(ctx context.Context) (bool, error) {
	for _, step := range []func(context.Context, pgx.Tx) (int, []string, error){r.undoTickets, r.undoMessages, r.undoContacts} {
		for {
			if !r.more(ctx) {
				return false, ctx.Err()
			}
			var n int
			var files []string
			err := r.s.d.DB.Tx(ctx, func(tx pgx.Tx) (err error) {
				if err = r.hold(ctx, tx); err != nil {
					return err
				}
				if n, files, err = step(ctx, tx); err != nil {
					return err
				}
				return r.count(ctx, tx, historyCounts{})
			})
			if err != nil {
				return false, err
			}
			for _, key := range files {
				_ = r.s.d.Storage.Delete(context.WithoutCancel(ctx), key)
			}
			if n == 0 {
				break
			}
		}
	}
	return true, r.s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := r.hold(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mailbox_history_messages WHERE workspace_id = $1 AND mailbox_id = $2`, r.h.WorkspaceID, r.h.MailboxID); err != nil {
			return err
		}
		// conversations is left at what stays.
		_, err := tx.Exec(ctx, `UPDATE mailbox_history SET total = 0, imported = 0, present = 0, skipped = 0, too_large = 0, unreadable = 0,
			files_left_out = 0, reached = NULL, cursor = '{}', phase = 'listing' WHERE workspace_id = $1 AND mailbox_id = $2`, r.h.WorkspaceID, r.h.MailboxID)
		return err
	})
}

func collectIDs(rows pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// undoTickets removes the tickets the import opened. One that somebody worked on stays with
// everything on it: it was reopened or has a message, an entry on its timeline or a follow-up
// ticket of its own.
func (r *historyRun) undoTickets(ctx context.Context, tx pgx.Tx) (int, []string, error) {
	wid, mid := r.h.WorkspaceID, r.h.MailboxID
	list, err := collectIDs(tx.Query(ctx, `SELECT DISTINCT ticket_id FROM mailbox_history_messages
		WHERE workspace_id = $1 AND mailbox_id = $2 AND ticket_id IS NOT NULL AND ticket_created ORDER BY ticket_id LIMIT $3`, wid, mid, historyUndoBatch))
	if err != nil || len(list) == 0 {
		return 0, nil, err
	}
	gone, err := collectIDs(tx.Query(ctx, `SELECT t.id FROM tickets t WHERE t.workspace_id = $1 AND t.id = ANY($3) AND `+importedTicketSQL+`
		AND NOT EXISTS (SELECT 1 FROM activities a WHERE a.workspace_id = $1 AND a.ticket_id = t.id)
		AND NOT t.id::text IN (SELECT f.custom->>'previous_ticket_id' FROM tickets f WHERE f.workspace_id = $1 AND f.custom->>'previous_ticket_id' IS NOT NULL)
		FOR UPDATE OF t`, wid, mid, list))
	if err != nil {
		return 0, nil, err
	}
	var kept int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tickets WHERE workspace_id = $1 AND id = ANY($2) AND NOT id = ANY($3) AND deleted_at IS NULL`,
		wid, list, gone).Scan(&kept); err != nil {
		return 0, nil, err
	}
	files, err := r.removeMessages(ctx, tx, `ticket_id = ANY($2)`, gone)
	if err != nil {
		return 0, nil, err
	}
	var embeddings bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('ai_embeddings') IS NOT NULL`).Scan(&embeddings); err != nil {
		return 0, nil, err
	}
	if embeddings {
		if _, err := tx.Exec(ctx, `DELETE FROM ai_embeddings WHERE workspace_id = $1 AND kind = 'ticket' AND ref_id = ANY($2)`, wid, gone); err != nil {
			return 0, nil, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM tickets WHERE workspace_id = $1 AND id = ANY($2)`, wid, gone); err != nil {
		return 0, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE mailbox_history_messages SET ticket_id = NULL, message_id = NULL, ticket_created = false
		WHERE workspace_id = $1 AND mailbox_id = $2 AND ticket_id = ANY($3)`, wid, mid, list); err != nil {
		return 0, nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE mailbox_history SET conversations = GREATEST(conversations - $3, 0) WHERE workspace_id = $1 AND mailbox_id = $2`, wid, mid, len(list)-kept)
	return len(list), files, err
}

// undoMessages takes the older emails off the tickets that were there before the import.
func (r *historyRun) undoMessages(ctx context.Context, tx pgx.Tx) (int, []string, error) {
	wid, mid := r.h.WorkspaceID, r.h.MailboxID
	var ticket uuid.UUID
	rows, err := collectIDs(tx.Query(ctx, `SELECT ticket_id FROM mailbox_history_messages
		WHERE workspace_id = $1 AND mailbox_id = $2 AND ticket_id IS NOT NULL AND message_id IS NOT NULL LIMIT 1`, wid, mid))
	if err != nil || len(rows) == 0 {
		return 0, nil, err
	}
	ticket = rows[0]
	list, err := collectIDs(tx.Query(ctx, `SELECT message_id FROM mailbox_history_messages
		WHERE workspace_id = $1 AND mailbox_id = $2 AND ticket_id = $3 AND message_id IS NOT NULL`, wid, mid, ticket))
	if err != nil {
		return 0, nil, err
	}
	on, err := collectIDs(tx.Query(ctx, `SELECT DISTINCT ticket_id FROM messages WHERE workspace_id = $1 AND id = ANY($2)`, wid, list))
	if err != nil {
		return 0, nil, err
	}
	files, err := r.removeMessages(ctx, tx, `id = ANY($2)`, list)
	if err != nil {
		return 0, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE tickets t SET message_count = a.n, last_message_at = COALESCE(a.last_at, t.last_message_at), last_customer_message_at = a.last_in,
			last_message_preview = COALESCE((SELECT left(btrim(regexp_replace(m.body_text, '\s+', ' ', 'g')), 200) FROM messages m
				WHERE m.ticket_id = t.id AND m.kind = 'reply' ORDER BY m.created_at DESC, m.id DESC LIMIT 1), '')
		FROM unnest($2::uuid[]) o(id), LATERAL (SELECT count(*) AS n, max(created_at) AS last_at, max(created_at) FILTER (WHERE direction = 'inbound') AS last_in
			FROM messages WHERE ticket_id = o.id AND kind = 'reply') a
		WHERE t.workspace_id = $1 AND t.id = o.id`, wid, on); err != nil {
		return 0, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE mailbox_history_messages SET ticket_id = NULL, message_id = NULL WHERE workspace_id = $1 AND mailbox_id = $2 AND ticket_id = $3`,
		wid, mid, ticket); err != nil {
		return 0, nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE mailbox_history SET conversations = GREATEST(conversations - 1, 0) WHERE workspace_id = $1 AND mailbox_id = $2`, wid, mid)
	return 1, files, err
}

// removeMessages deletes messages with the record and the original of each email, and answers
// the storage keys of their files.
func (r *historyRun) removeMessages(ctx context.Context, tx pgx.Tx, where string, list []uuid.UUID) ([]string, error) {
	wid := r.h.WorkspaceID
	rows, err := tx.Query(ctx, `SELECT storage_key FROM attachments WHERE workspace_id = $1 AND message_id IN (SELECT id FROM messages WHERE workspace_id = $1 AND `+where+`)`, wid, list)
	if err != nil {
		return nil, err
	}
	files, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	inbound, err := collectIDs(tx.Query(ctx, `SELECT inbound_email_id FROM messages WHERE workspace_id = $1 AND inbound_email_id IS NOT NULL AND `+where, wid, list))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM messages WHERE workspace_id = $1 AND `+where, wid, list); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `DELETE FROM inbound_emails WHERE workspace_id = $1 AND mailbox_id = $2 AND id = ANY($3) RETURNING raw_storage_key`, wid, r.h.MailboxID, inbound)
	if err != nil {
		return nil, err
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, key := range raws {
		if key != "" {
			files = append(files, key)
		}
	}
	return files, nil
}

// undoContacts removes the contacts the import created that nothing else uses.
func (r *historyRun) undoContacts(ctx context.Context, tx pgx.Tx) (int, []string, error) {
	wid, mid := r.h.WorkspaceID, r.h.MailboxID
	rows, err := tx.Query(ctx, `SELECT id, contact_ids FROM mailbox_history_messages WHERE workspace_id = $1 AND mailbox_id = $2 AND contact_ids <> '{}' LIMIT $3`,
		wid, mid, historyUndoBatch)
	if err != nil {
		return 0, nil, err
	}
	var done []int64
	var contacts []uuid.UUID
	for rows.Next() {
		var id int64
		var c []uuid.UUID
		if err := rows.Scan(&id, &c); err != nil {
			rows.Close()
			return 0, nil, err
		}
		done, contacts = append(done, id), append(contacts, c...)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(done) == 0 {
		return 0, nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM contacts c WHERE c.workspace_id = $1 AND c.id = ANY($2)
		AND NOT EXISTS (SELECT 1 FROM tickets t WHERE t.contact_id = c.id)
		AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.author_contact_id = c.id)`, wid, contacts); err != nil {
		return 0, nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE mailbox_history_messages SET contact_ids = '{}' WHERE workspace_id = $1 AND mailbox_id = $2 AND id = ANY($3)`, wid, mid, done)
	return len(done), nil, err
}
