package domain

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/httpx"
)

// A company has one primary domain (companies.domain, '' when it has none) and any number of
// extra ones (company_domains). A domain belongs to one company in a workspace, primary or
// extra: the triggers of migration 000827 hold that for every writer. Lookups by domain read the
// whole list; the logo and the company.domain template variable come from the primary alone.

// MaxCompanyDomains bounds the extra domains of one company.
const MaxCompanyDomains = 20

// CompanyDomainsSQL is a JSON array of a company's extra domains (alias co), in their order.
const CompanyDomainsSQL = `COALESCE((SELECT json_agg(x.domain ORDER BY x.position, x.domain) FROM company_domains x
	WHERE x.workspace_id = co.workspace_id AND x.company_id = co.id), '[]')`

// CompanyDomainLikeSQL is a condition for a company search (alias co): one of the company's
// domains matches the LIKE pattern in the placeholder arg, such as "$3".
func CompanyDomainLikeSQL(arg string) string {
	return `(co.domain::text ILIKE ` + arg + ` OR EXISTS (SELECT 1 FROM company_domains x
		WHERE x.workspace_id = co.workspace_id AND x.company_id = co.id AND x.domain::text ILIKE ` + arg + `))`
}

// CompanyByDomain finds the company a domain belongs to, primary or extra. It keeps the company
// from being deleted until the transaction ends, so a contact can be linked to it.
func CompanyByDomain(ctx context.Context, tx pgx.Tx, wid uuid.UUID, d string) (*uuid.UUID, error) {
	if d == "" {
		return nil, nil
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT co.id FROM companies co WHERE co.workspace_id = $1 AND co.id IN (
			SELECT id FROM companies WHERE workspace_id = $1 AND domain <> '' AND domain = $2
			UNION ALL SELECT company_id FROM company_domains WHERE workspace_id = $1 AND domain = $2)
		FOR KEY SHARE OF co`, wid, d).Scan(&id)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// CompanyForEmail is the company a new contact with this address joins when nobody said which:
// the one that has exactly the address's domain, or nil. Never for a public email provider.
//
// Every path that creates a contact by email calls it, but the chat widget: a visitor types any
// address they like there, and an automation or a bot answering them may fill in the company's
// name, labels and fields ({{ company.* }}). Mail and the portal reach the address itself.
func CompanyForEmail(ctx context.Context, tx pgx.Tx, wid uuid.UUID, email string) (*uuid.UUID, error) {
	d := strings.ToLower(strings.TrimSpace(email[strings.LastIndexByte(email, '@')+1:]))
	if PublicMailDomain(d) {
		return nil, nil
	}
	return CompanyByDomain(ctx, tx, wid, d)
}

// SetCompanyDomains makes domains (clean, distinct, the primary first) the company's whole list.
// A domain another company has is a 409 that names it.
func SetCompanyDomains(ctx context.Context, tx pgx.Tx, wid, companyID uuid.UUID, domains []string) error {
	if len(domains) > MaxCompanyDomains+1 {
		return httpx.Validation("a company can have at most 20 domains beside its primary one")
	}
	if _, err := tx.Exec(ctx, `SELECT company_domain_lock($1, d) FROM unnest($2::text[]) AS d`, wid, slices.Sorted(slices.Values(domains))); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT lower(domain::text) FROM companies WHERE workspace_id = $1 AND id <> $2 AND domain <> '' AND domain = ANY($3::text[]::citext[])
		UNION ALL SELECT lower(domain::text) FROM company_domains WHERE workspace_id = $1 AND company_id <> $2 AND domain = ANY($3::text[]::citext[])`, wid, companyID, domains)
	if err != nil {
		return err
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, d := range domains {
		if slices.Contains(taken, d) {
			return httpx.Conflict("A company with the domain " + d + " already exists.")
		}
	}
	primary, extras := "", []string{}
	if len(domains) > 0 {
		primary, extras = domains[0], domains[1:]
	}
	// The extras are given up first, so the one-owner triggers see them free.
	if _, err := tx.Exec(ctx, `DELETE FROM company_domains WHERE workspace_id = $1 AND company_id = $2`, wid, companyID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE companies SET domain = $3, updated_at = now() WHERE workspace_id = $1 AND id = $2`, wid, companyID, primary); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO company_domains (workspace_id, company_id, domain, position)
		SELECT $1, $2, u.d, u.n FROM unnest($3::text[]) WITH ORDINALITY AS u(d, n)`, wid, companyID, extras)
	return err
}
