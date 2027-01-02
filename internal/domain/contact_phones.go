package domain

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/httpx"
)

// A contact has one primary phone number (contacts.phone, '' when it has none) and any number of
// extra ones (contact_phones). Calls and WhatsApp messages from any of them land on the contact
// (ContactByPhone). Two contacts may share a number, such as an office line; within one contact
// numbers are told apart by phone_key (migration 000829), however they are written.
//
// Extras sit beside a primary: a contact that has any has a primary, and it is none of them. The
// writers that change or clear a primary call ChangeContactPhones to hold that.

// MaxContactPhones bounds the extra numbers of one contact.
const MaxContactPhones = 20

// maxPhoneLength is the longest number a contact takes, as people write them.
const maxPhoneLength = 50

var errTooManyPhones = httpx.Validation("a contact can have at most 20 extra phone numbers")

// CleanContactPhone checks a number a person typed. It is kept as they wrote it.
func CleanContactPhone(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	digits := 0
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", httpx.Validation("phone contains characters that are not allowed")
		}
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	if len([]rune(s)) > maxPhoneLength {
		return "", httpx.Validation("phone is too long")
	}
	if digits < 3 {
		return "", httpx.Validation("phone is not a phone number")
	}
	return s, nil
}

// AddContactPhone gives the contact another number, and reports whether it was new to it. The
// first number of a contact becomes its primary.
func AddContactPhone(ctx context.Context, tx pgx.Tx, wid, contactID uuid.UUID, phone string) (bool, error) {
	var primary string
	var known bool
	var n int
	if err := tx.QueryRow(ctx, `SELECT c.phone,
			(c.phone <> '' AND phone_key(c.phone) = phone_key($3)) OR EXISTS (SELECT 1 FROM contact_phones x WHERE x.contact_id = c.id AND x.number_key = phone_key($3)),
			(SELECT count(*) FROM contact_phones x WHERE x.contact_id = c.id)
		FROM contacts c WHERE c.workspace_id = $1 AND c.id = $2 FOR UPDATE OF c`, wid, contactID, phone).Scan(&primary, &known, &n); err != nil {
		return false, err
	}
	if known {
		return false, nil
	}
	if primary == "" {
		_, err := tx.Exec(ctx, `UPDATE contacts SET phone = $3 WHERE workspace_id = $1 AND id = $2`, wid, contactID, phone)
		return err == nil, err
	}
	if n >= MaxContactPhones {
		return false, errTooManyPhones
	}
	_, err := tx.Exec(ctx, `INSERT INTO contact_phones (workspace_id, contact_id, phone) VALUES ($1, $2, $3)`, wid, contactID, phone)
	return err == nil, err
}

// ImportContactPhones gives a contact the numbers another helpdesk has for it, those it lacks.
// The first one a contact without a number gets is taken as it is written; text that is not a
// number is otherwise left out, and so is what does not fit.
func ImportContactPhones(ctx context.Context, tx pgx.Tx, wid, contactID uuid.UUID, phones ...string) error {
	for _, raw := range phones {
		phone := truncateRunes(strings.TrimSpace(raw), maxPhoneLength)
		if phone == "" {
			continue
		}
		if _, err := CleanContactPhone(phone); err != nil {
			if _, err := tx.Exec(ctx, `UPDATE contacts SET phone = $3 WHERE workspace_id = $1 AND id = $2 AND phone = ''`, wid, contactID, phone); err != nil {
				return err
			}
			continue
		}
		if _, err := AddContactPhone(ctx, tx, wid, contactID, phone); errors.Is(err, errTooManyPhones) {
			return nil
		} else if err != nil {
			return err
		}
	}
	return nil
}

// ContactPhones is a change to a contact's numbers.
type ContactPhones struct {
	// Was is the primary before the change, whose row has the new one already.
	Was string
	// Others, when set, replaces every number beside the primary.
	Others *[]string
	// Remove takes numbers off, the primary too, and Add then adds those the contact lacks.
	Add, Remove []string
}

