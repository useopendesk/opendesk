package domain

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/useopendesk/opendesk/internal/events"
	"github.com/useopendesk/opendesk/internal/jobs"
)

// pushJobs enqueues push deliveries in the transaction of what they are about. It is set at
// boot (internal/app); without it notifications stay in-app.
var pushJobs atomic.Pointer[river.Client[pgx.Tx]]

// ConfigurePush turns pushes and badge updates on; nil turns them off.
func ConfigurePush(jc Jobs) { pushJobs.Store(jc) }

// PushJobs is the client pushes are queued with, nil when they are off.
func PushJobs() Jobs { return pushJobs.Load() }

// EnqueueBadge queues a badge update for a user with a phone, in tx.
func EnqueueBadge(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	jc := PushJobs()
	if jc == nil {
		return nil
	}
	var phone bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM push_devices WHERE user_id = $1)`, userID).Scan(&phone); err != nil || !phone {
		return err
	}
	_, err := jc.InsertTx(ctx, tx, jobs.PushBadgeArgs{UserID: userID}, &river.InsertOpts{MaxAttempts: 2})
	return err
}

// SettledSQL is true for a new_ticket or customer_replied notification n whose ticket t was
// taken care of after it was made: a member or an API key replied to the customer, someone
// else was assigned, or the ticket was solved, closed or marked spam. It needs nobody any
// more, so it is read and never emailed (contracts/api.md "Notification preferences and
// emails"). Replies a rule or an automation sent (author_type system) do not count.
const SettledSQL = `COALESCE(n.type IN ('new_ticket', 'customer_replied') AND (
	t.status IN ('solved', 'closed') OR t.spam
	OR (t.assignee_id IS NOT NULL AND (n.type = 'new_ticket' OR t.assignee_id <> n.user_id))
	OR EXISTS (SELECT 1 FROM messages m WHERE m.workspace_id = n.workspace_id AND m.ticket_id = n.ticket_id
		AND m.kind = 'reply' AND m.direction = 'outbound' AND m.author_type IN ('user', 'api')
		AND m.deleted_at IS NULL AND m.created_at > n.created_at)), false)`

// settlingChanges are the ticket changes that can settle its notifications: last_message_at
// is a reply.
var settlingChanges = []string{"status", "spam", "assignee_id", "last_message_at"}

func settles(changes []string) bool {
	return slices.ContainsFunc(changes, func(c string) bool { return slices.Contains(settlingChanges, c) })
}

// SettleNotifications marks a ticket's settled notifications read, every one of them once the
// ticket is deleted, and tells each recipient's windows and phones. PublishTicketUpdated runs
// it, so an unread count never keeps a ticket that was dealt with without being opened.
func SettleNotifications(ctx context.Context, tx pgx.Tx, wid, ticketID uuid.UUID) error {
	rows, err := tx.Query(ctx, `UPDATE notifications n SET read_at = now() FROM tickets t
		WHERE n.workspace_id = $1 AND n.ticket_id = $2 AND n.read_at IS NULL
			AND t.id = n.ticket_id AND t.workspace_id = n.workspace_id AND (t.deleted_at IS NOT NULL OR `+SettledSQL+`)
		RETURNING n.id, n.user_id, n.read_at`, wid, ticketID)
	if err != nil {
		return fmt.Errorf("settle notifications: %w", err)
	}
	read := map[uuid.UUID][]uuid.UUID{}
	var users []uuid.UUID
	var id, uid uuid.UUID
	var readAt time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &uid, &readAt}, func() error {
		if _, ok := read[uid]; !ok {
			users = append(users, uid)
		}
		read[uid] = append(read[uid], id)
		return nil
	}); err != nil {
		return fmt.Errorf("settle notifications: %w", err)
	}
	for _, u := range users {
		if _, err := events.Publish(ctx, tx, events.Event{WorkspaceID: wid, Type: "notification.read",
			Users: []uuid.UUID{u}, Data: map[string]any{"ids": read[u], "read_at": readAt}}); err != nil {
			return err
		}
		if err := EnqueueBadge(ctx, tx, u); err != nil {
			return err
		}
	}
	return nil
}
