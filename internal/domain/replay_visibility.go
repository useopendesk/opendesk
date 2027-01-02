package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/events"
)

// HideReplay replaces, in replayed events (GET /v1/events), those about something p may not
// read now by their stand-in (events.Hide), whoever could read it when they were written:
// a ticket that is deleted or in a private team p does not see, a message, third-party
// thread or timeline entry that is in such a ticket now (a merge moves them), and a saved
// reply or view of such a team. ticket.deleted and ticket.hidden carry ids alone and tell a
// client to drop the ticket, so they stay as Since scoped them. A team event keeps the team,
// whose name everyone reads, without the members of one p does not see (contracts/teams.md).
func HideReplay(ctx context.Context, q db.Querier, p *auth.Principal, evs []events.Envelope) error {
	teams, err := HiddenTeams(ctx, q, p)
	if err != nil {
		return err
	}
	var all replayRefs
	refs := make([]replayRefs, len(evs))
	for i, e := range evs {
		switch e.Type {
		case events.HiddenType, "ticket.deleted", "ticket.hidden":
			continue
		}
		refs[i] = refsOf(e.Data)
		all.add(refs[i])
	}
	var assignee *uuid.UUID
	if p.Kind == auth.KindUser {
		assignee = &p.UserID
	}
	visible := `t.workspace_id = $1 AND t.deleted_at IS NULL AND ` + VisibleSQLUser("t", 2, 3)
	rows, err := q.Query(ctx, `
		SELECT r.id FROM unnest($4::uuid[]) r(id) WHERE NOT EXISTS (SELECT 1 FROM tickets t WHERE t.id = r.id AND `+visible+`)
		UNION ALL
		SELECT r.id FROM unnest($5::uuid[]) r(id) WHERE NOT EXISTS (SELECT 1 FROM messages m JOIN tickets t ON t.id = m.ticket_id
			WHERE m.workspace_id = $1 AND m.id = r.id AND `+visible+`)
		UNION ALL
		SELECT r.id FROM unnest($6::uuid[]) r(id) WHERE NOT EXISTS (SELECT 1 FROM ticket_threads th JOIN tickets t ON t.id = th.ticket_id
			WHERE th.workspace_id = $1 AND th.id = r.id AND `+visible+`)
		UNION ALL
		SELECT r.id FROM unnest($7::uuid[]) r(id) WHERE NOT EXISTS (SELECT 1 FROM activities a JOIN tickets t ON t.id = a.ticket_id
			WHERE a.workspace_id = $1 AND a.id = r.id AND `+visible+`)
		UNION ALL
		SELECT s.id FROM saved_replies s WHERE s.workspace_id = $1 AND s.id = ANY($8::uuid[]) AND s.team_id = ANY($2::uuid[])
		UNION ALL
		SELECT v.id FROM views v WHERE v.workspace_id = $1 AND v.id = ANY($9::uuid[]) AND v.team_id = ANY($2::uuid[])`,
		p.WorkspaceID, teams, assignee, all.tickets, all.messages, all.threads, all.activities, all.replies, all.views)
	if err != nil {
		return fmt.Errorf("replay visibility: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("replay visibility: %w", err)
	}
	// A team that became private hides what its events said, also of a row deleted since.
	hidden := make(map[uuid.UUID]bool, len(ids)+len(teams))
	for _, id := range append(ids, teams...) {
		hidden[id] = true
	}
	for i, r := range refs {
		if r.any(func(id uuid.UUID) bool { return hidden[id] }) {
			evs[i] = events.Hide(evs[i])
			continue
		}
		if evs[i].Type == "team.created" || evs[i].Type == "team.updated" {
			if evs[i].Data, err = withoutTeamMembers(evs[i].Data, hidden); err != nil {
				return fmt.Errorf("replay visibility: %w", err)
			}
		}
	}
	return nil
}

// withoutTeamMembers is a team event's data with the members of a hidden team left out.
func withoutTeamMembers(raw json.RawMessage, hidden map[uuid.UUID]bool) (json.RawMessage, error) {
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return raw, nil
	}
	team, _ := data["team"].(map[string]any)
	if id, err := uuid.Parse(asString(team["id"])); err != nil || !hidden[id] {
		return raw, nil
	}
	team["members"], team["member_ids"] = []any{}, []any{}
	return json.Marshal(data)
}

