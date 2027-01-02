package domain

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/httpx"
)

// A contact has one primary company (contacts.company_id, NULL when it has none) and any number of
// others (contact_companies). The primary is the one a ticket is about: replies, reports and the AI
// read it alone. Lists and filters by company find a contact by any of them.
//
// The primary is never one of the others, and an other one that becomes the primary swaps places
// with it: the trigger of migration 000831 holds that for every writer. Unlike a phone number, an
// other company never becomes the primary on its own when the primary is cleared or deleted:
// which company a person's tickets are about is for the team to say.

// MaxContactCompanies bounds the companies of one contact beside its primary one.
const MaxContactCompanies = 20

var errTooManyCompanies = httpx.Validation("a contact can have at most 20 companies beside its primary one")

// ContactCompaniesSQL is a JSON array of the CompanyRefs beside a contact's primary one (alias ct),
// in their order.
const ContactCompaniesSQL = `COALESCE((SELECT json_agg(json_build_object('id', xo.id, 'name', xo.name, 'domain', xo.domain, 'avatar_url', xo.avatar_url)
		ORDER BY x.created_at, x.company_id) FROM contact_companies x JOIN companies xo ON xo.id = x.company_id
	WHERE x.workspace_id = ct.workspace_id AND x.contact_id = ct.id), '[]')`

// CompanyPeopleSQL is how many contacts a company (alias co) has, as their primary company or another.
const CompanyPeopleSQL = `((SELECT count(*) FROM contacts c WHERE c.workspace_id = co.workspace_id AND c.company_id = co.id)
	+ (SELECT count(*) FROM contact_companies x WHERE x.workspace_id = co.workspace_id AND x.company_id = co.id))`

// ContactInCompanySQL is a condition on a contact (by its alias): cond, a condition on company_id
// such as "= $4", holds for its primary company or another.
func ContactInCompanySQL(alias, cond string) string {
	return `(` + alias + `.company_id ` + cond + ` OR EXISTS (SELECT 1 FROM contact_companies x
		WHERE x.workspace_id = ` + alias + `.workspace_id AND x.contact_id = ` + alias + `.id AND x.company_id ` + cond + `))`
}

// AddContactCompany links a contact to a company of the same workspace, which the caller checked,
// and reports whether it was new to it. The first company of a contact becomes its primary.
func AddContactCompany(ctx context.Context, tx pgx.Tx, wid, contactID, companyID uuid.UUID) (bool, error) {
	var primary *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT company_id FROM contacts WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, wid, contactID).Scan(&primary); err != nil {
		return false, err
	}
	if primary != nil && *primary == companyID {
		return false, nil
	}
	// Read under the lock, so two writers never pass the limit together.
	var known bool
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(company_id = $3), false) FROM contact_companies
		WHERE workspace_id = $1 AND contact_id = $2`, wid, contactID, companyID).Scan(&n, &known); err != nil {
		return false, err
	}
	switch {
	case known:
		return false, nil
	case primary == nil && n == 0:
		_, err := tx.Exec(ctx, `UPDATE contacts SET company_id = $3 WHERE workspace_id = $1 AND id = $2`, wid, contactID, companyID)
		return err == nil, err
	case n >= MaxContactCompanies:
		return false, errTooManyCompanies
	}
	_, err := tx.Exec(ctx, `INSERT INTO contact_companies (workspace_id, contact_id, company_id) VALUES ($1, $2, $3)`, wid, contactID, companyID)
	return err == nil, err
}

// ImportContactCompany links a contact to a company another helpdesk has it in. One that does not
// fit is left out.
func ImportContactCompany(ctx context.Context, tx pgx.Tx, wid, contactID, companyID uuid.UUID) error {
	_, err := AddContactCompany(ctx, tx, wid, contactID, companyID)
	if errors.Is(err, errTooManyCompanies) {
		return nil
	}
	return err
}

// ContactCompanies is a change to the companies of a contact whose primary one is written already.
type ContactCompanies struct {
	// Others, when set, replaces every company beside the primary.
	Others *[]uuid.UUID
	// Remove takes companies off, the primary too, and Add then adds those the contact lacks.
	Add, Remove []uuid.UUID
	// KeepNone leaves a contact without a primary that way: the caller said it has none.
	KeepNone bool
}

// ChangeContactCompanies applies ch. The companies are the workspace's own, which the caller checked.
func ChangeContactCompanies(ctx context.Context, tx pgx.Tx, wid, contactID uuid.UUID, ch ContactCompanies) error {
	if ch.Others != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM contact_companies WHERE workspace_id = $1 AND contact_id = $2`, wid, contactID); err != nil {
			return err
		}
		if err := putContactCompanies(ctx, tx, wid, contactID, *ch.Others); err != nil {
			return err
		}
	}
	if len(ch.Remove) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM contact_companies WHERE workspace_id = $1 AND contact_id = $2 AND company_id = ANY($3)`, wid, contactID, ch.Remove); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE contacts SET company_id = NULL WHERE workspace_id = $1 AND id = $2 AND company_id = ANY($3)`, wid, contactID, ch.Remove); err != nil {
			return err
		}
	}
	if ch.KeepNone {
		return putContactCompanies(ctx, tx, wid, contactID, ch.Add)
	}
	for _, id := range ch.Add {
		if _, err := AddContactCompany(ctx, tx, wid, contactID, id); err != nil {
			return err
		}
	}
	return nil
}

// putContactCompanies puts companies beside a contact's primary, which it may lack.
func putContactCompanies(ctx context.Context, tx pgx.Tx, wid, contactID uuid.UUID, companies []uuid.UUID) error {
	for _, id := range companies {
		if _, err := tx.Exec(ctx, `INSERT INTO contact_companies (workspace_id, contact_id, company_id)
			SELECT workspace_id, id, $3 FROM contacts WHERE workspace_id = $1 AND id = $2 AND company_id IS DISTINCT FROM $3
			ON CONFLICT DO NOTHING`, wid, contactID, id); err != nil {
			return err
		}
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM contact_companies WHERE workspace_id = $1 AND contact_id = $2`, wid, contactID).Scan(&n); err != nil {
		return err
	}
	if n > MaxContactCompanies {
		return errTooManyCompanies
	}
	return nil
}
