package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/collab"
)

// What the question shows of a long mail. What is left out is counted, never hidden.
const (
	maxAskedText  = 3000
	maxAskedLinks = 10
)

type collabSendResult struct {
	Sent bool `json:"sent"`
	// Outcome is sent, declined, dismissed, ask_in_mail or unknown.
	Outcome   string `json:"outcome"`
	MessageID string `json:"message_id,omitempty"`
	OpenURL   string `json:"open_url,omitempty"`
	Note      string `json:"note"`
}

func sendCollabDraft(ctx context.Context, c *caller, raw json.RawMessage) (any, error) {
	a, err := decode[struct {
		DraftID string `json:"draft_id"`
		Version string `json:"draft_version"`
	}](raw)
	if err != nil {
		return nil, err
	}
	id, err := idRef(a.DraftID, "draft_id")
	if err != nil {
		return nil, err
	}
	if a.Version == "" {
		return nil, invalid("draft_version is required")
	}
	ctx = auth.WithAskedInClient(ctx)
	path := "/v1/collab/drafts/" + id

	said, confirmation := c.personAnswer()
	switch said {
	case answerNo:
		return collabSendResult{Outcome: "declined", Note: "The person said no. The draft is still there. Do not ask again unless they bring it up."}, nil
	case answerLeft:
		return collabSendResult{Outcome: "dismissed", Note: "The person closed the question without answering. The draft is still there. Ask what they want to change."}, nil
	case answerNone:
		var review collab.SendReview
		if err := c.do(ctx, http.MethodPost, path+"/send-review", nil, map[string]string{"draft_version": a.Version}, &review); err != nil {
			return nil, err
		}
		if !c.canAsk() {
			return collabSendResult{Outcome: "ask_in_mail",
				OpenURL: strings.TrimRight(c.srv.d.Cfg.AppURL, "/") + "/mail/drafts/" + review.ThreadID.String(),
				Note:    "Not sent. This app cannot ask the person, so give them the link: it opens the draft in Mail, where they press Send."}, nil
		}
		return ask(sendQuestion(review), review.Confirmation), nil
	}

	var sent collab.ConfirmedSend
	err = c.do(ctx, http.MethodPost, path+"/send-confirmed", nil, map[string]string{"confirmation": confirmation}, &sent)
	if statusOf(err) >= 500 {
		return collabSendResult{Outcome: "unknown", Note: "The mail provider did not confirm the send, so it may have gone out. Do not send it again. " +
			"Ask the person to check Sent first."}, nil
	}
	if err != nil {
		return nil, err
	}
	return collabSendResult{Sent: true, Outcome: "sent", MessageID: sent.MessageID.String(), Note: "Sent."}, nil
}

// sendQuestion is the email as the person reads it before saying yes. Some clients fold a
// question after three lines (Claude Code does), so the first three say who gets it, what it is, and what
// its writer wants checked with the files and links that go along; the text follows. Every value stays on its own line, so neither a
// subject nor a body can pass for an address.
func sendQuestion(r collab.SendReview) string {
	var to []string
	for _, list := range []struct {
		addrs []string
		mark  string
	}{{r.To, ""}, {r.Cc, " (cc)"}, {r.Bcc, " (bcc)"}} {
		for _, a := range list.addrs {
			to = append(to, oneLine(a)+list.mark)
		}
	}
	subject := oneLine(r.Subject)
	if subject == "" {
		subject = "(no subject)"
	}
	// The count comes first: a client may cut a long line.
	who := strings.Join(to, ", ")
	if len(to) > 1 {
		who = fmt.Sprintf("%d people: %s", len(to), who)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Send this email to %s?\nSubject: %s · From: %s\n", who, subject, oneLine(r.From))

	var along []string
	if r.NeedsCheck != "" {
		along = append(along, "Check first: "+oneLine(r.NeedsCheck))
	}
	if len(r.Files) > 0 {
		along = append(along, "Files: "+joined(r.Files))
	}
	if len(r.Links) > 0 {
		shown := joined(r.Links[:min(len(r.Links), maxAskedLinks)])
		if n := len(r.Links) - maxAskedLinks; n > 0 {
			shown += fmt.Sprintf(" and %d more", n)
		}
		along = append(along, "Links to: "+shown)
	}
	if len(along) > 0 {
		b.WriteString(strings.Join(along, " · ") + "\n")
	}
	text := []rune(strings.TrimSpace(visibleText(r.Text)))
	if len(text) == 0 {
		b.WriteString("(no text)")
		return b.String()
	}
	b.WriteString(string(text[:min(len(text), maxAskedText)]))
	if n := len(text) - maxAskedText; n > 0 {
		fmt.Fprintf(&b, "\n(%d more characters are not shown. Open the draft in Mail to read all of it.)", n)
	}
	return b.String()
}

func joined(list []string) string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = oneLine(v)
	}
	return strings.Join(out, ", ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(visibleText(s)), " ") }

// visibleText drops characters that change how the rest reads without being seen.
func visibleText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}
