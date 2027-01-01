package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/auth"
	"github.com/useopendesk/opendesk/internal/crypto"
	"github.com/useopendesk/opendesk/internal/deps"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/ids"
	"github.com/useopendesk/opendesk/internal/plan"
	"github.com/useopendesk/opendesk/internal/storage"
)

const deskAddr = "agent@acme.test"

// oldMail is an email in one of the mailbox's folders.
type oldMail struct {
	from, to, subject, id string
	refs                  []string
	at                    time.Time
	body                  string
	headers               []string
}

func (o oldMail) raw() string {
	var b strings.Builder
	line := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	to := o.to
	if to == "" {
		to = deskAddr
	}
	line("From", o.from)
	line("To", to)
	line("Subject", o.subject)
	if o.id != "" {
		line("Message-ID", o.id)
	}
	if len(o.refs) > 0 {
		line("In-Reply-To", o.refs[len(o.refs)-1])
		line("References", strings.Join(o.refs, " "))
	}
	line("Date", o.at.Format(time.RFC1123Z))
	for _, h := range o.headers {
		b.WriteString(h + "\r\n")
	}
	body := o.body
	if body == "" {
		body = "Hello from " + o.subject
	}
	if !strings.Contains(strings.Join(o.headers, "\n"), "Content-Type") {
		line("Content-Type", "text/plain; charset=utf-8")
	}
	return b.String() + "\r\n" + body + "\r\n"
}

func mid(name string) string { return "<" + name + "-" + crypto.RandomString(8) + "@old.test>" }

// daysAgo is a whole second, as a Date header says it.
func daysAgo(n int) time.Time {
	return time.Now().UTC().Add(-time.Duration(n) * 24 * time.Hour).Truncate(time.Second)
}

func (o oldMail) put(t *testing.T, u *imapmemserver.User, folder string) oldMail {
	t.Helper()
	appendTo(t, u, folder, o.raw(), o.at)
	return o
}