// ChangeContactPhones brings a contact's numbers in line with a written contacts row and ch. A
// primary that was one of the extras swaps places with the one before it, so no number is lost; a
// contact left without a primary takes its first extra.
func ChangeContactPhones(ctx context.Context, tx pgx.Tx, wid, contactID uuid.UUID, ch ContactPhones) error {
	add := ch.Add
	if ch.Others != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM contact_phones WHERE workspace_id = $1 AND contact_id = $2`, wid, contactID); err != nil {
			return err
		}
		add = append(append([]string{}, *ch.Others...), add...)
	} else if ch.Was != "" {
		// Not when the primary was only written another way.
		if _, err := tx.Exec(ctx, `UPDATE contact_phones x SET phone = $3 FROM contacts c WHERE c.workspace_id = $1 AND c.id = $2
			AND x.contact_id = c.id AND x.number_key = phone_key(c.phone) AND phone_key(c.phone) <> phone_key($3)`, wid, contactID, ch.Was); err != nil {
			return err
		}
	}
	for _, phone := range ch.Remove {
		if phone = strings.TrimSpace(phone); phone == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `DELETE FROM contact_phones WHERE workspace_id = $1 AND contact_id = $2 AND number_key = phone_key($3)`, wid, contactID, phone); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE contacts SET phone = '' WHERE workspace_id = $1 AND id = $2 AND phone <> '' AND phone_key(phone) = phone_key($3)`, wid, contactID, phone); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `WITH x AS (DELETE FROM contact_phones WHERE contact_id = $2 AND number_key = (
				SELECT f.number_key FROM contact_phones f JOIN contacts c ON c.id = f.contact_id
				WHERE c.workspace_id = $1 AND c.id = $2 AND c.phone = '' ORDER BY f.created_at, f.number_key LIMIT 1)
			RETURNING phone)
		UPDATE contacts c SET phone = x.phone FROM x WHERE c.workspace_id = $1 AND c.id = $2`, wid, contactID); err != nil {
		return err
	}
	for _, raw := range add {
		phone, err := CleanContactPhone(raw)
		if err != nil {
			return err
		}
		if _, err := AddContactPhone(ctx, tx, wid, contactID, phone); err != nil {
			return err
		}
	}
	return nil
}

// PhoneQuery is the digits that find q among phone numbers, or "" when q does not read as one:
// it has anything but digits and the marks numbers are written with, or fewer than 4 digits.
// The zeros in front of a longer one go, as they stand for a country code or are none of it:
// "0470 12 34 56" finds +32 470 12 34 56, and 0032 470 finds it too. The last four digits of a
// number keep theirs.
func PhoneQuery(q string) string {
	q = strings.ReplaceAll(strings.TrimSpace(q), "(0)", "")
	var b strings.Builder
	for _, r := range q {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case unicode.IsSpace(r) || strings.ContainsRune("+().-/", r):
		default:
			return ""
		}
	}
	digits := b.String()
	if s := strings.TrimLeft(digits, "0"); len(s) >= 5 {
		digits = s
	}
	if len(digits) < 4 || len(digits) > 15 {
		return ""
	}
	return digits
}

// PhoneContactsSQL selects the ids of the contacts of workspace ws (a placeholder) one of whose
// numbers, primary or extra, has the PhoneQuery in the placeholder arg in it. Both halves read an
// index of their workspace's numbers.
func PhoneContactsSQL(ws, arg string) string {
	return `SELECT id FROM contacts WHERE workspace_id = ` + ws + ` AND phone <> '' AND ` + PhoneDigitsSQL + ` LIKE '%' || ` + arg + ` || '%'
		UNION ALL SELECT contact_id FROM contact_phones WHERE workspace_id = ` + ws + ` AND number_key LIKE '%' || ` + arg + ` || '%'`
}
