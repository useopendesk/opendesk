package contacts_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/contacts"
	"github.com/useopendesk/opendesk/internal/helpdesk/hdtest"
	"github.com/useopendesk/opendesk/internal/helpdesk/tickets"
)

type withPhones struct {
	contact
	Phone  string   `json:"phone"`
	Phones []string `json:"phones"`
}

func TestContactPhones(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a := ws.Agent.As(ws)

	var jane, other withPhones
	e.Do("POST", "/v1/contacts", a, map[string]any{"name": "Jane"}).Want(t, 201).JSON(t, &jane)
	if jane.Phones == nil || len(jane.Phones) != 0 {
		t.Fatalf("a new contact has extras: %v", jane.Phones)
	}
	self := "/v1/contacts/" + jane.ID
	type body = map[string]any
	// set patches her and checks the numbers she has after.
	set := func(b body, primary string, extras ...string) {
		t.Helper()
		e.Do("PATCH", self, a, b).Want(t, 200).JSON(t, &jane)
		if jane.Phone != primary || !slices.Equal(jane.Phones, extras) {
			t.Fatalf("after %v: %q %q, want %q %q", b, jane.Phone, jane.Phones, primary, extras)
		}
	}

	// The first number is the primary, the next ones sit beside it as they were written. She has
	// a number once, however it is written.
	_, seq := e.Events(ws.ID, 0)
	set(body{"add_phones": []string{" +32 470 12 34 56 "}}, "+32 470 12 34 56")
	set(body{"add_phones": []string{"+1 (555) 010-0199", "0032470123456", "02/555.01.00", "+32 (0)470 12 34 56", "15550100199"}},
		"+32 470 12 34 56", "+1 (555) 010-0199", "02/555.01.00")
	if evs, _ := e.Events(ws.ID, seq); !slices.Equal(evs, []string{"contact.updated", "contact.updated"}) {
		t.Fatalf("events %v", evs)
	}
	for _, n := range []string{"", "12", "call me", "+32 470\n12 34 56", strings.Repeat("1", 51)} {
		e.Do("PATCH", self, a, body{"add_phones": []string{n}}).Want(t, 422)
		e.Do("PATCH", self, a, body{"phones": []string{n}}).Want(t, 422)
	}
	// Two contacts may share a number.
	e.Do("POST", "/v1/contacts", a, body{"name": "Bob", "phone": "+32470123456", "phones": []string{"+1 555 010 0199"}}).Want(t, 201).JSON(t, &other)
	if other.Phone != "+32470123456" || !slices.Equal(other.Phones, []string{"+1 555 010 0199"}) {
		t.Fatalf("created with numbers: %+v", other)
	}

	// An extra set as the primary swaps places with it, so neither is lost.
	set(body{"phone": "+1 (555) 010-0199"}, "+1 (555) 010-0199", "+32 470 12 34 56", "02/555.01.00")
	set(body{"phone": "0032470123456"}, "0032470123456", "+1 (555) 010-0199", "02/555.01.00")
	set(body{"phone": "+32 470 12 34 56"}, "+32 470 12 34 56", "+1 (555) 010-0199", "02/555.01.00") // the same, written another way
	set(body{"name": "Jane D."}, "+32 470 12 34 56", "+1 (555) 010-0199", "02/555.01.00")
	set(body{"phone": "+49 30 901820"}, "+49 30 901820", "+1 (555) 010-0199", "02/555.01.00")
	// A cleared primary hands over to the first extra.
	set(body{"phone": ""}, "+1 (555) 010-0199", "02/555.01.00")

	// The list beside the primary is replaced as a whole, also together with the primary.
	set(body{"phones": []string{"+49 30 1", "+1 555 010 0199", "+49 30 2", "0049 30 1"}}, "+1 (555) 010-0199", "+49 30 1", "+49 30 2")
	set(body{"phone": "+49 30 2", "phones": []string{"+49 30 3", "+1 555 010 0199"}}, "+49 30 2", "+49 30 3", "+1 555 010 0199")
	set(body{"phone": "", "phones": []string{"+49 30 4", "+49 30 5"}}, "+49 30 4", "+49 30 5")

	// Numbers are removed however they are written, the primary too; one she lacks is no error.
	set(body{"remove_phones": []string{"0049304", "+1 999 999", ""}, "add_phones": []string{"+49 30 6"}}, "+49 30 5", "+49 30 6")
	set(body{"remove_phones": []string{"+49 30 6"}}, "+49 30 5")
	set(body{"remove_phones": []string{"+49 30 5"}}, "")
	set(body{"phones": []string{}}, "")

	// At most 20 beside the primary.
	var many []string
	for i := 0; i <= domain.MaxContactPhones; i++ {
		many = append(many, hdtest.Fmt("+1 555 020 %04d", i))
	}
	set(body{"add_phones": many}, many[0], many[1:]...)
	e.Do("PATCH", self, a, body{"add_phones": []string{"+1 555 030 0000"}}).Want(t, 422)

	// Viewers read only; another workspace's contact is not found.
	e.Do("PATCH", self, ws.Viewer.As(ws), body{"add_phones": []string{"+1 555 040 0000"}}).Want(t, 403)
	foreign := e.NewWorkspace()
	e.Do("PATCH", self, foreign.Agent.As(foreign), body{"add_phones": []string{"+1 555 040 0000"}}).Want(t, 404)
}

