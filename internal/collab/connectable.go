package collab

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/deps"
	"github.com/useopendesk/opendesk/internal/httpx"
	"github.com/useopendesk/opendesk/internal/products"
)

// ConnectableAccount is a mail account a person can let an AI client work in while they
// connect it (contracts/agent.md "Mail while connecting").
type ConnectableAccount struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
	Shared bool      `json:"shared" doc:"A shared account, which teammates see too"`
}

const connectableColumns = `a.id, a.name, a.email::text, a.visibility = 'shared'`

// ConnectableAccounts lists the accounts the user sees in a workspace, their own first. It is
// empty where the workspace does not use Mail.
func ConnectableAccounts(ctx context.Context, d *deps.Deps, wid, uid uuid.UUID) ([]ConnectableAccount, error) {
	if err := products.RequireMail(ctx, d.DB.Pool, d.Plan, d.Cfg.Collab, wid); err != nil {
		var disabled *products.DisabledError
		if errors.As(err, &disabled) {
			return []ConnectableAccount{}, nil
		}
		return nil, err
	}
	rows, err := d.DB.Pool.Query(ctx, `SELECT `+connectableColumns+` FROM collab_accounts a WHERE a.workspace_id = $1 AND `+AccountVisibleSQL("a", "$2")+`
		ORDER BY (a.owner_id IS NOT DISTINCT FROM $2) DESC, lower(a.email::text), a.id LIMIT 100`, wid, uid)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ConnectableAccount])
	if list == nil {
		list = []ConnectableAccount{}
	}
	return list, err
}

// PickAccounts checks the accounts a person picked for an AI client that asks for scopes over
// mail: each is one they see now. It returns them without repeats, never nil.
func PickAccounts(ctx context.Context, q db.Querier, d *deps.Deps, wid, uid uuid.UUID, scopes []string, picked []uuid.UUID) ([]uuid.UUID, error) {
	accounts := appendNew([]uuid.UUID{}, picked...)
	if len(accounts) == 0 {
		return accounts, nil
	}
	if len(scopes) == 0 {
		return nil, httpx.Validation("This app did not ask to work in your mail.")
	}
	if err := products.RequireMail(ctx, q, d.Plan, d.Cfg.Collab, wid); err != nil {
		return nil, err
	}
	var visible int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM collab_accounts a WHERE a.workspace_id = $1 AND a.id = ANY($2) AND `+AccountVisibleSQL("a", "$3"),
		wid, accounts, uid).Scan(&visible); err != nil {
		return nil, err
	}
	if visible != len(accounts) {
		return nil, httpx.NotFound("Mail account")
	}
	return accounts, nil
}

// GrantAccounts are the mail accounts of the AI clients the user connected with OAuth, by
// grant: those they picked and still see.
func GrantAccounts(ctx context.Context, q db.Querier, wid, uid uuid.UUID) (map[uuid.UUID][]ConnectableAccount, error) {
	rows, err := q.Query(ctx, `SELECT k.oauth_grant_id, `+connectableColumns+` FROM api_keys k JOIN collab_accounts a
			ON a.workspace_id = k.workspace_id AND a.id = ANY(k.mail_account_ids)
		WHERE k.workspace_id = $1 AND k.created_by = $2 AND k.oauth_grant_id IS NOT NULL AND k.revoked_at IS NULL AND `+AccountVisibleSQL("a", "$2")+`
		ORDER BY lower(a.email::text), a.id`, wid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]ConnectableAccount{}
	for rows.Next() {
		var gid uuid.UUID
		var a ConnectableAccount
		if err := rows.Scan(&gid, &a.ID, &a.Name, &a.Email, &a.Shared); err != nil {
			return nil, err
		}
		out[gid] = append(out[gid], a)
	}
	return out, rows.Err()
}
