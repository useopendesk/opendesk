package email

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/useopendesk/opendesk/internal/crypto"
)

type resendCall struct {
	auth, idem string
	body       resendEmail
}

func fakeResend(t *testing.T, status int, answer string) (*httptest.Server, *[]resendCall) {
	t.Helper()
	calls := &[]resendCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var b resendEmail
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Errorf("body: %v", err)
		}
		*calls = append(*calls, resendCall{auth: r.Header.Get("Authorization"), idem: r.Header.Get("Idempotency-Key"), body: b})
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

// resendMailbox is a forwarding mailbox set up with Resend's SMTP server, as Indy Hall's are.
func resendMailbox(w *world, base string) *mailboxRow {
	w.s.resendAPI, w.s.resendBase = true, base
	return w.mailbox(InboundForwarding, OutboundSMTP, func(m *mailboxRow, c *credentials) {
		m.Config = MailboxConfig{SMTPHost: "smtp.resend.com", SMTPPort: 2465, SMTPTLS: TLSImplicit, SMTPUsername: "resend"}
		c.SMTPPassword = "re_test_key"
	})
}

// A reply from a Resend mailbox goes through Resend's API with both threading headers.
func TestResendAPIReplyKeepsThreadingHeaders(t *testing.T) {
	w := newWorld(t)
	srv, calls := fakeResend(t, 200, `{"id":"re_123"}`)
	m := resendMailbox(w, srv.URL)
	from := customer()
	in := w.receive(m, fixture(t, "new_plain.eml", "{{FROM}}", from, "{{TO}}", w.forwardAddr(m, ""), "{{ID}}", "abc"+crypto.RandomString(6)))
	inMsg := w.messageFor(in)
	mid := w.agentReply(inMsg.TicketID, "Unplug it now & call us.", "")
	if err := w.s.sendMessage(w.ctx, w.wid, mid, false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("Resend got %d calls", len(*calls))
	}
	c := (*calls)[0]
	want := *inMsg.MsgID
	if c.body.Headers["In-Reply-To"] != want || !strings.Contains(c.body.Headers["References"], want) {
		t.Fatalf("threading headers %v, want %s", c.body.Headers, want)
	}
	if c.auth != "Bearer re_test_key" || c.idem == "" || len(c.body.To) != 1 || c.body.To[0] != from {
		t.Fatalf("auth %q idem %q to %v", c.auth, c.idem, c.body.To)
	}
	if !strings.Contains(c.body.From, m.Email) || !strings.Contains(c.body.HTML, "Unplug it now") || c.body.Headers[loopHeader] == "" {
		t.Fatalf("from %q headers %v", c.body.From, c.body.Headers)
	}
	if got := w.message(mid); got.Delivery != "sent" {
		t.Fatalf("delivery %v", got.Delivery)
	}
}

// Resend refusing the message fails the send for good; a busy Resend is retried.
func TestResendAPIFailures(t *testing.T) {
	for _, tc := range []struct {
		status    int
		permanent bool
	}{{422, true}, {429, false}, {503, false}} {
		w := newWorld(t)
		srv, _ := fakeResend(t, tc.status, `{"message":"nope"}`)
		m := resendMailbox(w, srv.URL)
		in := w.receive(m, fixture(t, "new_plain.eml", "{{FROM}}", customer(), "{{TO}}", w.forwardAddr(m, ""), "{{ID}}", "abc"+crypto.RandomString(6)))
		mid := w.agentReply(w.messageFor(in).TicketID, "Hi", "")
		err := w.s.sendMessage(w.ctx, w.wid, mid, false)
		if tc.permanent {
			if got := w.message(mid); got.Delivery != "failed" {
				t.Fatalf("%d: delivery %v err %v", tc.status, got.Delivery, err)
			}
		} else if err == nil {
			t.Fatalf("%d: want a retry", tc.status)
		}
	}
}