// historyBox is an IMAP mailbox with a Sent folder whose live sync has read its inbox.
func historyBox(t *testing.T, w *world, mutate func(*mailboxRow), folders ...string) (*imapmemserver.User, *mailboxRow) {
	t.Helper()
	u, port := imapServer(t, w)
	for _, f := range []string{"Sent", "Billing"} {
		if err := u.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	m := w.mailbox(InboundIMAP, OutboundSystem, func(m *mailboxRow, c *credentials) {
		m.Email = deskAddr
		m.Config = MailboxConfig{IMAPHost: "127.0.0.1", IMAPPort: port, IMAPTLS: TLSImplicit, IMAPUsername: deskAddr}
		c.Password = "imap-pass-1"
		if mutate != nil {
			mutate(m)
		}
	})
	if folders != nil {
		mustExec(t, w.d, `UPDATE mailboxes SET imap_folders = $2 WHERE id = $1`, m.ID, folders)
		m.IMAPFolders = folders
	}
	return u, m
}

func (w *world) live(m *mailboxRow) {
	w.t.Helper()
	if err := w.s.syncMailbox(w.ctx, m.ID); err != nil {
		w.t.Fatal(err)
	}
	w.processAll(m)
}

func (w *world) startHistory(m *mailboxRow, body map[string]any) MailboxHistoryState {
	w.t.Helper()
	var st MailboxHistoryState
	if code := doJSON(w.t, http.MethodPut, w.api(w.admin).URL+"/v1/mailboxes/"+m.ID.String()+"/history", body, &st); code != http.StatusOK {
		w.t.Fatalf("start: %d", code)
	}
	return st
}

func (w *world) history(m *mailboxRow) *historyRow {
	w.t.Helper()
	h, err := loadMailboxHistory(w.ctx, w.d.DB.Pool, w.wid, m.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	return h
}

// runHistory runs the import until it ends or waits.
func (w *world) runHistory(m *mailboxRow) *historyRow {
	w.t.Helper()
	for range 20 {
		if err := w.s.runHistory(w.ctx, m.ID); err != nil {
			w.t.Fatal(err)
		}
		if h := w.history(m); h == nil || h.Status != HistoryRunning && h.Status != HistoryUndoing {
			return h
		}
	}
	w.t.Fatalf("the import did not end: %+v", w.history(m))
	return nil
}

func (w *world) bringAll(m *mailboxRow) *historyRow {
	w.t.Helper()
	w.startHistory(m, map[string]any{})
	h := w.runHistory(m)
	if h.Status != HistoryDone {
		w.t.Fatalf("import ended %s: %q", h.Status, h.LastError)
	}
	return h
}

// ticketWith is the ticket that holds an email.
func (w *world) ticketWith(id string) uuid.UUID {
	w.t.Helper()
	var t uuid.UUID
	if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT ticket_id FROM messages WHERE workspace_id = $1 AND email_message_id = $2`, w.wid, id).Scan(&t); err != nil {
		w.t.Fatalf("no message %s: %v", id, err)
	}
	return t
}

func (w *world) tickets() int {
	return w.count(`SELECT count(*) FROM tickets WHERE workspace_id = $1`, w.wid)
}

func (w *world) messages() int {
	return w.count(`SELECT count(*) FROM messages WHERE workspace_id = $1`, w.wid)
}

// TestHistoryConversation: an old conversation, the team's answer in the Sent folder included,
// becomes one closed ticket that reads as it was, and nobody hears about it.
func TestHistoryConversation(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, func(m *mailboxRow) {
		m.AutoReplyEnabled, m.AutoReplyHTML, m.AutoReplySubject = true, "<p>We got it</p>", "Thanks"
		m.AIAnswers = true
	})
	mustExec(t, w.d, `INSERT INTO sla_policies (workspace_id, name, first_response_minutes, resolution_minutes) VALUES ($1, 'All', 5, 10)`, w.wid)
	mustExec(t, w.d, `INSERT INTO webhooks (workspace_id, url, secret_enc, events) VALUES ($1, 'https://hooks.acme.test', '\x00', '{*}')`, w.wid)
	who := customer()
	first := oldMail{from: "Carla Old <" + who + ">", subject: "Broken lamp", id: mid("a"), at: daysAgo(200),
		headers: []string{"X-Old-Header: kept", "Content-Type: multipart/mixed; boundary=b1"},
		body: "--b1\r\nContent-Type: text/html\r\n\r\n<p onclick=\"x()\">My lamp broke<script>alert(1)</script></p>\r\n--b1\r\nContent-Type: text/plain\r\n" +
			"Content-Disposition: attachment; filename=lamp.txt\r\n\r\nserial 42\r\n--b1--"}.put(t, u, "INBOX")
	answer := oldMail{from: "Acme Support <" + deskAddr + ">", to: who, subject: "Re: Broken lamp", id: mid("b"), refs: []string{first.id}, at: daysAgo(199),
		body: "We send a new one"}.put(t, u, "Sent")
	thanks := oldMail{from: who, subject: "Re: Broken lamp", id: mid("c"), refs: []string{first.id, answer.id}, at: daysAgo(198), body: "Thank you"}.put(t, u, "INBOX")
	oldMail{from: deskAddr, to: "supplier@parts.test", subject: "Order", id: mid("d"), at: daysAgo(100)}.put(t, u, "Sent")
	w.live(m)
	if n := w.tickets(); n != 0 {
		t.Fatalf("the live sync took %d old tickets in", n)
	}
	jobsBefore := w.count(`SELECT count(*) FROM river_job WHERE kind <> 'email.mailbox_history' AND args->>'workspace_id' = $1`, w.wid.String())

	h := w.bringAll(m)
	if h.Conversations != 1 || h.Imported != 3 || h.Total != 4 || h.Skipped != 1 || h.Read != 4 || h.sent != "Sent" {
		t.Fatalf("counts %+v", h.MailboxHistory)
	}
	tk := w.ticket(w.ticketWith(first.id))
	if w.ticketWith(answer.id) != tk.ID || w.ticketWith(thanks.id) != tk.ID || w.tickets() != 1 {
		t.Fatal("the conversation is not one ticket")
	}
	if tk.Status != domain.StatusClosed || tk.Subject != "Broken lamp" || !tk.CreatedAt.Equal(first.at) || !tk.UpdatedAt.Equal(thanks.at) ||
		!tk.LastMessageAt.Equal(thanks.at) || tk.LastMessagePreview != "Thank you" || tk.UnansweredCount != 0 ||
		tk.WaitingSince != nil || tk.FirstRespondedAt == nil || !tk.FirstRespondedAt.Equal(answer.at) || tk.Contact == nil || *tk.Contact.Email != who {
		t.Fatalf("ticket %+v", tk)
	}
	rows, err := w.d.DB.Pool.Query(w.ctx, `SELECT direction, author_type, from_email, from_name, to_emails, created_at, body_html, delivery_status FROM messages WHERE ticket_id = $1 ORDER BY created_at`, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		dir, by, from, name string
		to                  []string
		at                  time.Time
		html, delivery      string
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (l line, err error) {
		return l, r.Scan(&l.dir, &l.by, &l.from, &l.name, &l.to, &l.at, &l.html, &l.delivery)
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("messages %v %v", got, err)
	}
	if got[0].dir != "inbound" || got[0].from != who || got[0].name != "Carla Old" || !got[0].at.Equal(first.at) || got[0].to[0] != deskAddr ||
		strings.Contains(got[0].html, "script") || strings.Contains(got[0].html, "onclick") || !strings.Contains(got[0].html, "My lamp broke") {
		t.Fatalf("first message %+v", got[0])
	}
	if got[1].dir != "outbound" || got[1].by != "user" || got[1].from != deskAddr || got[1].name != "Acme Support" || got[1].to[0] != who ||
		!got[1].at.Equal(answer.at) || got[1].delivery != "none" {
		t.Fatalf("the team's answer %+v", got[1])
	}
	if n := w.count(`SELECT count(*) FROM attachments a JOIN messages m ON m.id = a.message_id WHERE m.ticket_id = $1 AND a.filename = 'lamp.txt' AND a.imported`, tk.ID); n != 1 {
		t.Fatalf("%d attachments", n)
	}
	// The original is kept, headers and all.
	var key string
	if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT i.raw_storage_key FROM messages m JOIN inbound_emails i ON i.id = m.inbound_email_id WHERE m.email_message_id = $1`, first.id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if raw, err := w.s.readObject(w.ctx, key, maxRawBytes); err != nil || !bytes.Contains(raw, []byte("X-Old-Header: kept")) {
		t.Fatalf("original %q %v", raw, err)
	}

	// Silence: no event but the import's own, to admins alone; nothing queued, sent or noted.
	if n := w.count(`SELECT count(*) FROM events WHERE workspace_id = $1 AND (type LIKE 'ticket.%' OR type LIKE 'message.%' OR type LIKE 'contact.%' OR type LIKE 'notification.%')`, w.wid); n != 0 {
		t.Fatalf("%d events about imported mail", n)
	}
	if w.eventCount("mailbox_history.updated") == 0 || w.count(`SELECT count(*) FROM events WHERE workspace_id = $1 AND type = 'mailbox_history.updated' AND user_ids IS DISTINCT FROM ARRAY[$2::uuid]`, w.wid, w.uid) != 0 {
		t.Fatal("progress is not told to the admins alone")
	}
	if n := w.count(`SELECT count(*) FROM river_job WHERE kind <> 'email.mailbox_history' AND args->>'workspace_id' = $1`, w.wid.String()); n != jobsBefore {
		t.Fatalf("the import queued %d jobs", n-jobsBefore)
	}
	for _, table := range []string{"notifications", "activities", "webhook_deliveries"} {
		if n := w.count(`SELECT count(*) FROM `+table+` WHERE workspace_id = $1`, w.wid); n != 0 {
			t.Fatalf("%d %s", n, table)
		}
	}
	if n := w.count(`SELECT count(*) FROM tickets WHERE workspace_id = $1 AND sla_policy_id IS NOT NULL`, w.wid); n != 0 {
		t.Fatal("an imported ticket has an SLA")
	}
	// Nothing changed at the mail server.
	for folder, want := range map[string]uint32{"INBOX": 2, "Sent": 2} {
		st, err := u.Status(folder, &imap.StatusOptions{NumMessages: true, NumUnseen: true})
		if err != nil || *st.NumMessages != want || *st.NumUnseen != want {
			t.Fatalf("%s: %d messages, %d unread, %v", folder, *st.NumMessages, *st.NumUnseen, err)
		}
	}
}

// TestHistoryLiveReply: when the customer answers an imported conversation, their live mail
// follows the rules for a closed ticket: a follow-up that is linked to it.
func TestHistoryLiveReply(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	who := customer()
	old := oldMail{from: who, subject: "Invoice", id: mid("a"), at: daysAgo(60)}.put(t, u, "INBOX")
	w.live(m)
	w.bringAll(m)
	oldTicket := w.ticketWith(old.id)
	reply := oldMail{from: who, subject: "Re: Invoice", id: mid("b"), refs: []string{old.id}, at: time.Now()}.put(t, u, "INBOX")
	w.live(m)
	var prev string
	if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT custom->>'previous_ticket_id' FROM tickets WHERE id = $1 AND status = 'open'`, w.ticketWith(reply.id)).Scan(&prev); err != nil {
		t.Fatal(err)
	}
	if prev != oldTicket.String() {
		t.Fatalf("follow-up of %s, want %s", prev, oldTicket)
	}
}

// TestHistoryWithLive: whichever takes an email in first, it is stored once; and older mail of
// a conversation that goes on now joins its ticket without touching how that stands.
func TestHistoryWithLive(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	who := customer()
	old := oldMail{from: who, subject: "Order 7", id: mid("a"), at: daysAgo(40)}.put(t, u, "INBOX")
	reply := oldMail{from: deskAddr, to: who, subject: "Re: Order 7", id: mid("b"), refs: []string{old.id}, at: daysAgo(39)}.put(t, u, "Sent")
	recent := oldMail{from: who, subject: "Re: Order 7", id: mid("c"), refs: []string{old.id, reply.id}, at: daysAgo(1), body: "Any news?"}.put(t, u, "INBOX")

	// The live sync has not read the inbox yet: the import waits for it, so new mail is never
	// brought in closed.
	w.startHistory(m, map[string]any{})
	if h := w.runHistory(m); h.Status != HistoryWaiting || h.failures != 0 || w.tickets() != 0 {
		t.Fatalf("before the live sync: %+v", h.MailboxHistory)
	}
	w.live(m)
	tid := w.ticketWith(recent.id)
	mustExec(t, w.d, `UPDATE tickets SET updated_at = now() - interval '3 hours' WHERE id = $1`, tid)
	before := w.ticket(tid)
	if before.Status != domain.StatusOpen || before.UnansweredCount != 1 {
		t.Fatalf("live ticket %+v", before)
	}
	mustExec(t, w.d, `UPDATE mailbox_history SET next_run_at = NULL WHERE mailbox_id = $1`, m.ID)
	h := w.runHistory(m)
	if h.Status != HistoryDone || h.Imported != 2 || h.Present != 1 || h.Conversations != 1 {
		t.Fatalf("import %+v", h.MailboxHistory)
	}
	after := w.ticket(tid)
	if w.tickets() != 1 || w.messages() != 3 || w.ticketWith(old.id) != tid || w.ticketWith(reply.id) != tid {
		t.Fatalf("%d tickets, %d messages", w.tickets(), w.messages())
	}
	if after.Status != domain.StatusOpen || after.UnansweredCount != 1 || after.WaitingSince == nil || !after.WaitingSince.Equal(*before.WaitingSince) ||
		after.LastMessagePreview != before.LastMessagePreview || !after.UpdatedAt.Equal(before.UpdatedAt) || after.FirstRespondedAt != nil ||
		!after.CreatedAt.Equal(before.CreatedAt) || after.MessageCount != 3 {
		t.Fatalf("the older mail changed the ticket:\n%+v\n%+v", before, after)
	}

	// The other order: the live sync starts over and reads what the import brought.
	again := oldMail{from: who, subject: "Within the window", id: mid("d"), at: daysAgo(20)}
	appendTo(t, u, "INBOX", again.raw(), daysAgo(2)) // it reached the server two days ago
	mustExec(t, w.d, `UPDATE mailboxes SET imap_last_uid = imap_last_uid + 1 WHERE id = $1`, m.ID)
	if h := w.bringAll(m); h.Imported != 3 || w.ticket(w.ticketWith(again.id)).Status != domain.StatusClosed {
		t.Fatalf("import %+v", h.MailboxHistory)
	}
	mustExec(t, w.d, `UPDATE mailboxes SET imap_uid_validity = 0, imap_last_uid = 0 WHERE id = $1`, m.ID)
	w.live(m)
	if w.messages() != 4 || w.tickets() != 2 {
		t.Fatalf("after reading again: %d messages, %d tickets", w.messages(), w.tickets())
	}
}

// TestHistoryRace: an email the live sync stores while the import is writing it is kept once.
func TestHistoryRace(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	old := oldMail{from: customer(), subject: "Twice", id: mid("a"), at: daysAgo(40)}.put(t, u, "INBOX")
	w.live(m)
	st := &hookedStorage{Storage: w.d.Storage}
	w.withDeps(func(d *deps.Deps) { d.Storage = st })
	st.onPut = func(key string) {
		if strings.Contains(key, "/inbound/") {
			st.onPut = nil
			if _, dup, err := w.s.ingest(w.ctx, m, []byte(old.raw()), "", nil, viaMailbox); dup || err != nil {
				t.Errorf("live ingest: %v %v", dup, err)
			}
		}
	}
	h := w.bringAll(m)
	w.processAll(m)
	if h.Present != 1 || h.Imported != 0 || w.messages() != 1 || w.inboundCount(m) != 1 {
		t.Fatalf("%+v, %d messages, %d inbound", h.MailboxHistory, w.messages(), w.inboundCount(m))
	}
}

// hookedStorage calls back before an object is stored.
type hookedStorage struct {
	storage.Storage
	onPut func(key string)
	fail  func(key string) error
}

func (s *hookedStorage) Put(ctx context.Context, key string, r io.Reader, size int64, ct string) error {
	if s.onPut != nil {
		s.onPut(key)
	}
	if s.fail != nil {
		if err := s.fail(key); err != nil {
			return err
		}
	}
	return s.Storage.Put(ctx, key, r, size, ct)
}

// TestHistoryResume: an import cut off in the middle goes on where it stopped, keeps what it
// brought and brings nothing twice; a run that died without a word is taken up once its hold
// on the import ends.
func TestHistoryResume(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	for i := range 7 {
		oldMail{from: customer(), subject: fmt.Sprintf("Mail %d", i), id: mid("a"), at: daysAgo(100 - i)}.put(t, u, "INBOX")
	}
	w.live(m)
	st := &hookedStorage{Storage: w.d.Storage}
	w.withDeps(func(d *deps.Deps) { d.Storage = st })
	w.startHistory(m, map[string]any{})
	ctx, cancel := context.WithCancel(w.ctx)
	puts := 0
	st.onPut = func(string) {
		if puts++; puts == 4 {
			cancel() // the worker stops while the fourth email is being written
		}
	}
	_ = w.s.runHistory(ctx, m.ID)
	st.onPut = nil
	if h := w.history(m); h.Status != HistoryRunning || h.Imported != 3 || h.failures != 0 || w.tickets() != 3 || h.Total != 7 {
		t.Fatalf("cut off: %+v, %d tickets", h.MailboxHistory, w.tickets())
	}
	// Newest first.
	if n := w.count(`SELECT count(*) FROM tickets WHERE workspace_id = $1 AND subject IN ('Mail 6', 'Mail 5', 'Mail 4')`, w.wid); n != 3 {
		t.Fatalf("%d of the newest three came first", n)
	}

	// A run that died holds the import until its lease ends.
	dead, err := w.s.claimHistory(w.ctx, m.ID)
	if err != nil || dead == nil {
		t.Fatalf("claim %v %v", dead, err)
	}
	if err := w.s.runHistory(w.ctx, m.ID); err != nil || w.tickets() != 3 {
		t.Fatalf("two runs at once: %d tickets, %v", w.tickets(), err)
	}
	mustExec(t, w.d, `UPDATE mailbox_history SET lease_until = now() - interval '1 second' WHERE mailbox_id = $1`, m.ID)
	mustExec(t, w.d, `DELETE FROM river_job WHERE kind = 'email.mailbox_history' AND args->>'mailbox_id' = $1`, m.ID.String())
	for range 2 {
		if err := w.s.enqueueHistory(w.ctx); err != nil || w.jobCount("email.mailbox_history", "mailbox_id", m.ID.String()) != 1 {
			t.Fatalf("the dead run was not queued once: %v", err)
		}
	}
	if h := w.runHistory(m); h.Status != HistoryDone || h.Imported != 7 || h.Present != 0 || w.tickets() != 7 || w.messages() != 7 {
		t.Fatalf("resumed: %+v, %d tickets", h.MailboxHistory, w.tickets())
	}
	// The dead run wakes up: it writes nothing any more.
	if err := w.d.DB.Tx(w.ctx, func(tx pgx.Tx) error { return dead.hold(w.ctx, tx) }); !errors.Is(err, errHistoryStopped) {
		t.Fatalf("a run that lost the import: %v", err)
	}
}

// TestHistoryPauseResumeStop: pausing and stopping take effect in the middle of a run, and
// what was being written then is not kept.
func TestHistoryPauseResumeStop(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	for i := range 6 {
		oldMail{from: customer(), subject: fmt.Sprintf("Mail %d", i), id: mid("a"), at: daysAgo(100 - i)}.put(t, u, "INBOX")
	}
	w.live(m)
	st := &hookedStorage{Storage: w.d.Storage}
	w.withDeps(func(d *deps.Deps) { d.Storage = st })
	srv := w.api(w.admin)
	path := srv.URL + "/v1/mailboxes/" + m.ID.String() + "/history"
	during := func(at int, method string, body any) {
		puts := 0
		st.onPut = func(string) {
			if puts++; puts == at {
				if code := doJSON(t, method, path, body, nil); code != http.StatusOK {
					t.Errorf("%s %v: %d", method, body, code)
				}
			}
		}
	}
	w.startHistory(m, map[string]any{})
	during(3, http.MethodPatch, map[string]any{"paused": true})
	h := w.runHistory(m)
	if h.Status != HistoryPaused || h.Imported != 2 || w.tickets() != 2 {
		t.Fatalf("paused: %+v", h.MailboxHistory)
	}
	if err := w.s.runHistory(w.ctx, m.ID); err != nil || w.tickets() != 2 {
		t.Fatal("a paused import went on")
	}
	st.onPut = nil
	if code := doJSON(t, http.MethodPatch, path, map[string]any{"paused": false}, nil); code != http.StatusOK {
		t.Fatal(code)
	}
	during(2, http.MethodDelete, nil)
	h = w.runHistory(m)
	if h.Status != HistoryCanceled || h.Imported != 3 || h.FinishedAt == nil {
		t.Fatalf("stopped: %+v", h.MailboxHistory)
	}
	st.onPut = nil
	if code := doJSON(t, http.MethodPatch, path, map[string]any{"paused": false}, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("resuming a stopped import: %d", code)
	}
	// Started again, it brings the rest.
	if h := w.bringAll(m); h.Imported != 6 || w.tickets() != 6 {
		t.Fatalf("again: %+v", h.MailboxHistory)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE workspace_id = $1 AND action = 'mailbox.history_import'`, w.wid); n != 5 {
		t.Fatalf("%d audit entries", n)
	}
}

// TestHistoryFurtherBack: a later start with an earlier date goes on from there, onto the same
// tickets, and brings nothing twice.
func TestHistoryFurtherBack(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	who := customer()
	first := oldMail{from: who, subject: "Long story", id: mid("a"), at: daysAgo(150)}.put(t, u, "INBOX")
	answer := oldMail{from: deskAddr, to: who, subject: "Re: Long story", id: mid("b"), refs: []string{first.id}, at: daysAgo(80)}.put(t, u, "Sent")
	last := oldMail{from: who, subject: "Re: Long story", id: mid("c"), refs: []string{first.id, answer.id}, at: daysAgo(20)}.put(t, u, "INBOX")
	lonely := oldMail{from: "other-" + who, subject: "Long ago", id: mid("d"), at: daysAgo(100)}.put(t, u, "INBOX")
	reply := oldMail{from: deskAddr, to: "other-" + who, subject: "Re: Long ago", id: mid("e"), refs: []string{lonely.id}, at: daysAgo(50)}.put(t, u, "Sent")
	w.live(m)

	w.startHistory(m, map[string]any{"since": daysAgo(90)})
	h := w.runHistory(m)
	if h.Status != HistoryDone || h.Imported != 2 || h.Skipped != 1 || h.Total != 3 {
		t.Fatalf("90 days: %+v", h.MailboxHistory)
	}
	tid := w.ticketWith(last.id)
	if tk := w.ticket(tid); !tk.CreatedAt.Equal(answer.at) {
		t.Fatalf("created %s", tk.CreatedAt)
	}
	h = w.bringAll(m)
	if h.Imported != 5 || h.Skipped != 0 || h.Total != 5 || h.Conversations != 2 || w.messages() != 5 {
		t.Fatalf("everything: %+v", h.MailboxHistory)
	}
	tk := w.ticket(tid)
	if w.ticketWith(first.id) != tid || !tk.CreatedAt.Equal(first.at) || !tk.FirstRespondedAt.Equal(answer.at) || tk.MessageCount != 3 {
		t.Fatalf("ticket %+v", tk)
	}
	// Our answer was already listed without the email it answers; now it has its conversation.
	if w.ticketWith(reply.id) != w.ticketWith(lonely.id) {
		t.Fatal("the answer did not join its conversation")
	}
}

// TestHistoryUIDValidity: a folder whose message numbers change is listed again, before or
// after it was brought over, and its mail keeps what became of it.
func TestHistoryUIDValidity(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil, "INBOX", "Billing")
	var mails []oldMail
	for i := range 4 {
		mails = append(mails, oldMail{from: customer(), subject: fmt.Sprintf("Bill %d", i), id: mid("a"), at: daysAgo(100 - i)}.put(t, u, "Billing"))
	}
	w.live(m)
	renumber := func(keep []oldMail) {
		if err := u.Delete("Billing"); err != nil {
			t.Fatal(err)
		}
		if err := u.Create("Billing", nil); err != nil {
			t.Fatal(err)
		}
		for i := len(keep) - 1; i >= 0; i-- {
			keep[i].put(t, u, "Billing")
		}
		w.live(m)
	}
	st := &hookedStorage{Storage: w.d.Storage}
	w.withDeps(func(d *deps.Deps) { d.Storage = st })
	w.startHistory(m, map[string]any{})
	ctx, cancel := context.WithCancel(w.ctx)
	st.onPut = func(string) { cancel() }
	_ = w.s.runHistory(ctx, m.ID)
	st.onPut = nil
	if h := w.history(m); h.Total != 4 || h.Imported != 0 || h.Phase != historyImporting {
		t.Fatalf("listed: %+v", h.MailboxHistory)
	}
	renumber(mails[1:]) // and the oldest one was deleted there
	if h := w.runHistory(m); h.Status != HistoryDone || h.Imported != 3 || h.Total != 3 || h.Skipped != 0 || w.tickets() != 3 {
		t.Fatalf("after the change: %+v", h.MailboxHistory)
	}
	renumber(mails)
	if h := w.bringAll(m); h.Imported != 4 || h.Total != 4 || h.Present != 0 || w.tickets() != 4 || w.messages() != 4 {
		t.Fatalf("brought again: %+v, %d tickets", h.MailboxHistory, w.tickets())
	}
}

