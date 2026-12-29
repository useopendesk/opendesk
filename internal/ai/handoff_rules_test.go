package ai

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/ids"
)

// offered are the tools the model's last request had.
func (e *env) offered() []string {
	var names []string
	tools, _ := e.F.last()["tools"].([]any)
	for _, x := range tools {
		if m, ok := x.(map[string]any); ok {
			name, _ := m["name"].(string)
			names = append(names, name)
		}
	}
	return names
}

// systemText is the system prompt of the model's last request.
func (e *env) systemText() string {
	raw, _ := json.Marshal(e.F.last()["system"])
	return string(raw)
}

// Every rule that hands a conversation to the team is on by default and can be turned off by
// itself (contracts/agent.md "Handoff rules").
func TestHandoffRuleSettings(t *testing.T) {
	e := newEnv(t, opts{billing: true})
	get := func() hd.AISettings {
		st, err := hd.LoadSettings(e.Ctx, e.D.DB.Pool, e.WS.ID)
		if err != nil {
			t.Fatal(err)
		}
		return st.AI()
	}
	if a := get(); !a.WidgetHandoffAgent || !a.WidgetHandoffVisitorRequest || !a.WidgetHandoffNeedsHuman || a.WidgetMaxReplies != 20 || a.WidgetContactHourlyLimit != 5 {
		t.Fatalf("defaults %+v", a)
	}
	path := "/v1/ai/settings"
	for _, bad := range []map[string]any{{"widget_max_replies": -1}, {"widget_max_replies": 101}, {"widget_contact_hourly_limit": -1},
		{"widget_contact_hourly_limit": 101}, {"widget_handoff_agent": "no"}} {
		e.Do("PATCH", path, e.admin(), bad).Want(t, 422)
	}
	e.Do("PATCH", path, e.agent(), map[string]any{"widget_handoff_agent": false}).Want(t, 403)
	e.Do("PATCH", path, e.admin(), map[string]any{"widget_handoff_agent": false, "widget_max_replies": 0, "widget_contact_hourly_limit": 0}).Want(t, 200)
	if a := get(); a.WidgetHandoffAgent || !a.WidgetHandoffVisitorRequest || !a.WidgetHandoffNeedsHuman || a.WidgetMaxReplies != 0 || a.WidgetContactHourlyLimit != 0 {
		t.Fatalf("saved %+v", a)
	}
	if a := get(); a.ReplyLimitReached(1000) || a.HourlyLimitReached(1000) {
		t.Fatal("0 is not no limit")
	}
}

func TestChatHandoffRules(t *testing.T) {
	e := newEnv(t, opts{billing: true, jev: true})
	e.settings(map[string]any{"widget_answers": true})
	e.TS.set("needs_human", noulAns(0.95))
	handedOff := func(tid uuid.UUID) bool { return e.loadTicket(tid).Custom["ai_handoff"] == true }

	// The decision model's check off: the message goes to the agent without a decision call.
	e.settings(map[string]any{"widget_handoff_needs_human": false})
	asked := e.TS.calls()
	_, tid, _ := widgetConversation(e, "How do I reset my password?")
	e.runWidgetJobs()
	if handedOff(tid) || len(publicMessages(e, tid)) != 2 || e.TS.calls() != asked {
		t.Fatalf("answered %d, decision calls %d", len(publicMessages(e, tid)), e.TS.calls()-asked)
	}
	if !slices.Contains(e.offered(), "handoff_to_human") {
		t.Fatalf("the agent's own handoff went with it: %v", e.offered())
	}

	// The word check off: a message asking for a person goes to the agent, who may still hand off.
	e.settings(map[string]any{"widget_handoff_visitor_request": false})
	_, tid, _ = widgetConversation(e, "Is there a human here?")
	e.runWidgetJobs()
	if handedOff(tid) || len(publicMessages(e, tid)) != 2 || !slices.Contains(e.offered(), "handoff_to_human") {
		t.Fatalf("handed off %v, tools %v", handedOff(tid), e.offered())
	}

	// The agent's own handoff off: no tool, nothing about one in its instructions, and a call
	// of it changes nothing.
	e.settings(map[string]any{"widget_handoff_agent": false})
	e.F.queue("widget", "I can't refund that here.\n@tool handoff_to_human {\"reason\":\"refund\"}", "You can write to billing instead.")
	_, tid, _ = widgetConversation(e, "I want my money back")
	e.runWidgetJobs()
	if ms := publicMessages(e, tid); handedOff(tid) || len(ms) != 2 || !strings.Contains(ms[1].BodyText, "billing") {
		t.Fatalf("handed off %v: %+v", handedOff(tid), ms)
	}
	if slices.Contains(e.offered(), "handoff_to_human") {
		t.Fatalf("tools %v", e.offered())
	}
	if sys := e.systemText(); strings.Contains(sys, "handoff_to_human") || strings.Contains(sys, "Before handing off") || strings.Contains(sys, "offer the team") {
		t.Fatalf("the prompt still hands off: %s", sys)
	}

	// The rules left on still hand off with the agent's line, for which it gets the tool.
	e.settings(map[string]any{"widget_handoff_visitor_request": true})
	e.F.queue("widget", "A person from the team will reply here.\n@tool handoff_to_human {\"reason\":\"asked\"}")
	_, tid, _ = widgetConversation(e, "Can I talk to a real person?")
	e.runWidgetJobs()
	if !handedOff(tid) || !strings.Contains(lastMessage(e, tid).BodyText, "person from the team") || !slices.Contains(e.offered(), "handoff_to_human") {
		t.Fatalf("no handoff, tools %v", e.offered())
	}

	// No reply limit: the agent answers past the default.
	reply := func(limit int) bool {
		t.Helper()
		e.settings(map[string]any{"widget_max_replies": limit})
		va, tid, _ := widgetConversation(e, "How do I reset my password?")
		e.runWidgetJobs()
		for range hd.DefaultWidgetMaxReplies {
			e.Exec(`INSERT INTO messages (id, workspace_id, ticket_id, kind, direction, author_type, ai, body_html, body_text)
				VALUES ($1, $2, $3, 'reply', 'outbound', 'system', true, '<p>a</p>', 'a')`, ids.New(), e.WS.ID, tid)
		}
		e.Do("POST", "/v1/widget/conversations/"+tid.String()+"/messages", va, map[string]any{"body": "And on mobile?"}).Want(t, 201)
		e.runWidgetJobs()
		return handedOff(tid)
	}
	if reply(0) {
		t.Fatal("handed off without a limit")
	}
	if !reply(hd.DefaultWidgetMaxReplies) {
		t.Fatal("no handoff at the limit")
	}
}

