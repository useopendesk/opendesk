package tickets

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/jobs"
)

// How a person came to have a ticket nobody had (via on its assigned activity).
const (
	claimedByReply  = "reply"
	claimedByStatus = "status"
)

// claimVia reports whether the person making change p takes the ticket by it, and how:
// answering the customer or changing the status of a ticket nobody has assigns it to them
// (settings.assign_on_action, contracts/api.md "Assignment"). "" leaves the assignee alone: a
// ticket someone has is never taken from them, and a change that names an assignee or a team
// has said who should have it, as has an automation that assigns such tickets (ruleAssigns). cur is the ticket before p, next with p's status applied, and
// own the workspace's own status p puts it in.
func claimVia(ctx context.Context, tx pgx.Tx, wid, tid uuid.UUID, actor Actor, cur, next ticketState, own *domain.TicketStatusRef, p Patch, o applyOpts) (string, error) {
	if !o.Claim || actor.UserID == nil || cur.Assignee != nil || p.Assignee.Set || p.Team.Set || cur.Spam || (p.Spam != nil && *p.Spam) {
		return "", nil
	}
	via := claimedByReply
	if !o.Replied {
		if !worksOn(cur, next, own, p) {
			return "", nil
		}
		via = claimedByStatus
	}
	st, err := hd.LoadSettings(ctx, tx, wid)
	if err != nil || !st.AssignOnAction() {
		return "", err
	}
	// Each person may keep tickets from coming to them this way (User.assign_on_action).
	var wants bool
	if err := tx.QueryRow(ctx, `SELECT assign_on_action FROM users WHERE id = $1`, *actor.UserID).Scan(&wants); err != nil || !wants {
		return "", err
	}
	if cur.Team != nil {
		// Observers are never assigned on their own, and a private team's ticket stays on it.
		role, err := hd.TeamRole(ctx, tx, wid, *cur.Team, *actor.UserID)
		if err != nil || role == "observer" {
			return "", err
		}
		if role == "" {
			private, err := hd.TeamPrivate(ctx, tx, wid, cur.Team)
			if err != nil || private {
				return "", err
			}
		}
	}
	if via == claimedByStatus && closing(next.Status) && cur.Custom["ai_handoff"] != true {
		// Filing away what the bot settled alone is not taking it over: an assignee would keep
		// the bot from answering when the customer writes again.
		var botOnly bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(bool_or(ai), false) AND NOT COALESCE(bool_or(author_type = 'user'), false)
			FROM messages WHERE workspace_id = $1 AND ticket_id = $2 AND kind = 'reply' AND direction = 'outbound' AND deleted_at IS NULL`,
			wid, tid).Scan(&botOnly); err != nil || botOnly {
			return "", err
		}
	}
	trigger := jobs.TriggerAgentReplied
	if via == claimedByStatus {
		trigger = jobs.TriggerTicketUpdated
	}
	if ruled, err := ruleAssigns(ctx, tx, wid, trigger, *actor.UserID); err != nil || ruled {
		return "", err
	}
	return via, nil
}

// ruleAssigns reports whether the workspace has its own rule for who gets a ticket nobody has:
// an enabled automation on trigger that assigns a person or a team, with a condition that holds
// while the ticket is unassigned and no longer once uid has it.
func ruleAssigns(ctx context.Context, tx pgx.Tx, wid uuid.UUID, trigger string, uid uuid.UUID) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT id, name, match, conditions, actions FROM automations
		WHERE workspace_id = $1 AND trigger = $2 AND enabled`, wid, trigger)
	if err != nil {
		return false, err
	}
	list, err := pgx.CollectRows(rows, scanAutomation)
	if err != nil {
		return false, err
	}
	nobody, taken := facts{assigneeID: "none"}, facts{assigneeID: uid.String()}
	return slices.ContainsFunc(list, func(a automation) bool {
		return slices.ContainsFunc(a.Actions, func(x hd.Action) bool {
			return x.Type == "assign_user" || x.Type == "assign_replier" || x.Type == "assign_team"
		}) && slices.ContainsFunc(a.Conditions, func(c hd.Condition) bool {
			return c.Field == "assignee_id" && match(c, nobody) && !match(c, taken)
		})
	}), nil
}

// worksOn reports whether p moves the ticket to another status. Marking it new hands it back
// rather than starting on it.
func worksOn(cur, next ticketState, own *domain.TicketStatusRef, p Patch) bool {
	if p.Progress != nil {
		if *p.Progress == domain.ProgressNew {
			return false
		}
		if was := domain.ProgressOf(cur.Status, cur.Started); was == nil || *was != *p.Progress {
			return true
		}
	}
	return next.Status != cur.Status || (p.CustomStatus.Set && !sameOwn(cur.Own, own))
}