// TestHistoryFolders: an import covers the folders it was asked for, leaves out one the
// server will not open and says which, and fails only when none opens.
func TestHistoryFolders(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil, "INBOX", "Billing", "Gone")
	oldMail{from: customer(), subject: "Inbox", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	oldMail{from: customer(), subject: "Bill", id: mid("b"), at: daysAgo(30)}.put(t, u, "Billing")
	w.live(m)
	srv := w.api(w.admin)
	path := srv.URL + "/v1/mailboxes/" + m.ID.String() + "/history"
	if code := doJSON(t, http.MethodPut, path, map[string]any{"folders": []string{"Private"}}, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("a folder the mailbox does not read: %d", code)
	}
	w.startHistory(m, map[string]any{"folders": []string{"Gone"}})
	if h := w.runHistory(m); h.Status != HistoryFailed || !strings.Contains(h.LastError, "Gone") {
		t.Fatalf("only a missing folder: %+v", h.MailboxHistory)
	}
	w.startHistory(m, map[string]any{"folders": []string{"Gone", "Billing"}})
	h := w.runHistory(m)
	if h.Status != HistoryDone || h.Imported != 1 || !slices.Equal(h.SkippedFolders, []string{"Gone"}) || !slices.Equal(h.Folders, []string{"Billing", "Gone"}) {
		t.Fatalf("some folders: %+v", h.MailboxHistory)
	}
	if h := w.bringAll(m); h.Imported != 2 || w.tickets() != 2 {
		t.Fatalf("all folders: %+v", h.MailboxHistory)
	}
}

