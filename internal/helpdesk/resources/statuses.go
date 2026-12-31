package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/deps"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/events"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/ids"
)

const statusNameTaken = "A status with this name already exists."

// stateColors are the colours a new status gets when none is chosen: its state's.
var stateColors = map[string]string{
	domain.ProgressNew: "blue", domain.ProgressInProgress: "teal", domain.StatusPending: "amber",
	domain.StatusOnHold: "violet", domain.StatusSolved: "green", domain.StatusClosed: "gray",
}

type statusOut struct{ Body domain.TicketStatus }

// statusName checks a status's name: 1 to 40 characters, like a renamed built-in one, and
// not another status's in the workspace.
func statusName(ctx context.Context, q db.Querier, wid uuid.UUID, raw string, exclude *uuid.UUID) (string, error) {
	name, err := cleanName("name", raw, 40)
	if err != nil {
		return "", err
	}
	var taken bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ticket_statuses WHERE workspace_id = $1 AND lower(name) = lower($2)
		AND ($3::uuid IS NULL OR id <> $3))`, wid, name, exclude).Scan(&taken); err != nil {
		return "", err
	}
	if taken {
		return "", httpx.Conflict(statusNameTaken)
	}
	return name, nil
}

func registerTicketStatuses(d *deps.Deps, api huma.API) {
	const tag = "Ticket statuses"
	huma.Register(api, op("list-ticket-statuses", http.MethodGet, "/v1/ticket-statuses", "List your own ticket statuses", tag, 0),
		func(ctx context.Context, _ *struct{}) (*struct {
			Body httpx.Page[domain.TicketStatus]
		}, error) {
			p, err := requireDefRead(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			rows, err := domain.ListTicketStatuses(ctx, d.DB.Pool, p.WorkspaceID)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct {
				Body httpx.Page[domain.TicketStatus]
			}{list(rows)}, nil
		})

	huma.Register(api, op("create-ticket-status", http.MethodPost, "/v1/ticket-statuses", "Create a ticket status", tag, http.StatusCreated),
		func(ctx context.Context, in *struct {
			Body struct {
				Name  string `json:"name" minLength:"1" maxLength:"100"`
				State string `json:"state" enum:"new,in_progress,pending,on_hold,solved,closed" doc:"What a ticket in it counts as; it cannot be changed later"`
				Color string `json:"color,omitempty" enum:"gray,red,orange,amber,yellow,lime,green,teal,cyan,blue,indigo,violet,purple,pink,rose" doc:"Default: its state's"`
			}
		}) (*statusOut, error) {
			p, err := requireDefWrite(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			if !slices.Contains(domain.States, in.Body.State) {
				return nil, httpx.Validation("state must be one of " + strings.Join(domain.States, ", "))
			}
			s := domain.TicketStatus{State: in.Body.State}
			s.ID, s.Color = ids.New(), stateColors[in.Body.State]
			if in.Body.Color != "" {
				if s.Color, err = checkColor("color", in.Body.Color); err != nil {
					return nil, err
				}
			}
			err = d.DB.Tx(ctx, func(tx pgx.Tx) error {
				if err := lockKind(ctx, tx, p.WorkspaceID, "ticket_status"); err != nil {
					return err
				}
				var err error
				if s.Name, err = statusName(ctx, tx, p.WorkspaceID, in.Body.Name, nil); err != nil {
					return err
				}
				var n int
				if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(max(position) FILTER (WHERE state = $2) + 1, 0) FROM ticket_statuses
					WHERE workspace_id = $1`, p.WorkspaceID, s.State).Scan(&n, &s.Position); err != nil {
					return err
				}
				if n >= domain.MaxTicketStatuses {
					return httpx.Validation(fmt.Sprintf("a workspace can have at most %d statuses of its own", domain.MaxTicketStatuses))
				}
				if _, err := tx.Exec(ctx, `INSERT INTO ticket_statuses (id, workspace_id, state, name, color, position) VALUES ($1,$2,$3,$4,$5,$6)`,
					s.ID, p.WorkspaceID, s.State, s.Name, s.Color, s.Position); err != nil {
					return err
				}
				return settingsChanged(ctx, tx, p, "ticket_status", "created", s.ID, map[string]any{"ticket_status": s},
					map[string]any{"name": s.Name, "state": s.State, "color": s.Color})
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &statusOut{s}, nil
		})

	huma.Register(api, op("update-ticket-status", http.MethodPatch, "/v1/ticket-statuses/{id}", "Rename or recolour a ticket status", tag, 0),
		func(ctx context.Context, in *struct {
			ID   string `path:"id"`
			Body struct {
				Name  *string `json:"name,omitempty" maxLength:"100"`
				Color *string `json:"color,omitempty" enum:"gray,red,orange,amber,yellow,lime,green,teal,cyan,blue,indigo,violet,purple,pink,rose"`
			}
		}) (*statusOut, error) {
			p, err := requireDefWrite(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			id, err := hd.ParseID(in.ID, "Status")
			if err != nil {
				return nil, err
			}
			var s domain.TicketStatus
			err = d.DB.Tx(ctx, func(tx pgx.Tx) error {
				if err := lockKind(ctx, tx, p.WorkspaceID, "ticket_status"); err != nil {
					return err
				}
				var err error
				if s, err = domain.LoadTicketStatus(ctx, tx, p.WorkspaceID, id); db.IsNotFound(err) {
					return httpx.NotFound("Status")
				} else if err != nil {
					return err
				}
				if in.Body.Name != nil {
					if s.Name, err = statusName(ctx, tx, p.WorkspaceID, *in.Body.Name, &id); err != nil {
						return err
					}
				}
				if in.Body.Color != nil {
					if s.Color, err = checkColor("color", *in.Body.Color); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `UPDATE ticket_statuses SET name = $3, color = $4, updated_at = now() WHERE workspace_id = $1 AND id = $2`,
					p.WorkspaceID, id, s.Name, s.Color); err != nil {
					return err
				}
				return settingsChanged(ctx, tx, p, "ticket_status", "updated", id, map[string]any{"ticket_status": s},
					map[string]any{"name": s.Name, "color": s.Color})
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &statusOut{s}, nil
		})

	huma.Register(api, op("delete-ticket-status", http.MethodDelete, "/v1/ticket-statuses/{id}",
		"Delete a ticket status; its tickets, views and automations keep its state's built-in one", tag, http.StatusNoContent),
		func(ctx context.Context, in *idPath) (*struct{}, error) {
			p, err := requireDefWrite(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			id, err := hd.ParseID(in.ID, "Status")
			if err != nil {
				return nil, err
			}
			err = d.DB.Tx(ctx, func(tx pgx.Tx) error {
				if err := lockKind(ctx, tx, p.WorkspaceID, "ticket_status"); err != nil {
					return err
				}
				s, err := domain.LoadTicketStatus(ctx, tx, p.WorkspaceID, id)
				if db.IsNotFound(err) {
					return httpx.NotFound("Status")
				}
				if err != nil {
					return err
				}
				if err := replaceStatusRefs(ctx, tx, p, id.String(), s.State); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM ticket_statuses WHERE workspace_id = $1 AND id = $2`, p.WorkspaceID, id); err != nil {
					return err
				}
				return settingsChanged(ctx, tx, p, "ticket_status", "deleted", id, map[string]any{"ticket_status_id": id}, map[string]any{"name": s.Name, "state": s.State})
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return nil, nil
		})

	huma.Register(api, op("reorder-ticket-statuses", http.MethodPost, "/v1/ticket-statuses/reorder", "Reorder your own statuses of one state", tag, 0),
		func(ctx context.Context, in *struct {
			Body struct {
				State string   `json:"state" enum:"new,in_progress,pending,on_hold,solved,closed"`
				IDs   []string `json:"ids" minItems:"1" maxItems:"100"`
			}
		}) (*struct {
			Body httpx.Page[domain.TicketStatus]
		}, error) {
			p, err := requireDefWrite(ctx)
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			var out []domain.TicketStatus
			err = d.DB.Tx(ctx, func(tx pgx.Tx) error {
				moved, err := reorder(ctx, tx, p.WorkspaceID, "ticket_statuses", "state", in.Body.State, in.Body.IDs, "statuses of this state")
				if err != nil {
					return err
				}
				for _, id := range moved {
					s, err := domain.LoadTicketStatus(ctx, tx, p.WorkspaceID, id)
					if err != nil {
						return err
					}
					if _, err := events.Publish(ctx, tx, events.Event{WorkspaceID: p.WorkspaceID, Type: "ticket_status.updated", Data: map[string]any{"ticket_status": s}}); err != nil {
						return err
					}
				}
				if len(moved) > 0 {
					if err := auditReorder(ctx, tx, p, "ticket_status", len(moved)); err != nil {
						return err
					}
				}
				out, err = domain.ListTicketStatuses(ctx, tx, p.WorkspaceID)
				return err
			})
			if err != nil {
				return nil, httpx.Wrap(err)
			}
			return &struct {
				Body httpx.Page[domain.TicketStatus]
			}{list(out)}, nil
		})
}

// replaceStatusRefs names a state where automations (status conditions, set_status) and views
// (filters.state) name one of its statuses, before that status is deleted.
func replaceStatusRefs(ctx context.Context, tx pgx.Tx, p *auth.Principal, id, state string) error {
	wid := p.WorkspaceID
	rows, err := tx.Query(ctx, `SELECT id, conditions, actions FROM automations WHERE workspace_id = $1
		AND (conditions::text LIKE '%' || $2 || '%' OR actions::text LIKE '%' || $2 || '%') FOR UPDATE`, wid, id)
	if err != nil {
		return err
	}
	type auto struct {
		id         uuid.UUID
		rawC, rawA []byte
	}
	autos, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (auto, error) {
		var a auto
		return a, r.Scan(&a.id, &a.rawC, &a.rawA)
	})
	if err != nil {
		return err
	}
	for _, a := range autos {
		var conds []hd.Condition
		var acts []hd.Action
		_ = json.Unmarshal(a.rawC, &conds)
		_ = json.Unmarshal(a.rawA, &acts)
		for i, c := range conds {
			if c.Field == "status" && c.Value == id {
				conds[i].Value = state
			}
		}
		for i, ac := range acts {
			if ac.Type == "set_status" && ac.Value == id {
				acts[i].Value = state
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE automations SET conditions = $3, actions = $4, updated_at = now() WHERE workspace_id = $1 AND id = $2`,
			wid, a.id, conds, acts); err != nil {
			return err
		}
		au, err := scanAutomation(tx.QueryRow(ctx, automationSelect+` WHERE workspace_id = $1 AND id = $2`, wid, a.id))
		if err != nil {
			return err
		}
		if _, err := events.Publish(ctx, tx, events.Event{WorkspaceID: wid, Type: "automation.updated", Data: map[string]any{"automation": au}}); err != nil {
			return err
		}
	}
	vrows, err := tx.Query(ctx, `SELECT id, filters->'state' FROM views WHERE workspace_id = $1 AND filters->'state' ? $2 FOR UPDATE`, wid, id)
	if err != nil {
		return err
	}
	type view struct {
		id  uuid.UUID
		raw []byte
	}
	views, err := pgx.CollectRows(vrows, func(r pgx.CollectableRow) (view, error) {
		var v view
		return v, r.Scan(&v.id, &v.raw)
	})
	if err != nil {
		return err
	}
	for _, v := range views {
		var was, next []string
		if err := json.Unmarshal(v.raw, &was); err != nil {
			return err
		}
		for _, s := range was {
			if s == id {
				s = state
			}
			if !slices.Contains(next, s) {
				next = append(next, s)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE views SET filters = jsonb_set(filters, '{state}', to_jsonb($3::text[])), updated_at = now()
			WHERE workspace_id = $1 AND id = $2`, wid, v.id, next); err != nil {
			return err
		}
		out, err := scanView(tx.QueryRow(ctx, viewSelect+` WHERE workspace_id = $1 AND id = $2`, wid, v.id))
		if err != nil {
			return err
		}
		if _, err := events.Publish(ctx, tx, events.Event{WorkspaceID: wid, Type: "view.updated", Data: map[string]any{"view": out}}); err != nil {
			return err
		}
	}
	return nil
}