// InPrivateTeam reports whether an event's data is about something that is now in a private
// team outside granted: its ticket, a message, third-party thread or timeline entry it
// carries (a merge moves them), or a saved reply or view. What sends events out of the
// workspace asks it at the time it sends.
func InPrivateTeam(ctx context.Context, q db.Querier, wid uuid.UUID, data json.RawMessage, granted []uuid.UUID) (bool, error) {
	if granted == nil {
		granted = []uuid.UUID{}
	}
	r := refsOf(data)
	var private bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams tm WHERE tm.workspace_id = $1 AND tm.private AND NOT tm.id = ANY($2::uuid[]) AND (
			tm.id = ANY($3::uuid[])
			OR EXISTS (SELECT 1 FROM tickets t WHERE t.workspace_id = $1 AND t.team_id = tm.id AND (t.id = ANY($4::uuid[])
				OR t.id IN (SELECT ticket_id FROM messages WHERE workspace_id = $1 AND id = ANY($5::uuid[]))
				OR t.id IN (SELECT ticket_id FROM ticket_threads WHERE workspace_id = $1 AND id = ANY($6::uuid[]))
				OR t.id IN (SELECT ticket_id FROM activities WHERE workspace_id = $1 AND id = ANY($7::uuid[]))))
			OR EXISTS (SELECT 1 FROM saved_replies s WHERE s.workspace_id = $1 AND s.team_id = tm.id AND s.id = ANY($8::uuid[]))
			OR EXISTS (SELECT 1 FROM views v WHERE v.workspace_id = $1 AND v.team_id = tm.id AND v.id = ANY($9::uuid[]))))`,
		wid, granted, r.teams, r.tickets, r.messages, r.threads, r.activities, r.replies, r.views).Scan(&private)
	if err != nil {
		return false, fmt.Errorf("event in a private team: %w", err)
	}
	return private, nil
}

// replayRefs is what an event's data is about or quotes, by kind.
type replayRefs struct {
	tickets, messages, threads, activities, replies, views, teams []uuid.UUID
}

func (r *replayRefs) add(o replayRefs) {
	r.tickets = append(r.tickets, o.tickets...)
	r.messages = append(r.messages, o.messages...)
	r.threads = append(r.threads, o.threads...)
	r.activities = append(r.activities, o.activities...)
	r.replies = append(r.replies, o.replies...)
	r.views = append(r.views, o.views...)
}

func (r replayRefs) any(f func(uuid.UUID) bool) bool {
	for _, l := range [][]uuid.UUID{r.tickets, r.messages, r.threads, r.activities, r.replies, r.views, r.teams} {
		if slices.ContainsFunc(l, f) {
			return true
		}
	}
	return false
}

// refsOf reads the ids in an event's data at the places events.TicketOf finds its ticket,
// and those of the rows it carries.
func refsOf(raw json.RawMessage) replayRefs {
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return replayRefs{}
	}
	at := func(path ...string) []uuid.UUID {
		var v any = data
		for _, k := range path {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		if id, err := uuid.Parse(asString(v)); err == nil {
			return []uuid.UUID{id}
		}
		return nil
	}
	return replayRefs{
		tickets: slices.Concat(at("ticket_id"), at("ticket", "id"), at("message", "ticket_id"), at("activity", "ticket_id"),
			at("notification", "ticket", "id")),
		messages:   slices.Concat(at("message", "id"), at("ticket", "last_note", "id"), at("notification", "data", "message_id")),
		threads:    at("thread", "id"),
		activities: at("activity", "id"),
		replies:    at("saved_reply", "id"),
		views:      at("view", "id"),
		teams:      slices.Concat(at("saved_reply", "team_id"), at("view", "team_id")),
	}
}