// TestHistoryNoSentFolder: without a Sent folder the import still brings what was received,
// and says it found none.
func TestHistoryNoSentFolder(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	if err := u.Delete("Sent"); err != nil {
		t.Fatal(err)
	}
	oldMail{from: customer(), subject: "Hi", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	w.live(m)
	if h := w.bringAll(m); h.Imported != 1 || h.SentFolder != nil {
		t.Fatalf("%+v", h.MailboxHistory)
	}
}

// TestHistoryNoise: the rules of live mail decide what is brought over.
func TestHistoryNoise(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	blocked := customer()
	mustExec(t, w.d, `INSERT INTO contacts (workspace_id, email, name, blocked) VALUES ($1, $2, 'Blocked', true)`, w.wid, blocked)
	at := daysAgo(30)
	oldMail{from: "news@shop.test", subject: "Sale", id: mid("a"), at: at, headers: []string{"Precedence: bulk"}}.put(t, u, "INBOX")
	oldMail{from: customer(), subject: "Away", id: mid("b"), at: at, headers: []string{"Auto-Submitted: auto-replied"}}.put(t, u, "INBOX")
	oldMail{from: "mailer-daemon@old.test", subject: "Undelivered", id: mid("c"), at: at}.put(t, u, "INBOX")
	oldMail{from: blocked, subject: "Blocked", id: mid("d"), at: at}.put(t, u, "INBOX")
	oldMail{from: deskAddr, to: customer(), subject: "Away", id: mid("e"), at: at, headers: []string{"Auto-Submitted: auto-replied"}}.put(t, u, "Sent")
	oldMail{from: "me@personal.test", to: customer(), subject: "Personal", id: mid("f"), at: at}.put(t, u, "Sent")
	good := oldMail{from: customer(), subject: "Question", at: at}.put(t, u, "INBOX") // without a Message-ID
	w.live(m)
	h := w.bringAll(m)
	if h.Imported != 1 || h.Skipped != 6 || w.tickets() != 1 {
		t.Fatalf("%+v", h.MailboxHistory)
	}
	if n := w.count(`SELECT count(*) FROM contacts WHERE workspace_id = $1 AND email = $2`, w.wid, good.from); n != 1 {
		t.Fatal("the customer is missing")
	}
	if h := w.bringAll(m); h.Imported != 1 || w.tickets() != 1 {
		t.Fatalf("again: %+v", h.MailboxHistory)
	}
}

// TestHistoryMailing: everyone who answered a mailing the team sent from its own mail program
// has a conversation of their own; nobody ends up on somebody else's ticket.
func TestHistoryMailing(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	mailing := oldMail{from: deskAddr, to: deskAddr, subject: "We are moving", id: mid("m"), at: daysAgo(50)}.put(t, u, "Sent")
	a, b := customer(), customer()
	fromA := oldMail{from: a, subject: "Re: We are moving", id: mid("a"), refs: []string{mailing.id}, at: daysAgo(49)}.put(t, u, "INBOX")
	fromB := oldMail{from: b, subject: "Re: We are moving", id: mid("b"), refs: []string{mailing.id}, at: daysAgo(48)}.put(t, u, "INBOX")
	toA := oldMail{from: deskAddr, to: a, subject: "Re: We are moving", id: mid("c"), refs: []string{mailing.id, fromA.id}, at: daysAgo(47)}.put(t, u, "Sent")
	w.live(m)
	w.bringAll(m)
	if w.ticketWith(fromA.id) == w.ticketWith(fromB.id) {
		t.Fatal("two customers share a ticket")
	}
	if w.ticketWith(toA.id) != w.ticketWith(fromA.id) || w.tickets() != 2 {
		t.Fatalf("the answer to one of them is elsewhere; %d tickets", w.tickets())
	}
}

// TestHistoryGroupCopy: what one of the mailbox's own groups passed on under its name was
// written to the team, and the copy sent straight to the mailbox is the same email.
func TestHistoryGroupCopy(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, func(m *mailboxRow) { m.Aliases = []string{"info@acme.test"} })
	writer, id, at := customer(), mid("g"), daysAgo(30)
	group := oldMail{from: "'Dee' via info <info@acme.test>", to: "info@acme.test", subject: "Hi", id: id, at: at,
		headers: []string{"Cc: friend@customer.test", "Precedence: list", "List-ID: <info.acme.test>", "X-Original-Sender: " + writer}}.put(t, u, "INBOX")
	w.live(m)
	if h := w.bringAll(m); h.Imported != 1 {
		t.Fatalf("%+v", h.MailboxHistory)
	}
	if n := w.count(`SELECT count(*) FROM messages WHERE workspace_id = $1 AND email_message_id = $2 AND direction = 'inbound'`, w.wid, group.id); n != 1 {
		t.Fatal("the group's copy reads as the team's own email")
	}

	// A server whose checks are believed: the group's copy names its writer, and is the same
	// email as the one the writer's mail program delivered here as well.
	w2 := newWorld(t)
	w2.withDeps(func(d *deps.Deps) { d.Cfg.InboundAuthservIDs = []string{"mx.in.test"} })
	u2, m2 := historyBox(t, w2, func(m *mailboxRow) { m.Aliases = []string{"info@acme.test"} })
	direct := oldMail{from: writer, to: "info@acme.test", subject: "Hi", id: id, at: at}.put(t, u2, "INBOX")
	group.headers = append(group.headers, "Authentication-Results: mx.in.test; dmarc=pass header.from=acme.test")
	group.body = direct.subject + " with a footer"
	group.put(t, u2, "INBOX")
	w2.live(m2)
	if h := w2.bringAll(m2); h.Imported != 1 || h.Present != 1 || w2.messages() != 1 {
		t.Fatalf("both copies: %+v", h.MailboxHistory)
	}
	if n := w2.count(`SELECT count(*) FROM contacts WHERE workspace_id = $1 AND email = $2`, w2.wid, writer); n != 1 {
		t.Fatal("the writer is not the customer")
	}
}

