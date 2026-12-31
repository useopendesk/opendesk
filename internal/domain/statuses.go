package domain

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/db"
)

// MaxTicketStatuses bounds a workspace's own statuses.
const MaxTicketStatuses = 60

// An open ticket's Progress.
const (
	ProgressNew        = "new"
	ProgressInProgress = "in_progress"
)

var (
	// Progresses split open tickets (Ticket.Progress).
	Progresses = []string{ProgressNew, ProgressInProgress}
	// States are where a ticket can be: its status, with open split by progress. Every
	// status a workspace makes itself belongs to one (contracts/api.md "Ticket statuses").
	States = []string{ProgressNew, ProgressInProgress, StatusPending, StatusOnHold, StatusSolved, StatusClosed}
)

// TicketStatusRef is a workspace's own status as a ticket carries it.
type TicketStatusRef struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Color string    `json:"color"`
}

// TicketStatus is a status a workspace made itself. Its State never changes, so a ticket in it
// always has that status and progress.
type TicketStatus struct {
	TicketStatusRef
	State    string `json:"state" enum:"new,in_progress,pending,on_hold,solved,closed"`
	Position int    `json:"position" doc:"Order within its state, after the built-in status"`
}

// TicketStatusSelect is the column list ScanTicketStatus reads, over the alias s.
const TicketStatusSelect = `SELECT s.id, s.name, s.color, s.state, s.position FROM ticket_statuses s`

// ScanTicketStatus scans one row of TicketStatusSelect.
func ScanTicketStatus(row pgx.Row) (TicketStatus, error) {
	var s TicketStatus
	return s, row.Scan(&s.ID, &s.Name, &s.Color, &s.State, &s.Position)
}

// LoadTicketStatus loads one of the workspace's own statuses.
func LoadTicketStatus(ctx context.Context, q db.Querier, wid, id uuid.UUID) (TicketStatus, error) {
	return ScanTicketStatus(q.QueryRow(ctx, TicketStatusSelect+` WHERE s.workspace_id = $1 AND s.id = $2`, wid, id))
}

// ListTicketStatuses lists the workspace's own statuses, by state and then in their order.
func ListTicketStatuses(ctx context.Context, q db.Querier, wid uuid.UUID) ([]TicketStatus, error) {
	rows, err := q.Query(ctx, TicketStatusSelect+` WHERE s.workspace_id = $1 ORDER BY s.position, lower(s.name)`, wid)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (TicketStatus, error) { return ScanTicketStatus(r) })
	slices.SortStableFunc(out, func(a, b TicketStatus) int { return slices.Index(States, a.State) - slices.Index(States, b.State) })
	return out, err
}

// ProgressOf is Ticket.Progress for a status and when a person started on the ticket
// (tickets.started_at): nil unless open.
func ProgressOf(status string, started *time.Time) *string {
	if status != StatusOpen {
		return nil
	}
	p := ProgressInProgress
	if started == nil {
		p = ProgressNew
	}
	return &p
}

// StateOf is the state of a ticket with this status, started then.
func StateOf(status string, started *time.Time) string {
	if p := ProgressOf(status, started); p != nil {
		return *p
	}
	return status
}

// StateStatus is the status of tickets in a state.
func StateStatus(state string) string {
	if slices.Contains(Progresses, state) {
		return StatusOpen
	}
	return state
}

// OnlyState before a state in a filter names the tickets in the built-in status alone, without
// the workspace's own statuses that belong to it: a list's statuses then add up to the list.
const OnlyState = "only:"

// StateKeySQL is what the ticket aliased alias counts as when a list is broken down by status:
// the id of the workspace's own status it is in, else its state.
func StateKeySQL(alias string) string {
	return "COALESCE(" + alias + ".custom_status_id::text, CASE WHEN " + alias + ".status <> 'open' THEN " + alias + ".status WHEN " +
		alias + ".started_at IS NULL THEN '" + ProgressNew + "' ELSE '" + ProgressInProgress + "' END)"
}

// StateSQL is the predicate for the tickets aliased alias that are in a state, a constant of States.
func StateSQL(alias, state string) string {
	switch state {
	case ProgressNew:
		return "(" + alias + ".status = 'open' AND " + alias + ".started_at IS NULL)"
	case ProgressInProgress:
		return "(" + alias + ".status = 'open' AND " + alias + ".started_at IS NOT NULL)"
	}
	return alias + ".status = '" + strings.ReplaceAll(state, "'", "") + "'"
}
