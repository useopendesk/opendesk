package collab

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/useopendesk/opendesk/internal/auth"
)

// A draft its AI client wants checked says why in the list and the conversation, goes out only
// from the open composer, and stays told apart in the client's own feed (GH#822).
func TestDraftNeedsCheck(t *testing.T) {
	w, g, a, threads := queueWorld(t, 3)
	bot := w.api(w.key(w.agent, "Local drafter", auth.ScopeCollabDraft))
	human := w.api(w.agent)
	var e apiError

	draft := func(i int, over map[string]any) MailMessage {
		t.Helper()
		body := map[string]any{"account_id": a.ID, "mode": "reply", "message_id": w.messageByRemote(a, "m"+string(rune('1'+i))).ID,
			"to": []string{"frank@example.com"}, "subject": "", "body_html": "<p>It is fixed.</p>"}
		for k, v := range over {
			body[k] = v
		}
		var d MailMessage
		if st := doJSON(t, "POST", bot.URL+"/v1/collab/drafts", body, &d); st != 200 || d.AIDraft == nil {
			t.Fatalf("draft: %d %+v", st, d)
		}
		return d
	}
	row := func(i int) *ThreadAIDraft {
		t.Helper()
		var pg struct{ Data []MailThread }
		if st := doJSON(t, "GET", human.URL+"/v1/collab/threads?box=ai_review", nil, &pg); st != 200 {
			t.Fatalf("list: %d", st)
		}
		for _, th := range pg.Data {
			if th.ID == threads[i] {
				return th.AIDraft
			}
		}
		return nil
	}
	is := func(got *string, want string) bool { return got != nil && *got == want }
	path := func(d MailMessage) string { return "/v1/collab/drafts/" + d.ID.String() }

	// The reason is one plain line wherever a person meets the draft.
	d0 := draft(0, map[string]any{"needs_check": "  I could not read\n\u202ethe invoice  "})
	const reason = "I could not read the invoice"
	if !is(d0.AIDraft.NeedsCheck, reason) {
		t.Fatalf("on the draft: %v", d0.AIDraft.NeedsCheck)
	}
	if r := row(0); r == nil || !is(r.NeedsCheck, reason) {
		t.Fatalf("in the list: %+v", r)
	}

	// It is never sent as saved.
	sentBefore := len(g.drafts.sent)
	if st := doJSON(t, "POST", human.URL+path(d0)+"/send", nil, &e); st != 409 || e.Code != "draft_needs_check" || len(g.drafts.sent) != sentBefore {
		t.Fatalf("sent from the list: %d %s", st, e.Code)
	}

	// Saving again keeps the reason unless the client changes or removes it.
	again := map[string]any{"to": []string{"frank@example.com"}, "subject": "Re: Q", "body_html": "<p>It is fixed now.</p>"}
	var d MailMessage
	if st := doJSON(t, "PUT", bot.URL+path(d0), again, &d); st != 200 || !is(d.AIDraft.NeedsCheck, reason) {
		t.Fatalf("kept: %d %+v", st, d.AIDraft)
	}
	again["needs_check"] = ""
	if st := doJSON(t, "PUT", bot.URL+path(d0), again, &d); st != 200 || d.AIDraft.NeedsCheck != nil {
		t.Fatalf("removed: %d %+v", st, d.AIDraft)
	}
	again["needs_check"] = reason
	if st := doJSON(t, "PUT", bot.URL+path(d0), again, &d); st != 200 || !is(d.AIDraft.NeedsCheck, reason) {
		t.Fatalf("back: %d %+v", st, d.AIDraft)
	}

	// The open composer sends it, as it is.
	var sent MailMessage
	if st := doJSON(t, "POST", human.URL+path(d0)+"/send", map[string]any{"to": []string{"frank@example.com"}, "subject": "Re: Q",
		"body_html": d.BodyHTML}, &sent); st != 200 || sent.Draft {
		t.Fatalf("sent from the composer: %d", st)
	}
	if sent.AIDraft == nil || sent.AIDraft.NeedsCheck != nil {
		t.Fatalf("the sent message still asks for a check: %+v", sent.AIDraft)
	}

	// A person who saves it has checked it: then it sends as saved.
	d1 := draft(1, map[string]any{"needs_check": "Check the price"})
	if st := doJSON(t, "PUT", human.URL+path(d1), map[string]any{"to": []string{"frank@example.com"}, "subject": "Re: Q", "body_html": "<p>$1.90 each.</p>"}, &d); st != 200 ||
		d.AIDraft == nil || d.AIDraft.NeedsCheck != nil {
		t.Fatalf("taken over: %d %+v", st, d.AIDraft)
	}
	if st := doJSON(t, "POST", human.URL+path(d1)+"/send", nil, nil); st != 200 {
		t.Fatalf("send after the check: %d", st)
	}

	// Without a reason nothing changes: one click sends it.
	d2 := draft(2, map[string]any{"needs_check": " \n "})
	if r := row(2); r == nil || r.NeedsCheck != nil {
		t.Fatalf("no reason: %+v", r)
	}
	if st := doJSON(t, "POST", human.URL+path(d2)+"/send", nil, nil); st != 200 {
		t.Fatalf("send without a reason: %d", st)
	}

	// The client can tell later which of its sent drafts it had asked a check for.
	var pg outcomesPage
	if st := doJSON(t, "GET", bot.URL+"/v1/collab/ai-drafts/outcomes", nil, &pg); st != 200 || len(pg.Data) != 3 {
		t.Fatalf("feed: %d %+v", st, pg.Data)
	}
	want := map[uuid.UUID]string{d0.ID: reason, d1.ID: "Check the price", d2.ID: ""}
	for _, o := range pg.Data {
		if got := o.NeedsCheck; want[o.DraftID] == "" && got != nil || want[o.DraftID] != "" && !is(got, want[o.DraftID]) {
			t.Fatalf("feed for %s: %v, want %q", o.DraftID, got, want[o.DraftID])
		}
	}
}

// Only an AI key asks for a check, and its reason is short.
func TestNeedsCheckInput(t *testing.T) {
	w, _, a, _ := queueWorld(t, 1)
	body := map[string]any{"account_id": a.ID, "mode": "reply", "message_id": w.messageByRemote(a, "m1").ID, "to": []string{"frank@example.com"},
		"subject": "", "body_html": "<p>Hi</p>", "needs_check": "Look at it"}
	var e apiError
	if st := doJSON(t, "POST", w.api(w.agent).URL+"/v1/collab/drafts", body, &e); st != 422 {
		t.Fatalf("a person asks for a check: %d %s", st, e.Code)
	}
	body["needs_check"] = strings.Repeat("x", 201)
	if st := doJSON(t, "POST", w.api(w.key(w.agent, "Bot", auth.ScopeCollabDraft)).URL+"/v1/collab/drafts", body, &e); st != 422 {
		t.Fatalf("a long reason: %d %s", st, e.Code)
	}
}