func TestConversationOf(t *testing.T) {
	own := func(a string) bool { return a == "desk" }
	in := func(id int64, name, from string, refs ...string) *historyMail {
		return &historyMail{ID: id, EmailID: name, From: from, To: []string{"desk"}, Refs: refs, Dated: time.Unix(id, 0)}
	}
	out := func(id int64, name string, to []string, refs ...string) *historyMail {
		return &historyMail{ID: id, EmailID: name, From: "desk", To: to, Refs: refs, Sent: true, Dated: time.Unix(id, 0)}
	}
	for name, c := range map[string]struct {
		all  []*historyMail
		of   int64
		want []int64
	}{
		"an exchange":                            {[]*historyMail{in(1, "a", "x"), out(2, "b", []string{"x"}, "a"), in(3, "c", "x", "a", "b")}, 3, []int64{1, 2, 3}},
		"a colleague answers":                    {[]*historyMail{in(1, "a", "x"), in(2, "b", "y", "a")}, 2, []int64{1, 2}},
		"one answer to a mailing":                {[]*historyMail{out(1, "m", []string{"desk"}), in(2, "b", "x", "m")}, 2, []int64{1, 2}},
		"two answers to a mailing":               {[]*historyMail{out(1, "m", []string{"desk"}), in(2, "b", "x", "m"), in(3, "c", "y", "m")}, 2, []int64{2}},
		"two people it was written to":           {[]*historyMail{out(1, "m", []string{"x", "y"}), in(2, "b", "x", "m"), in(3, "c", "y", "m")}, 2, []int64{1, 2, 3}},
		"two answers to an email that is gone":   {[]*historyMail{in(2, "b", "x", "gone"), in(3, "c", "y", "gone")}, 2, []int64{2}},
		"one person's answers to one gone":       {[]*historyMail{in(2, "b", "x", "gone"), in(3, "c", "x", "gone")}, 2, []int64{2, 3}},
		"our answer to an email that is gone":    {[]*historyMail{out(2, "b", []string{"x"}, "gone"), in(3, "c", "x", "gone")}, 3, []int64{2, 3}},
		"one email in two folders":               {[]*historyMail{in(1, "a", "x"), {ID: 2, EmailID: "a", From: "x", Dated: time.Unix(1, 0)}}, 1, []int64{1, 2}},
		"emails without a Message-ID stay apart": {[]*historyMail{in(1, "", "x"), in(2, "", "x")}, 1, []int64{1}},
	} {
		i := slices.IndexFunc(c.all, func(h *historyMail) bool { return h.ID == c.of })
		var got []int64
		for _, h := range conversationOf(c.all[i], c.all, own) {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// TestHistoryPrivateTeam: mail for a private team opens tickets of that team, and never lands
// on a ticket other people read.
func TestHistoryPrivateTeam(t *testing.T) {
	w := newWorld(t)
	team := ids.New()
	mustExec(t, w.d, `INSERT INTO teams (id, workspace_id, name, private) VALUES ($1, $2, 'Legal', true)`, team, w.wid)
	u, m := historyBox(t, w, func(m *mailboxRow) { m.TeamID = &team })
	who := customer()
	old := oldMail{from: who, subject: "Case", id: mid("a"), at: daysAgo(40)}.put(t, u, "INBOX")
	recent := oldMail{from: who, subject: "Re: Case", id: mid("b"), refs: []string{old.id}, at: daysAgo(1)}.put(t, u, "INBOX")
	w.live(m)
	// Somebody moved the recent one out of the private team.
	mustExec(t, w.d, `UPDATE tickets SET team_id = NULL WHERE id = $1`, w.ticketWith(recent.id))
	w.bringAll(m)
	tk := w.ticket(w.ticketWith(old.id))
	if tk.ID == w.ticketWith(recent.id) || tk.TeamID == nil || *tk.TeamID != team {
		t.Fatalf("ticket %+v", tk)
	}
}

// TestHistoryAccess: only the workspace's admins see or change an import, and a mailbox that
// receives by forwarding has none.
func TestHistoryAccess(t *testing.T) {
	w, other := newWorld(t), newWorld(t)
	u, m := historyBox(t, w, nil)
	oldMail{from: customer(), subject: "Hi", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	w.live(m)
	agent := *w.admin
	agent.Role = auth.RoleAgent
	key := *w.admin
	key.Kind, key.Scopes = auth.KindAPIKey, []string{auth.ScopeTicketsWrite}
	try := func(w *world, p *auth.Principal, id uuid.UUID) []int {
		base := w.api(p).URL + "/v1/mailboxes/" + id.String() + "/history"
		return []int{doJSON(t, http.MethodGet, base, nil, nil), doJSON(t, http.MethodPut, base, map[string]any{}, nil),
			doJSON(t, http.MethodPatch, base, map[string]any{"paused": true}, nil), doJSON(t, http.MethodDelete, base, nil, nil),
			doJSON(t, http.MethodPost, base+"/undo", nil, nil)}
	}
	for name, c := range map[string]struct {
		got  []int
		want int
	}{"an agent": {try(w, &agent, m.ID), 403}, "a key without the scope": {try(w, &key, m.ID), 403}, "another workspace": {try(other, other.admin, m.ID), 404}} {
		if slices.ContainsFunc(c.got, func(code int) bool { return code != c.want }) {
			t.Errorf("%s: %v, want %d", name, c.got, c.want)
		}
	}
	if w.history(m) != nil {
		t.Fatal("somebody started it")
	}
	srv := w.api(w.admin)
	if code := doJSON(t, http.MethodPut, srv.URL+"/v1/mailboxes/"+m.ID.String()+"/history", map[string]any{"since": time.Now().Add(time.Hour)}, nil); code != 422 {
		t.Fatalf("a date to come: %d", code)
	}
	fwd := w.mailbox(InboundForwarding, OutboundSystem, nil)
	var st MailboxHistoryState
	if code := doJSON(t, http.MethodGet, srv.URL+"/v1/mailboxes/"+fwd.ID.String()+"/history", nil, &st); code != 200 || st.Available || st.History != nil {
		t.Fatalf("forwarding: %d %+v", code, st)
	}
	if code := doJSON(t, http.MethodPut, srv.URL+"/v1/mailboxes/"+fwd.ID.String()+"/history", map[string]any{}, nil); code != 422 {
		t.Fatalf("forwarding start: %d", code)
	}
	// The same mail in another workspace's mailbox is that workspace's own.
	w.bringAll(m)
	if other.tickets() != 0 || other.messages() != 0 {
		t.Fatal("the other workspace got mail")
	}
}

// TestHistoryEndsWithMailbox: an import ends when its mailbox is removed or moves elsewhere.
func TestHistoryEndsWithMailbox(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	oldMail{from: customer(), subject: "Hi", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	w.live(m)
	srv := w.api(w.admin)
	w.bringAll(m)
	if code := doJSON(t, http.MethodPatch, srv.URL+"/v1/mailboxes/"+m.ID.String(), map[string]any{"name": "Renamed"}, nil); code != 200 || w.history(m) == nil {
		t.Fatalf("renaming ended it: %d", code)
	}
	if code := doJSON(t, http.MethodPatch, srv.URL+"/v1/mailboxes/"+m.ID.String(), map[string]any{"inbound_kind": "forwarding"}, nil); code != 200 {
		t.Fatal(code)
	}
	if w.history(m) != nil || w.count(`SELECT count(*) FROM mailbox_history_messages WHERE mailbox_id = $1`, m.ID) != 0 || w.tickets() != 1 {
		t.Fatal("the import outlived its connection, or took its ticket along")
	}
	m2 := w.mailbox(InboundIMAP, OutboundSystem, func(x *mailboxRow, c *credentials) {
		x.Email, x.Config = "second@acme.test", m.Config
		c.Password = "imap-pass-1"
	})
	w.live(m2)
	w.startHistory(m2, map[string]any{})
	if code := doJSON(t, http.MethodDelete, srv.URL+"/v1/mailboxes/"+m2.ID.String(), nil, nil); code != 204 || w.history(m2) != nil {
		t.Fatalf("removing the mailbox: %d", code)
	}
	if err := w.s.runHistory(w.ctx, m2.ID); err != nil {
		t.Fatal(err)
	}
}

// TestHistoryFailures: an import backs off while the server cannot be reached, gives up on a
// refused sign-in with the server's reason, goes on when it is tried again, and waits quietly
// while its mailbox is off.
func TestHistoryFailures(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	oldMail{from: customer(), subject: "Hi", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	w.live(m)
	sealed, _ := w.s.sealCreds(credentials{Password: "wrong"})
	good := m.CredentialsEnc
	mustExec(t, w.d, `UPDATE mailboxes SET credentials_enc = $2 WHERE id = $1`, m.ID, sealed)
	w.startHistory(m, map[string]any{})
	for i := 1; i <= historyAuthRetries; i++ {
		h := w.runHistory(m)
		if want := map[bool]string{true: HistoryFailed, false: HistoryWaiting}[i == historyAuthRetries]; h.Status != want || !strings.Contains(h.LastError, "refused the login") {
			t.Fatalf("try %d: %s %q", i, h.Status, h.LastError)
		}
		if err := w.s.runHistory(w.ctx, m.ID); err != nil || w.history(m).failures != i {
			t.Fatal("it tried again without waiting")
		}
		mustExec(t, w.d, `UPDATE mailbox_history SET next_run_at = now() WHERE mailbox_id = $1`, m.ID)
	}
	mustExec(t, w.d, `UPDATE mailboxes SET credentials_enc = $2 WHERE id = $1`, m.ID, good)
	srv := w.api(w.admin)
	if code := doJSON(t, http.MethodPatch, srv.URL+"/v1/mailboxes/"+m.ID.String()+"/history", map[string]any{"paused": false}, nil); code != 200 {
		t.Fatal(code)
	}
	mustExec(t, w.d, `UPDATE mailboxes SET status = 'disabled' WHERE id = $1`, m.ID)
	if h := w.runHistory(m); h.Status != HistoryWaiting || h.LastError != "" || h.Imported != 0 {
		t.Fatalf("while the mailbox is off: %+v", h.MailboxHistory)
	}
	mustExec(t, w.d, `UPDATE mailboxes SET status = 'active' WHERE id = $1`, m.ID)
	mustExec(t, w.d, `UPDATE mailbox_history SET next_run_at = NULL WHERE mailbox_id = $1`, m.ID)
	if h := w.runHistory(m); h.Status != HistoryDone || h.Imported != 1 {
		t.Fatalf("after all: %+v", h.MailboxHistory)
	}
}

// TestHistoryPoison: one email that cannot be stored does not hold up the rest for ever.
func TestHistoryPoison(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	oldMail{from: customer(), subject: "Good", id: mid("a"), at: daysAgo(30)}.put(t, u, "INBOX")
	oldMail{from: customer(), subject: "Bad", id: mid("b"), at: daysAgo(20)}.put(t, u, "INBOX")
	w.live(m)
	st := &hookedStorage{Storage: w.d.Storage}
	w.withDeps(func(d *deps.Deps) { d.Storage = st })
	puts := 0
	st.fail = func(string) error {
		if puts++; puts <= historyMailRetries+1 {
			return errors.New("secret-bucket: no such key")
		}
		return nil
	}
	w.startHistory(m, map[string]any{})
	for range historyMailRetries {
		if h := w.runHistory(m); h.Status != HistoryWaiting || strings.Contains(h.LastError, "secret") || h.LastError == "" {
			t.Fatalf("%+v", h.MailboxHistory)
		}
		mustExec(t, w.d, `UPDATE mailbox_history SET next_run_at = NULL WHERE mailbox_id = $1`, m.ID)
	}
	if h := w.runHistory(m); h.Status != HistoryDone || h.Unreadable != 1 || h.Imported != 1 || h.LastError != "" {
		t.Fatalf("%+v", h.MailboxHistory)
	}
}

// TestHistoryTooLarge: an email over the limit of live mail is counted and left at the server.
func TestHistoryTooLarge(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	oldMail{from: customer(), subject: "Huge", id: mid("a"), at: daysAgo(30), body: strings.Repeat("0123456789abcdef\r\n", maxRawBytes/18+1)}.put(t, u, "INBOX")
	oldMail{from: customer(), subject: "Small", id: mid("b"), at: daysAgo(31)}.put(t, u, "INBOX")
	w.live(m)
	if h := w.bringAll(m); h.TooLarge != 1 || h.Imported != 1 || h.Read != 2 || w.tickets() != 1 {
		t.Fatalf("%+v", h.MailboxHistory)
	}
}

// TestHistoryFileLimits: files count towards the plan's import storage; one over a limit is
// left out and the email comes without it.
func TestHistoryFileLimits(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	parts := ""
	for i := range plan.FreeImportFilesPerMessage + 2 {
		parts += fmt.Sprintf("--b1\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=f%d.txt\r\n\r\nfile %d\r\n", i, i)
	}
	big := oldMail{from: customer(), subject: "Files", id: mid("a"), at: daysAgo(30), headers: []string{"X-Kept: yes", "Content-Type: multipart/mixed; boundary=b1"},
		body: "--b1\r\nContent-Type: text/plain\r\n\r\nSee files " + strings.Repeat("x", historyRawMax) + "\r\n" + parts + "--b1--"}.put(t, u, "INBOX")
	w.live(m)
	w.withDeps(func(d *deps.Deps) { d.Plan = &plan.Service{Billing: true} })
	w.s.mailboxIMAP = true
	h := w.bringAll(m)
	if h.Imported != 1 || h.FilesLeftOut != 2 {
		t.Fatalf("%+v", h.MailboxHistory)
	}
	var key string
	if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT i.raw_storage_key FROM messages m JOIN inbound_emails i ON i.id = m.inbound_email_id WHERE m.email_message_id = $1`, big.id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	raw, err := w.s.readObject(w.ctx, key, maxRawBytes)
	if err != nil || len(raw) > historyRawMax || !bytes.Contains(raw, []byte("X-Kept: yes")) {
		t.Fatalf("original of %d bytes, %v", len(raw), err)
	}
}

// TestHistoryUndo: undoing removes the import's tickets, contacts and files, except tickets
// somebody worked on, and takes the older mail off tickets that were there before.
func TestHistoryUndo(t *testing.T) {
	w := newWorld(t)
	u, m := historyBox(t, w, nil)
	att := []string{"Content-Type: multipart/mixed; boundary=b1"}
	body := "--b1\r\nContent-Type: text/plain\r\n\r\nHi\r\n--b1\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nfile\r\n--b1--"
	plain := oldMail{from: customer(), subject: "Plain", id: mid("a"), at: daysAgo(30), headers: att, body: body}.put(t, u, "INBOX")
	worked := oldMail{from: customer(), subject: "Worked on", id: mid("b"), at: daysAgo(31)}.put(t, u, "INBOX")
	answered := oldMail{from: customer(), subject: "Answered", id: mid("c"), at: daysAgo(32)}.put(t, u, "INBOX")
	old := oldMail{from: customer(), subject: "Going on", id: mid("d"), at: daysAgo(33)}.put(t, u, "INBOX")
	recent := oldMail{from: old.from, subject: "Re: Going on", id: mid("e"), refs: []string{old.id}, at: daysAgo(1)}.put(t, u, "INBOX")
	w.live(m)
	srv := w.api(w.admin)
	path := srv.URL + "/v1/mailboxes/" + m.ID.String() + "/history"
	h := w.bringAll(m)
	if h.Imported != 4 || !h.CanUndo {
		t.Fatalf("%+v", h.MailboxHistory)
	}
	before := w.ticket(w.ticketWith(recent.id))
	err := w.d.DB.Tx(w.ctx, func(tx pgx.Tx) error {
		_, err := domain.AddMessage(w.ctx, tx, w.d.Jobs, domain.NewMessage{WorkspaceID: w.wid, TicketID: w.ticketWith(worked.id), Kind: "note", Direction: "outbound",
			AuthorType: "user", AuthorUserID: &w.uid, BodyHTML: "<p>note</p>", BodyText: "note"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	oldMail{from: answered.from, subject: "Re: Answered", id: mid("f"), refs: []string{answered.id}, at: time.Now()}.put(t, u, "INBOX")
	w.live(m)
	var keys []string
	rows, _ := w.d.DB.Pool.Query(w.ctx, `SELECT a.storage_key FROM attachments a JOIN messages m ON m.id = a.message_id WHERE m.ticket_id = $1
		UNION ALL SELECT i.raw_storage_key FROM inbound_emails i JOIN messages m ON m.inbound_email_id = i.id WHERE m.ticket_id = $1`, w.ticketWith(plain.id))
	if keys, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(keys) != 2 {
		t.Fatalf("files %v %v", keys, err)
	}

	if code := doJSON(t, http.MethodPost, path+"/undo", nil, nil); code != 200 {
		t.Fatal(code)
	}
	if code := doJSON(t, http.MethodPut, path, map[string]any{}, nil); code != http.StatusConflict {
		t.Fatalf("starting during an undo: %d", code)
	}
	h = w.runHistory(m)
	if h.Status != HistoryUndone || h.Conversations != 2 || h.Imported != 0 || h.CanUndo {
		t.Fatalf("%+v", h.MailboxHistory)
	}
	has := func(id string) bool {
		return w.count(`SELECT count(*) FROM messages WHERE workspace_id = $1 AND email_message_id = $2`, w.wid, id) == 1
	}
	if has(plain.id) || has(old.id) || !has(worked.id) || !has(answered.id) || !has(recent.id) {
		t.Fatalf("plain %v, old %v, worked %v, answered %v, recent %v", has(plain.id), has(old.id), has(worked.id), has(answered.id), has(recent.id))
	}
	if n := w.count(`SELECT count(*) FROM contacts WHERE workspace_id = $1 AND email = $2`, w.wid, plain.from); n != 0 {
		t.Fatal("its contact stayed")
	}
	for _, k := range keys {
		if _, err := w.d.Storage.Get(w.ctx, k); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("%s stayed: %v", k, err)
		}
	}
	after := w.ticket(before.ID)
	if after.MessageCount != 1 || after.LastMessagePreview != before.LastMessagePreview || after.Status != domain.StatusOpen || after.UnansweredCount != before.UnansweredCount {
		t.Fatalf("the ticket that was there before: %+v", after)
	}
	// It can come back.
	if h := w.bringAll(m); !has(plain.id) || !has(old.id) || h.Imported != 2 {
		t.Fatalf("brought again: %+v", h.MailboxHistory)
	}
}

// apiHistoryBox connects a mailbox that reads through the provider's API, with a live pass
// behind it.
func apiHistoryBox(w *world, kind string) *mailboxRow {
	return w.mailbox(kind, kind, func(m *mailboxRow, c *credentials) {
		m.Email = deskAddr
		m.Config = MailboxConfig{OAuthEmail: deskAddr, OAuthGrant: GrantAPI, OAuthClient: ClientCollab}
		*c = credentials{RefreshToken: "r", AccessToken: "a", Expiry: time.Now().Add(time.Hour), GraphAccessToken: "g", GraphExpiry: time.Now().Add(time.Hour)}
	})
}

// providerMail is old mail at a provider, by id.
type providerMail struct {
	mu   sync.Mutex
	box  map[string][]string // folder or label to ids, newest first
	raw  map[string]oldMail
	urls []string
	// since is whether the import asks from a date on; busy answers 429 that many times.
	since bool
	busy  int
}

func (p *providerMail) page(box string, r *http.Request, at string) (list []string, next string) {
	list = p.box[box]
	if at != "" {
		for i, id := range list {
			if id == at {
				list = list[i:]
				break
			}
		}
	}
	if len(list) > 2 {
		return list[:2], list[2]
	}
	return list, ""
}

func (w *world) checkProviderHistory(m *mailboxRow, p *providerMail, first, answer oldMail) {
	t := w.t
	t.Helper()
	p.since = true
	w.startHistory(m, map[string]any{"since": daysAgo(300)})
	if h := w.runHistory(m); h.Status != HistoryWaiting {
		t.Fatalf("before a live pass: %+v", h.MailboxHistory)
	}
	mustExec(t, w.d, `UPDATE mailboxes SET last_synced_at = now() + interval '1 second' WHERE id = $1`, m.ID)
	resume := func() { mustExec(t, w.d, `UPDATE mailbox_history SET next_run_at = NULL WHERE mailbox_id = $1`, m.ID) }
	resume()
	p.busy = 1
	if h := w.runHistory(m); h.Status != HistoryWaiting || h.nextRunIn(w) < 50*time.Second || len(p.urls) != 1 {
		t.Fatalf("while the provider is busy: %+v, next in %s, %d requests", h.MailboxHistory, h.nextRunIn(w), len(p.urls))
	}
	resume()
	h := w.runHistory(m)
	if h.Status != HistoryDone || h.Imported != 4 || h.Conversations != 3 {
		t.Fatalf("%+v %v", h.MailboxHistory, p.urls)
	}
	tk := w.ticket(w.ticketWith(first.id))
	if w.ticketWith(answer.id) != tk.ID || tk.Status != domain.StatusClosed || !tk.CreatedAt.Equal(first.at) {
		t.Fatalf("ticket %+v", tk)
	}
	if n := w.count(`SELECT count(*) FROM messages WHERE ticket_id = $1 AND provider_ref->>'thread' = 'T1'`, tk.ID); n != 2 {
		t.Fatalf("%d messages know their conversation at the provider", n)
	}
	if n := w.count(`SELECT count(*) FROM river_job WHERE kind = 'email.provider_tidy' AND args->>'workspace_id' = $1`, w.wid.String()); n != 0 {
		t.Fatal("something is to change at the provider")
	}
	mustExec(t, w.d, `UPDATE mailboxes SET last_synced_at = now() + interval '1 hour' WHERE id = $1`, m.ID)
	p.since = false
	if h := w.bringAll(m); h.Imported != 4 || w.messages() != 4 {
		t.Fatalf("again: %+v", h.MailboxHistory)
	}
}

// nextRunIn is how long the import waits.
func (h *historyRow) nextRunIn(w *world) time.Duration {
	var at time.Time
	if err := w.d.DB.Pool.QueryRow(w.ctx, `SELECT COALESCE(next_run_at, now()) FROM mailbox_history WHERE mailbox_id = $1`, h.MailboxID).Scan(&at); err != nil {
		w.t.Fatal(err)
	}
	return time.Until(at)
}

func providerMails() (*providerMail, oldMail, oldMail) {
	who := customer()
	first := oldMail{from: who, subject: "Via the API", id: mid("a"), at: daysAgo(40)}
	answer := oldMail{from: deskAddr, to: who, subject: "Re: Via the API", id: mid("b"), refs: []string{first.id}, at: daysAgo(39)}
	return &providerMail{box: map[string][]string{"in": {"i2", "i3", "i1"}, "sent": {"s1"}}, raw: map[string]oldMail{"i1": first, "s1": answer,
		"i2": {from: customer(), subject: "Two", id: mid("c"), at: daysAgo(20)}, "i3": {from: customer(), subject: "Three", id: mid("d"), at: daysAgo(30)}}}, first, answer
}

// TestHistoryGmailAPI: a mailbox that reads through the Gmail API brings its inbox and sent
// mail over with the permission it has, only ever reading.
func TestHistoryGmailAPI(t *testing.T) {
	w := newWorld(t)
	f := newFakeProvider(t)
	w.collabClient(f, KindGoogle)
	w.s.gmailBase = f.srv.URL
	p, first, answer := providerMails()
	f.handler = func(rw http.ResponseWriter, r *http.Request) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.urls = append(p.urls, r.URL.String())
		if p.busy > 0 {
			p.busy--
			rw.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		const base = "/gmail/v1/users/me/messages"
		q := r.URL.Query()
		if r.URL.Path == base {
			box := map[string]string{"INBOX": "in", "SENT": "sent"}[q.Get("labelIds")]
			if since := strings.Contains(q.Get("q"), "after:"); !strings.Contains(q.Get("q"), "before:") || since != p.since {
				t.Errorf("query %q", q.Get("q"))
			}
			ids, next := p.page(box, r, q.Get("pageToken"))
			list := []map[string]string{}
			for _, id := range ids {
				list = append(list, map[string]string{"id": id})
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"messages": list, "nextPageToken": next})
			return true
		}
		id := strings.TrimPrefix(r.URL.Path, base+"/")
		o, ok := p.raw[id]
		if !ok {
			return false
		}
		thread, label := "T-"+id, "INBOX"
		if id == "i1" || id == "s1" {
			thread = "T1"
		}
		if id == "s1" {
			label = "SENT"
		}
		out := map[string]any{"id": id, "threadId": thread, "labelIds": []string{label}, "internalDate": fmt.Sprint(o.at.UnixMilli()), "sizeEstimate": len(o.raw())}
		if q.Get("format") == "raw" {
			out["raw"] = base64.URLEncoding.EncodeToString([]byte(o.raw()))
		} else {
			var hs []map[string]string
			for k, v := range readHeader([]byte(o.raw())) {
				hs = append(hs, map[string]string{"name": k, "value": v[0]})
			}
			out["payload"] = map[string]any{"headers": hs}
		}
		_ = json.NewEncoder(rw).Encode(out)
		return true
	}
	w.checkProviderHistory(apiHistoryBox(w, KindGoogle), p, first, answer)
}

// TestHistoryGraph is TestHistoryGmailAPI through Microsoft Graph.
func TestHistoryGraph(t *testing.T) {
	w := newWorld(t)
	f := newFakeProvider(t)
	w.collabClient(f, KindMicrosoft)
	w.s.graphBase = f.srv.URL
	p, first, answer := providerMails()
	f.handler = func(rw http.ResponseWriter, r *http.Request) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.urls = append(p.urls, r.URL.String())
		if p.busy > 0 {
			p.busy--
			rw.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/me/messages/"); ok {
			o, ok := p.raw[strings.TrimSuffix(id, "/$value")]
			if ok {
				_, _ = rw.Write([]byte(o.raw()))
			}
			return ok
		}
		box := map[string]string{"/me/mailFolders/inbox/messages": "in", "/me/mailFolders/sentitems/messages": "sent"}[r.URL.Path]
		if box == "" {
			return false
		}
		q := r.URL.Query()
		if f := q.Get("$filter"); q.Get("at") == "" && (strings.Contains(f, "receivedDateTime ge ") != p.since || !strings.Contains(f, "receivedDateTime lt ")) {
			t.Errorf("filter %q", q.Get("$filter"))
		}
		ids, next := p.page(box, r, q.Get("at"))
		list := []map[string]any{}
		for _, id := range ids {
			o := p.raw[id]
			who := func(a string) map[string]any {
				return map[string]any{"emailAddress": map[string]string{"address": a}}
			}
			to := o.to
			if to == "" {
				to = deskAddr
			}
			thread := "T-" + id
			if id == "i1" || id == "s1" {
				thread = "T1"
			}
			list = append(list, map[string]any{"id": id, "conversationId": thread, "receivedDateTime": o.at, "sentDateTime": o.at, "internetMessageId": o.id,
				"from": who(o.from), "toRecipients": []any{who(to)}, "singleValueExtendedProperties": []map[string]string{{"id": "String 0x1039", "value": strings.Join(o.refs, " ")}}})
		}
		out := map[string]any{"value": list}
		if next != "" {
			out["@odata.nextLink"] = f.srv.URL + r.URL.Path + "?at=" + url.QueryEscape(next)
		}
		_ = json.NewEncoder(rw).Encode(out)
		return true
	}
	w.checkProviderHistory(apiHistoryBox(w, KindMicrosoft), p, first, answer)
}
