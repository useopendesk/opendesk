package email

import (
	"testing"

	"github.com/useopendesk/opendesk/internal/crypto"
)

// Mail from a new address makes a contact in the company that has its domain. A contact there
// already, and one at a public provider, are left without.
func TestInboundNewContactJoinsCompany(t *testing.T) {
	w := newWorld(t)
	m := w.mailbox(InboundForwarding, OutboundSystem, nil)
	mustExec(t, w.d, `WITH c AS (INSERT INTO companies (workspace_id, name, domain) VALUES ($1, 'Acme', 'acme.example') RETURNING id)
		INSERT INTO company_domains (workspace_id, company_id, domain) SELECT $1, id, 'acme.test' FROM c`, w.wid)
	mustExec(t, w.d, `INSERT INTO contacts (workspace_id, email, name) VALUES ($1, 'old@acme.example', 'Old')`, w.wid)

	for from, want := range map[string]string{"ann@acme.example": "Acme", "bob@acme.test": "Acme", "cy@eu.acme.example": "", "di@gmail.com": "", "old@acme.example": ""} {
		id := w.receive(m, fixture(t, "new_plain.eml", "{{FROM}}", from, "{{TO}}", w.forwardAddr(m, ""), "{{ID}}", crypto.RandomString(8)))
		tk := w.ticket(w.messageFor(id).TicketID)
		var email, got string
		if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT c.email, COALESCE(co.name, '') FROM tickets t JOIN contacts c ON c.id = t.contact_id
			LEFT JOIN companies co ON co.id = c.company_id WHERE t.id = $1`, tk.ID).Scan(&email, &got); err != nil {
			t.Fatal(err)
		}
		if email != from || got != want {
			t.Errorf("mail from %s: contact %s in %q, want %q", from, email, got, want)
		}
	}
}