// People and their tickets are found by any of their numbers, in any way of writing it.
func TestSearchByPhone(t *testing.T) {
	e := hdtest.New(t, contacts.Register, tickets.Register)
	ws, elsewhere := e.NewWorkspace(), e.NewWorkspace()
	a := ws.Agent.As(ws)
	make := func(w hdtest.WS) string {
		var c withPhones
		e.Do("POST", "/v1/contacts", w.Agent.As(w), map[string]any{"name": "Jane", "phone": "+32 (0)470 12 34 56", "phones": []string{"+1 (555) 010-0199"}}).Want(t, 201).JSON(t, &c)
		e.Do("POST", "/v1/tickets", w.Agent.As(w), map[string]any{"subject": "Parcel", "contact_id": c.ID, "body_html": "<p>x</p>"}).Want(t, 201)
		return c.ID
	}
	jane := make(ws)
	make(elsewhere)
	e.Do("POST", "/v1/contacts", a, map[string]any{"name": "Nobody", "phone": "+49 30 901820"}).Want(t, 201)

	for q, hit := range map[string]bool{
		"+32 470 12 34 56": true, "0032470123456": true, "0470/12.34.56": true, "470 12 34": true, "0032 470": true,
		"+15550100199": true, "(555) 010-0199": true, "0199": true,
		"+32 470 12 34 57": false, "199": false,
	} {
		var people page[withPhones]
		var found page[struct {
			Contact struct {
				ID string `json:"id"`
			} `json:"contact"`
		}]
		var both struct {
			Contacts []withPhones `json:"contacts"`
			Tickets  []any        `json:"tickets"`
		}
		e.Do("GET", "/v1/contacts?q="+url.QueryEscape(q), a, nil).Want(t, 200).JSON(t, &people)
		e.Do("GET", "/v1/tickets?q="+url.QueryEscape(q), a, nil).Want(t, 200).JSON(t, &found)
		e.Do("GET", "/v1/search?q="+url.QueryEscape(q), a, nil).Want(t, 200).JSON(t, &both)
		n := 0
		if hit {
			n = 1
		}
		if len(people.Data) != n || len(found.Data) != n || len(both.Contacts) != n || len(both.Tickets) != n {
			t.Errorf("%q: %d people, %d tickets, %d and %d in search, want %d", q, len(people.Data), len(found.Data), len(both.Contacts), len(both.Tickets), n)
			continue
		}
		if hit && (people.Data[0].ID != jane || found.Data[0].Contact.ID != jane) {
			t.Errorf("%q found %+v %+v", q, people.Data, found.Data)
		}
	}
}

// Merging keeps every number of both contacts once, and the staying contact's primary.
func TestMergeContactPhones(t *testing.T) {
	e := hdtest.New(t, contacts.Register)
	ws := e.NewWorkspace()
	a, admin := ws.Agent.As(ws), ws.Admin.As(ws)
	with := func(primary string, extras ...string) merged {
		var c merged
		e.Do("POST", "/v1/contacts", a, map[string]any{"name": "P", "phone": primary, "phones": append([]string{}, extras...)}).Want(t, 201).JSON(t, &c)
		return c
	}
	merge := func(from, into merged) *hdtest.Resp {
		return e.Do("POST", "/v1/contacts/"+from.ID+"/merge", admin, map[string]any{"into": into.ID})
	}
	var got merged
	merge(with("+1 555 0101", "001 555 0100", "+1 555 0103"), with("+1 555 0100", "+1 555 0102", "+1 555-0103")).Want(t, 200).JSON(t, &got)
	if got.Phone != "+1 555 0100" || !slices.Equal(got.Phones, []string{"+1 555 0102", "+1 555-0103", "+1 555 0101"}) {
		t.Fatalf("merged: %q %q", got.Phone, got.Phones)
	}
	// One without a number takes the other's first as its primary.
	merge(with("+1 555 0201", "+1 555 0202"), with("")).Want(t, 200).JSON(t, &got)
	if got.Phone != "+1 555 0201" || !slices.Equal(got.Phones, []string{"+1 555 0202"}) {
		t.Fatalf("merged into one without a number: %q %q", got.Phone, got.Phones)
	}
	// More than 20 extras is refused, and nothing moves.
	var many []string
	for i := 0; i < domain.MaxContactPhones; i++ {
		many = append(many, hdtest.Fmt("+1 555 03%02d", i))
	}
	full, one := with("+1 555 0400", many...), with("+1 555 0401")
	merge(one, full).Want(t, 422)
	e.Do("GET", "/v1/contacts/"+one.ID, a, nil).Want(t, 200).JSON(t, &got)
	if got.Phone != "+1 555 0401" {
		t.Fatalf("after the refusal: %+v", got)
	}
}
