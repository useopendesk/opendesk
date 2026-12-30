package tickets_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/ids"
)

// A ticket dealt with from a list is never opened, so what it was announced with is read
// by the change itself: the bell, the desktop badge and the phone's never count it on.
func TestTakingCareOfATicketReadsItsNotifications(t *testing.T) {
	e, ws := newEnv(t)
	hd.ConfigurePush(e.D.Jobs)
	t.Cleanup(func() { hd.ConfigurePush(nil) })
	key := e.APIKey(ws, "tickets:write", "tickets:read")
	unread := func(tid uuid.UUID) (n int) {
		e.Scalar(`SELECT count(*) FROM notifications WHERE ticket_id = $1 AND type = 'new_ticket' AND read_at IS NULL`, &n, tid)
		return n
	}
	patch := func(body map[string]any) func(uuid.UUID) {
		return func(tid uuid.UUID) {
			e.Do("PATCH", "/v1/tickets/"+tid.String(), hdtest.Auth{Bearer: key}, body).Want(t, 200)
		}
	}
	for _, tc := range []struct {
		name string
		do   func(uuid.UUID)
		left bool
	}{
		{name: "closed", do: patch(map[string]any{"status": "closed"})},
		{name: "solved", do: patch(map[string]any{"status": "solved"})},
		{name: "spam", do: patch(map[string]any{"spam": true})},
		{name: "assigned", do: patch(map[string]any{"assignee_id": ws.Agent.ID})},
		{name: "answered", do: func(tid uuid.UUID) {
			e.Do("POST", "/v1/tickets/"+tid.String()+"/messages", hdtest.Auth{Bearer: key},
				map[string]any{"kind": "reply", "direction": "outbound", "body_html": "<p>Done</p>"}).Want(t, 201)
		}},
		{name: "deleted", do: func(tid uuid.UUID) {
			e.Do("DELETE", "/v1/tickets/"+tid.String(), ws.Owner.As(ws), nil).Want(t, 204)
		}},
		{name: "only reprioritized", do: patch(map[string]any{"priority": "high"}), left: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tid := customerTicket(t, e, ws, domain.NewTicket{Channel: "chat"})
			before := unread(tid)
			if before == 0 {
				t.Fatal("nobody was notified")
			}
			tc.do(tid)
			if got := unread(tid); tc.left && got != before || !tc.left && got != 0 {
				t.Errorf("%d of %d still unread", got, before)
			}
		})
	}

	// Each recipient's windows and phone hear of it; a mention still waits to be read.
	tid := customerTicket(t, e, ws, domain.NewTicket{Channel: "chat"})
	e.Exec(`INSERT INTO sessions (id, user_id, refresh_hash, expires_at) VALUES ($1, $2, $3, now() + interval '1 day')`,
		ids.New(), ws.Owner.ID, []byte(ids.New().String()))
	e.Exec(`INSERT INTO push_devices (id, user_id, session_id, platform, mode, environment, token_hash, token_sealed)
		SELECT $1, user_id, id, 'ios', 'direct', 'production', $3, $3 FROM sessions WHERE user_id = $2 ORDER BY created_at DESC LIMIT 1`,
		ids.New(), ws.Owner.ID, []byte(ids.New().String()))
	if err := e.D.DB.Tx(e.Ctx, func(tx pgx.Tx) error {
		return hd.Notify(e.Ctx, tx, ws.ID, ws.Owner.ID, hd.NotifyMentioned, &tid, nil)
	}); err != nil {
		t.Fatal(err)
	}
	patch(map[string]any{"status": "closed"})(tid)
	var typ string
	e.Scalar(`SELECT string_agg(type, ',') FROM notifications WHERE ticket_id = $1 AND read_at IS NULL`, &typ, tid)
	if typ != "mentioned" {
		t.Errorf("unread after closing: %q, want the mention alone", typ)
	}
	var told, badges int
	e.Scalar(`SELECT count(*) FROM events WHERE workspace_id = $1 AND type = 'notification.read'
		AND data->'ids' ? (SELECT id::text FROM notifications WHERE ticket_id = $2 AND user_id = $3 AND type = 'new_ticket')`, &told, ws.ID, tid, ws.Owner.ID)
	e.Scalar(`SELECT count(*) FROM river_job WHERE kind = 'push.badge' AND args->>'user_id' = $1`, &badges, ws.Owner.ID.String())
	if told != 1 || badges != 1 {
		t.Errorf("notification.read events %d, badge jobs %d, want one of each", told, badges)
	}
}