func TestEmailHandoffRules(t *testing.T) {
	e := newEnv(t, opts{billing: true, jev: true})
	mb := e.emailMailbox("send")
	e.TS.set("needs_human", noulAns(0.95))
	e.settings(map[string]any{"widget_handoff_needs_human": false, "widget_handoff_agent": false})
	asked := e.TS.calls()
	from := customerEmail()
	tid, mid := e.emailTicket(mb, from, "Account", "This is the third time I ask, fix my account now")
	e.emailAnswer(tid, mid)
	if ms := publicMessages(e, tid); len(ms) != 2 || !ms[1].AI || e.TS.calls() != asked || e.loadTicket(tid).Custom["ai_handoff"] == true {
		t.Fatalf("not answered: %+v", ms)
	}
	if sys := e.systemText(); slices.Contains(e.offered(), "handoff_to_human") || strings.Contains(sys, "handoff_to_human") ||
		strings.Contains(userText(e.F.last()), "handoff_to_human") {
		t.Fatalf("still hands off, tools %v: %s", e.offered(), sys)
	}

	// The hourly limit is the workspace's own, 0 for none.
	answered := func(limit int) bool {
		t.Helper()
		e.settings(map[string]any{"widget_contact_hourly_limit": limit})
		tid, mid := e.emailTicket(mb, from, "Password", "How do I reset my password?")
		e.emailAnswer(tid, mid)
		return len(publicMessages(e, tid)) == 2
	}
	if answered(1) {
		t.Fatal("answered past a limit of 1")
	}
	if !answered(2) {
		t.Fatal("silent under a limit of 2")
	}
	for range hd.DefaultWidgetContactHourlyLimit + 1 {
		if !answered(0) {
			t.Fatal("silent without a limit")
		}
	}
}

// The playground and test runs hand off where a real chat would, by the saved rules or by
// unsaved edits of them.
func TestTrialHandoffRules(t *testing.T) {
	e := newEnv(t, opts{billing: true, jev: true})
	e.TS.set("needs_human", noulAns(0.1))
	run := func(settings map[string]any, texts ...string) PlaygroundOutput {
		t.Helper()
		msgs := make([]map[string]any, len(texts))
		for i, x := range texts {
			msgs[i] = map[string]any{"role": []string{"visitor", "agent"}[i%2], "text": x}
		}
		var out PlaygroundOutput
		e.Do("POST", "/v1/ai/agent/playground", e.admin(), map[string]any{"messages": msgs, "settings": settings}).Want(t, 200).JSON(t, &out)
		return out
	}
	if !run(nil, "Can I talk to a real person?").Handoff {
		t.Fatal("asking for a person does not hand off")
	}
	if run(map[string]any{"widget_handoff_visitor_request": false}, "Can I talk to a real person?").Handoff {
		t.Fatal("handed off with the rule off")
	}
	limit := []string{"How do I reset my password?", "From the sign-in page.", "And on mobile?"}
	if !run(map[string]any{"widget_max_replies": 1}, limit...).Handoff || run(map[string]any{"widget_max_replies": 0}, limit...).Handoff {
		t.Fatal("the reply limit is not followed")
	}
	run(map[string]any{"widget_handoff_agent": false}, "How do I reset my password?")
	if slices.Contains(e.offered(), "handoff_to_human") {
		t.Fatalf("tools %v", e.offered())
	}
	e.TS.set("needs_human", noulAns(0.95))
	asked := e.TS.calls()
	run(map[string]any{"widget_handoff_needs_human": false}, "How do I reset my password?")
	if strings.Contains(userText(e.F.last()), "needs a person") || e.TS.calls() != asked {
		t.Fatal("the check ran with the rule off")
	}
	run(nil, "How do I reset my password?")
	if !strings.Contains(userText(e.F.last()), "needs a person") || e.TS.calls() != asked+1 {
		t.Fatal("the check did not run")
	}

	// A test run takes the same checks.
	e.TS.set("needs_human", noulAns(0.1))
	e.createTest(map[string]any{"name": "Asks for a person", "messages": []map[string]any{{"role": "visitor", "text": "Can I talk to a real person?"}},
		"expectations": []map[string]any{{"kind": "handoff"}}})
	passed := func(settings map[string]any) bool {
		t.Helper()
		r := e.startRun(map[string]any{"settings": settings})
		e.runTestJobs()
		return e.getRun(r.ID).Passed == 1
	}
	if !passed(nil) || passed(map[string]any{"widget_handoff_visitor_request": false}) {
		t.Fatal("test runs do not follow the rules")
	}
}
