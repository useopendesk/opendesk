package mcpserver

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/collab"
	"github.com/useopendesk/opendesk/internal/crypto"
)

// A reply's recipients follow the composer: the sender or its Reply-To, the recipients of
// mail the account wrote, and everyone else on reply all, never the account's own addresses.
func TestReplyRecipients(t *testing.T) {
	d := &apiMailDetail{}
	d.Account.Email = "sales@acme.test"
	d.Account.Identities = append(d.Account.Identities, struct {
		Email   string `json:"email"`
		CanSend bool   `json:"can_send"`
	}{Email: "Orders@acme.test", CanSend: true})
	in := &apiMailMessage{From: mailAddress{Email: "Frank@Example.com"},
		To: []mailAddress{{Email: "orders@acme.test"}, {Email: "gina@example.com"}}, Cc: []mailAddress{{Email: "hal@example.com"}, {Email: "frank@example.com"}}}

	to, cc := replyRecipients(d, in, false)
	if !slices.Equal(to, []string{"frank@example.com"}) || len(cc) != 0 {
		t.Fatalf("reply: %v %v", to, cc)
	}
	to, cc = replyRecipients(d, in, true)
	if !slices.Equal(to, []string{"frank@example.com"}) || !slices.Equal(cc, []string{"gina@example.com", "hal@example.com"}) {
		t.Fatalf("reply all: %v %v", to, cc)
	}
	in.ReplyTo = []mailAddress{{Email: "desk@example.com"}}
	if to, _ = replyRecipients(d, in, false); !slices.Equal(to, []string{"desk@example.com"}) {
		t.Fatalf("reply-to: %v", to)
	}
	out := &apiMailMessage{Outgoing: true, From: mailAddress{Email: "sales@acme.test"}, To: []mailAddress{{Email: "ivy@example.com"}}}
	if to, _ = replyRecipients(d, out, false); !slices.Equal(to, []string{"ivy@example.com"}) {
		t.Fatalf("own mail: %v", to)
	}
}

func TestMCPDraftAttachments(t *testing.T) {
	e := newEnv(t)
	account, err := collab.CreateDemoAccount(e.Ctx, e.D, e.WS.ID, collab.DemoAccount{
		OwnerID: e.WS.Owner.ID, Email: "sales@example.invalid",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = collab.AddDemoThreads(e.Ctx, e.D, e.WS.ID, account, []collab.DemoThread{{
		Messages: []collab.DemoMessage{{
			From: collab.Address{Email: "buyer@example.invalid"}, To: []collab.Address{{Email: "sales@example.invalid"}},
			Subject: "Quote?", HTML: "<p>Can you send a quote?</p>", Folders: []string{"inbox"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	connect := func() *mcp.ClientSession {
		t.Helper()
		key := e.APIKey(e.WS, auth.ScopeCollabDraft)
		e.Exec(`UPDATE api_keys SET created_by = $1 WHERE workspace_id = $2 AND key_hash = $3`, e.WS.Owner.ID, e.WS.ID, crypto.HashToken(key))
		return e.session(key)
	}
	bot := connect()
	var inbox struct {
		Conversations []outConversation `json:"conversations"`
	}
	call(t, bot, "list_collab_conversations", map[string]any{"account_id": account.String()}, &inbox)
	if len(inbox.Conversations) != 1 {
		t.Fatalf("conversations: %+v", inbox)
	}
	thread := inbox.Conversations[0].ID

	refused := func(s *mcp.ClientSession, tool string, args map[string]any, code string) {
		t.Helper()
		res := call(t, s, tool, args, nil)
		var problem struct {
			Code string `json:"code"`
		}
		if !res.IsError || json.Unmarshal([]byte(text(res)), &problem) != nil || problem.Code != code {
			t.Fatalf("%s should return %s, got %s", tool, code, text(res))
		}
	}
	refused(bot, "upload_collab_attachment", map[string]any{"filename": "blocked.exe", "content_base64": "dGVzdA=="}, "file_type_refused")
	upload := func(filename, text string) string {
		t.Helper()
		var file outAttachment
		call(t, bot, "upload_collab_attachment", map[string]any{
			"filename": filename, "content_base64": base64.StdEncoding.EncodeToString([]byte(text)),
		}, &file)
		return file.AttachmentID
	}
	args := map[string]any{"conversation": thread, "body": "See the quote.", "attachment_ids": []string{upload("quote.txt", "Price: 42")}}
	refused(connect(), "draft_collab_reply", args, "validation_failed")

	save := func(want ...string) string {
		t.Helper()
		var draft collabDraftResult
		call(t, bot, "draft_collab_reply", args, &draft)
		if draft.DraftID == "" || !slices.Equal(draft.Attachments, want) ||
			(args["draft_id"] != nil && draft.DraftID != args["draft_id"]) {
			t.Fatalf("saved draft: %+v; want attachments %v", draft, want)
		}
		return draft.DraftID
	}
	args["draft_id"] = save("quote.txt")
	args["body"] = "Please see the quote."
	delete(args, "attachment_ids")
	save("quote.txt")
	args["attachment_ids"] = []string{upload("terms.txt", "Payment in 14 days")}
	save("quote.txt", "terms.txt")

	open := e.Do("GET", "/v1/collab/threads/"+thread, e.WS.Owner.As(e.WS), nil)
	var detail collab.MailThreadDetail
	if open.Status != http.StatusOK || json.Unmarshal(open.Body, &detail) != nil || len(detail.Messages) != 2 {
		t.Fatalf("read the draft as a member: %d %s", open.Status, open.Body)
	}
	draft := detail.Messages[1]
	if !draft.Draft || len(draft.Attachments) != 2 {
		t.Fatalf("reviewable draft: %+v", draft)
	}
	for i, want := range []string{"Price: 42", "Payment in 14 days"} {
		link, err := url.Parse(draft.Attachments[i].URL)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := e.Srv.Client().Get(e.Srv.URL + link.RequestURI())
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || string(data) != want {
			t.Fatalf("attachment %d: status %d, data %q, err %v", i, resp.StatusCode, data, err)
		}
	}
}
