package email

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jhillyerd/enmime/v2"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/displayname"
	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/routing"
	"github.com/useopendesk/opendesk/internal/ids"
)

// The second phase of an import of older email: conversation by conversation, the newest
// first, each email in a transaction of its own. An email passes the checks of live mail
// (screen, seenBefore) and is written through domain with Imported set, as the help desk
// importers do (contracts/imports.md): dated as it was, on a closed ticket, announced to nobody.

const (
	// historyConversationMax bounds the emails looked at to find one conversation.
	historyConversationMax = 1000
	// historyRawMax is the largest original kept whole where the plan limits what an import
	// stores; of a larger one the headers are kept.
	historyRawMax = 256 << 10
)

// historyMail is an email the import found (mailbox_history_messages).
type historyMail struct {
	ID       int64
	Folder   string
	Validity int64
	RemoteID string
	Thread   string
	Sent     bool
	EmailID  string
	Refs     []string
	From     string
	To       []string
	Dated    time.Time
	Size     int64
	State    string
	// TicketID is the ticket it became part of or, while it is pending, a ticket with mail
	// that names it.
	TicketID *uuid.UUID
}

const historyMailColumns = `id, folder, validity, remote_id, remote_thread, sent, email_id, refs, from_email, to_emails, dated, size, state, ticket_id`

func scanHistoryMail(row pgx.CollectableRow) (*historyMail, error) {
	var h historyMail
	err := row.Scan(&h.ID, &h.Folder, &h.Validity, &h.RemoteID, &h.Thread, &h.Sent, &h.EmailID, &h.Refs, &h.From, &h.To, &h.Dated, &h.Size, &h.State, &h.TicketID)
	return &h, err
}

func (r *historyRun) mails(ctx context.Context, where string, args ...any) ([]*historyMail, error) {
	rows, err := r.s.d.DB.Pool.Query(ctx, `SELECT `+historyMailColumns+` FROM mailbox_history_messages WHERE workspace_id = $1 AND mailbox_id = $2 AND `+where,
		append([]any{r.h.WorkspaceID, r.h.MailboxID}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanHistoryMail)
}

// bring brings conversations over until the run's time is up, or reports that none is left.
func (r *historyRun) bring(ctx context.Context, rd historyReader) (bool, error) {
	if err := r.files.load(ctx, r); err != nil {
		return false, err
	}
	// Mail that came in live names older mail it answers: that older mail belongs on its ticket.
	if _, err := r.s.d.DB.Pool.Exec(ctx, `UPDATE mailbox_history_messages h SET ticket_id = x.ticket_id FROM (
			SELECT DISTINCT ON (ref) ref, ticket_id FROM (
				SELECT unnest(m."references" || m.in_reply_to) AS ref, m.ticket_id, m.created_at FROM messages m
				WHERE m.workspace_id = $1 AND m.mailbox_id = $2 AND m.kind = 'reply' AND m.deleted_at IS NULL) n
			ORDER BY ref, created_at DESC) x
		WHERE h.workspace_id = $1 AND h.mailbox_id = $2 AND h.state = 'pending' AND h.email_id <> '' AND h.email_id = x.ref`,
		r.h.WorkspaceID, r.h.MailboxID); err != nil {
		return false, err
	}
	for r.more(ctx) {
		next, err := r.mails(ctx, `state = 'pending' ORDER BY dated DESC, id DESC LIMIT 1`)
		if err != nil {
			return false, err
		}
		if len(next) == 0 {
			return true, nil
		}
		all, err := r.related(ctx, next[0])
		if err != nil {
			return false, err
		}
		err = r.conversation(ctx, rd, conversationOf(next[0], all, func(a string) bool { return slicesContainsFold(r.files.own, a) }), all)
		if relist, ok := err.(errHistoryRenumbered); ok {
			if err := r.relist(ctx, relist.folder); err != nil {
				return false, err
			}
			return false, errHistoryRelist
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

// errHistoryRenumbered is errHistoryRelist with the folder it is about.
type errHistoryRenumbered struct{ folder string }

func (e errHistoryRenumbered) Error() string { return errHistoryRelist.Error() }

// related finds every email linked to h by Message-IDs: what it answers, what answers it or
// what answers the same email, and so on from those.
func (r *historyRun) related(ctx context.Context, h *historyMail) ([]*historyMail, error) {
	all := []*historyMail{h}
	seen := map[int64]bool{h.ID: true}
	asked := map[string]bool{}
	for from := 0; from < len(all) && len(all) < historyConversationMax; {
		var next []string
		for _, x := range all[from:] {
			for _, id := range append([]string{x.EmailID}, x.Refs...) {
				if id != "" && !asked[id] {
					asked[id] = true
					next = append(next, id)
				}
			}
		}
		from = len(all)
		if len(next) == 0 {
			break
		}
		more, err := r.mails(ctx, `(email_id = ANY($3) OR refs && $3) ORDER BY dated DESC, id DESC LIMIT $4`, next, historyConversationMax)
		if err != nil {
			return nil, err
		}
		for _, x := range more {
			if !seen[x.ID] {
				seen[x.ID] = true
				all = append(all, x)
			}
		}
	}
	return all, nil
}

// conversationOf is the conversation h is part of, oldest first, among the emails linked to
// it. An email joins what it answers, as live mail does, with one thing live mail never meets:
// a mailing the team sent from its own mail program to many people at once. Everyone who
// answered it names the same email, and each answer is a conversation of its own, so an answer
// joins an email the team sent only when that email was visibly written to its sender, or when
// nobody else answered it. The same goes for answers to an email that is not there.
func conversationOf(h *historyMail, all []*historyMail, own func(string) bool) []*historyMail {
	parent := map[int64]int64{}
	var find func(int64) int64
	find = func(id int64) int64 {
		if p, ok := parent[id]; ok && p != id {
			parent[id] = find(p)
			return parent[id]
		}
		return id
	}
	union := func(a, b *historyMail) { parent[find(a.ID)] = find(b.ID) }
	byID := map[string][]*historyMail{}
	for _, x := range all {
		if x.EmailID != "" {
			byID[x.EmailID] = append(byID[x.EmailID], x)
		}
	}
	// people are who an email is with: whom the team wrote to, or who wrote to it.
	people := func(x *historyMail) []string {
		if !x.Sent {
			return []string{x.From}
		}
		return slices.DeleteFunc(slices.Clone(x.To), own)
	}
	// naming is, per Message-ID that is a sent email's or nobody's, the emails that name it.
	naming := map[string][]*historyMail{}
	for _, same := range byID {
		for _, x := range same[1:] {
			union(x, same[0]) // one email in two folders
		}
	}
	for _, x := range all {
		for _, ref := range x.Refs {
			answered := byID[ref]
			if len(answered) == 0 || slices.ContainsFunc(answered, func(p *historyMail) bool { return p.Sent }) {
				naming[ref] = append(naming[ref], x)
				continue
			}
			union(x, answered[0])
		}
	}
	for ref, xs := range naming {
		group := xs
		if sent := byID[ref]; len(sent) > 0 {
			group = append(slices.Clone(xs), sent[0])
		}
		with := map[string]*historyMail{}
		writers := map[string]bool{}
		for _, x := range group {
			for _, p := range people(x) {
				if first := with[p]; first != nil {
					union(x, first)
				} else {
					with[p] = x
				}
			}
			if !x.Sent {
				writers[x.From] = true
			}
		}
		if sent := byID[ref]; len(sent) > 0 && len(writers) == 1 {
			for _, x := range xs {
				if !x.Sent {
					union(x, sent[0])
				}
			}
		}
	}
	root := find(h.ID)
	out := slices.DeleteFunc(slices.Clone(all), func(x *historyMail) bool { return find(x.ID) != root })
	slices.SortFunc(out, func(a, b *historyMail) int {
		if c := a.Dated.Compare(b.Dated); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	return out
}

// conversation brings one conversation over: what was written to the mailbox first, so there
// is a ticket, then the team's answers. Sent mail without a conversation is left out.
func (r *historyRun) conversation(ctx context.Context, rd historyReader, conv, all []*historyMail) error {
	reached := conv[len(conv)-1].Dated
	sentIDs := map[string]bool{}
	for _, h := range conv {
		if h.Sent && h.EmailID != "" {
			sentIDs[h.EmailID] = true
		}
	}
	for _, h := range conv {
		if h.State != "pending" || h.Sent {
			continue
		}
		if sentIDs[h.EmailID] {
			// The team's answer, filed here too.
			if err := r.settle(ctx, h, "present", "", reached); err != nil {
				return err
			}
			continue
		}
		if err := r.one(ctx, rd, h, conv, all, reached); err != nil {
			return err
		}
	}
	for _, h := range conv {
		if h.State != "pending" || !h.Sent {
			continue
		}
		if err := r.one(ctx, rd, h, conv, all, reached); err != nil {
			return err
		}
	}
	return nil
}

// one decides about one email: brought over, already here, left out. An email that keeps
// failing is left out as unreadable, so it does not hold up the rest.
func (r *historyRun) one(ctx context.Context, rd historyReader, h *historyMail, conv, all []*historyMail, reached time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if h.Size > maxRawBytes {
		return r.settle(ctx, h, "too_large", "", reached)
	}
	t, err := r.ticketOf(ctx, conv, all)
	if err != nil {
		return err
	}
	if h.Sent {
		if t == nil {
			return r.settle(ctx, h, "skipped", "no_conversation", reached)
		}
		if here, err := r.sentHere(ctx, h); err != nil {
			return err
		} else if here {
			return r.settle(ctx, h, "present", "", reached)
		}
	}
	raw, err := rd.raw(ctx, h)
	switch {
	case errors.Is(err, errHistoryRelist):
		return errHistoryRenumbered{h.Folder}
	case errors.Is(err, errAPITooLarge) || len(raw) > maxRawBytes:
		return r.settle(ctx, h, "too_large", "", reached)
	case err == nil && len(raw) == 0:
		return r.settle(ctx, h, "skipped", "gone", reached)
	}
	if err == nil {
		err = r.write(ctx, h, raw, t, reached)
	}
	if err == nil || errors.Is(err, errHistoryStopped) || ctx.Err() != nil || r.h.failures < historyMailRetries {
		return err
	}
	r.s.log.Warn("older email left out", "mailbox_id", r.h.MailboxID, "workspace_id", r.h.WorkspaceID, "err", err)
	return r.settle(ctx, h, "unreadable", "", reached)
}

// sentHere reports sent mail opendesk already has: a reply that went out from here, or one
// another import brought.
func (r *historyRun) sentHere(ctx context.Context, h *historyMail) (bool, error) {
	if h.EmailID == "" {
		return false, nil
	}
	if ourMsgIDRe.MatchString(h.EmailID) {
		return true, nil // our own Message-ID: a reply on a ticket, or an automatic answer
	}
	var here bool
	err := r.s.d.DB.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE workspace_id = $1 AND email_message_id = $2)`,
		r.h.WorkspaceID, h.EmailID).Scan(&here)
	return here, err
}

// settle records what became of an email that was not brought over.
func (r *historyRun) settle(ctx context.Context, h *historyMail, state, reason string, reached time.Time) error {
	c := historyCounts{reached: &reached}
	switch state {
	case "present":
		c.present = 1
	case "too_large":
		c.tooLarge = 1
	case "unreadable":
		c.unreadable = 1
	default:
		c.skipped = 1
	}
	return r.s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := r.hold(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mailbox_history_messages SET state = $4, reason = $5, ticket_id = NULL WHERE workspace_id = $1 AND mailbox_id = $2 AND id = $3`,
			r.h.WorkspaceID, r.h.MailboxID, h.ID, state, reason); err != nil {
			return err
		}
		h.State = state
		return r.count(ctx, tx, c)
	})
}

// historyTicket is the ticket a conversation already has.
type historyTicket struct {
	id     uuid.UUID
	teamID *uuid.UUID
	// thread is set when the mail it was found by is in a third-party thread.
	thread *uuid.UUID
}

// ticketOf finds the ticket a conversation belongs on, as findThread does for live mail: one
// with any of its emails, or an email that answers them. It is nil before the first is brought.
func (r *historyRun) ticketOf(ctx context.Context, conv, all []*historyMail) (*historyTicket, error) {
	var own, refs []string
	hints := []uuid.UUID{}
	people := []string{}
	in := map[int64]bool{}
	for _, h := range conv {
		in[h.ID] = true
		if h.EmailID != "" {
			own = append(own, h.EmailID)
		}
		if h.State == "pending" && h.TicketID != nil {
			hints = append(hints, *h.TicketID)
		}
		people = append(append(people, h.From), h.To...)
	}
	// An email of another conversation they also name (conversationOf) does not count.
	other := map[string]bool{}
	for _, h := range all {
		if !in[h.ID] {
			other[h.EmailID] = true
		}
	}
	for _, h := range conv {
		for _, ref := range h.Refs {
			if !other[ref] && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	q := r.s.d.DB.Pool
	var t historyTicket
	err := q.QueryRow(ctx, `SELECT t.id, t.team_id, m.thread_id FROM messages m
		JOIN tickets t ON t.id = m.ticket_id AND t.workspace_id = m.workspace_id AND t.deleted_at IS NULL
		WHERE m.workspace_id = $1 AND m.email_message_id = ANY($2) ORDER BY (m.email_message_id = ANY($3)) DESC, m.created_at DESC LIMIT 1`,
		r.h.WorkspaceID, append(slices.Clone(own), refs...), own).Scan(&t.id, &t.teamID, &t.thread)
	if err == nil {
		return &t, nil
	}
	if !db.IsNotFound(err) {
		return nil, err
	}
	// A reply that went out from here under a Message-ID the provider changed names itself.
	for i := len(refs) - 1; i >= 0; i-- {
		kind, id, n, ok := ourMessageID(refs[i])
		if !ok {
			continue
		}
		var match *threadMatch
		if err := r.s.d.DB.Tx(ctx, func(tx pgx.Tx) (err error) {
			match, err = r.s.provenThread(ctx, tx, r.h.WorkspaceID, kind, id, n)
			return err
		}); err != nil {
			return nil, err
		}
		if match != nil {
			hints = append([]uuid.UUID{match.ticketID}, hints...)
			people = nil
			break
		}
	}
	if len(hints) == 0 {
		return nil, nil
	}
	err = q.QueryRow(ctx, `SELECT t.id, t.team_id FROM tickets t LEFT JOIN contacts c ON c.id = t.contact_id AND c.workspace_id = t.workspace_id
		WHERE t.workspace_id = $1 AND t.id = ANY($2) AND t.deleted_at IS NULL AND ($3::text[] IS NULL OR lower(c.email) = ANY($3))
		ORDER BY array_position($2, t.id) LIMIT 1`, r.h.WorkspaceID, hints, people).Scan(&t.id, &t.teamID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	return &t, err
}

// errHistoryPresent: the live sync took the same email in while this one was being written.
var errHistoryPresent = errors.New("the email is already here")

// write brings one email over, or records why not.
func (r *historyRun) write(ctx context.Context, h *historyMail, raw []byte, t *historyTicket, reached time.Time) error {
	s, m := r.s, r.m
	pm, err := parseMail(raw)
	if err != nil {
		return r.settle(ctx, h, "unreadable", "", reached)
	}
	w := historyWrite{h: h, pm: pm, hash: contentHash(raw), hdrID: headerMessageID(raw)}
	if h.Sent {
		if !slicesContainsFold(m.addresses(), pm.FromAddr) {
			return r.settle(ctx, h, "skipped", "other_sender", reached)
		}
		null := nullSender(nil, pm)
		if v := strings.ToLower(strings.TrimSpace(pm.header("Auto-Submitted"))); v != "" && v != "no" || autoresponse(pm, null) {
			return r.settle(ctx, h, "skipped", "auto_submitted", reached)
		}
		if here, err := r.sentHere(ctx, &historyMail{EmailID: pm.MessageID}); err != nil || here {
			if err != nil {
				return err
			}
			return r.settle(ctx, h, "present", "", reached)
		}
	} else {
		// Whatever the live sync decided about an email it has seen stands.
		var seen bool
		if err := s.d.DB.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inbound_emails WHERE workspace_id = $1 AND mailbox_id = $2 AND message_id_hdr = $3 AND content_hash = $4)`,
			r.h.WorkspaceID, m.ID, w.hdrID, w.hash).Scan(&seen); err != nil {
			return err
		}
		if !seen {
			if seen, w.taken, err = s.seenBefore(ctx, r.h.WorkspaceID, uuid.Nil, pm.MessageID, w.hdrID, w.hash); err != nil {
				return err
			}
		}
		if seen {
			return r.settle(ctx, h, "present", "", reached)
		}
		if w.sc, err = s.screen(ctx, m, raw, pm, "", nil, viaMailbox); err != nil {
			return err
		}
		if w.sc.reason != "" {
			return r.settle(ctx, h, "skipped", w.sc.reason, reached)
		}
		if w.taken {
			twin, err := s.groupTwin(ctx, r.h.WorkspaceID, pm, w.sc.sender, w.sc.grouped, m.addresses(), w.sc.own)
			if err != nil {
				return err
			}
			if twin {
				return r.settle(ctx, h, "present", "", reached)
			}
		}
		if t != nil && t.thread != nil {
			// What a third party wrote in a thread is for the team alone; live mail puts it there.
			return r.settle(ctx, h, "skipped", "thread", reached)
		}
	}
	left := r.files.trim(pm)
	atts, err := s.storeAttachments(ctx, r.h.WorkspaceID, pm)
	if err != nil {
		return err
	}
	cidURLs := map[string]string{}
	var stored int64
	for i := range atts {
		atts[i].imported = true
		stored += atts[i].size
		if atts[i].cid != "" {
			cidURLs[atts[i].cid] = domain.AttachmentURL(atts[i].id)
		}
	}
	w.body = renderBody(pm, cidURLs)
	for i := range atts {
		atts[i].inline = atts[i].cid != "" && w.body.usedCIDs[atts[i].cid]
	}
	w.atts = atts
	key := ""
	if !h.Sent {
		w.inbound = ids.New()
		key = "workspaces/" + r.h.WorkspaceID.String() + "/inbound/" + w.inbound.String() + ".eml"
		keep := raw
		if r.files.total > 0 && len(raw) > historyRawMax {
			keep = headerBlock(raw)
		}
		if err := s.d.Storage.Put(ctx, key, bytes.NewReader(keep), int64(len(keep)), "message/rfc822"); err != nil {
			s.deleteAttachmentObjects(atts)
			return err
		}
	}
	c := historyCounts{imported: 1, filesLeftOut: left, reached: &reached}
	err = s.d.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := r.hold(ctx, tx); err != nil {
			return err
		}
		first, err := r.writeTx(ctx, tx, w, t, key)
		if err != nil {
			return err
		}
		if first {
			c.conversations = 1
		}
		return r.count(ctx, tx, c)
	})
	if err != nil {
		s.deleteAttachmentObjects(atts)
		if key != "" {
			_ = s.d.Storage.Delete(context.WithoutCancel(ctx), key)
		}
		if errors.Is(err, errHistoryPresent) || db.IsUniqueViolation(err, "messages_ws_msgid_uq") {
			return r.settle(ctx, h, "present", "", reached)
		}
		return err
	}
	h.State = "imported"
	r.files.used += stored
	return nil
}

// headerBlock is an email's headers, with the blank line that ends them.
func headerBlock(raw []byte) []byte {
	for _, end := range []string{"\r\n\r\n", "\n\n"} {
		if i := bytes.Index(raw, []byte(end)); i >= 0 {
			return raw[:i+len(end)]
		}
	}
	return nil
}

// historyWrite is one email ready to be written.
type historyWrite struct {
	h     *historyMail
	pm    *parsedMail
	hash  string
	hdrID string
	// taken: another message holds its Message-ID.
	taken   bool
	sc      screened // what the checks decided, of mail written to the mailbox
	body    renderedBody
	atts    []preparedAttachment
	inbound uuid.UUID
}

// writeTx writes one email on its ticket, opening a closed one for a conversation that has
// none. first is true for the first email the import brought to the ticket.
func (r *historyRun) writeTx(ctx context.Context, tx pgx.Tx, w historyWrite, t *historyTicket, key string) (first bool, err error) {
	s, m, wid := r.s, r.m, r.h.WorkspaceID
	pm, sc := w.pm, w.sc
	nm := domain.NewMessage{WorkspaceID: wid, Kind: "reply", BodyHTML: w.body.html, BodyText: w.body.text, FullHTML: w.body.full, Subject: pm.Subject,
		To: pm.To, Cc: pm.Cc, EmailMessageID: msgIDOf(pm, w.taken), InReplyTo: pm.InReplyTo, References: pm.References, MailboxID: &m.ID,
		CreatedAt: w.h.Dated, Imported: true, NoAutoReply: true}
	newContacts := []uuid.UUID{}
	created := false
	if w.h.Sent {
		nm.Direction, nm.AuthorType = "outbound", "user"
		nm.FromEmail, nm.FromName = pm.FromAddr, displayname.CleanOr(pm.FromName, displayname.Person, "")
		nm.Bcc = addresses(pm.env, "Bcc")
		author, err := memberByEmail(ctx, tx, wid, pm.FromAddr)
		if err != nil {
			return false, err
		}
		nm.AuthorUserID = author
	} else {
		tag, err := tx.Exec(ctx, `INSERT INTO inbound_emails (id, workspace_id, mailbox_id, message_id_hdr, raw_storage_key, content_hash, status, processed_at, provider_ref, via)
			VALUES ($1, $2, $3, $4, $5, $6, 'processed', now(), $7, $8) ON CONFLICT (mailbox_id, message_id_hdr, content_hash) DO NOTHING`,
			w.inbound, wid, m.ID, w.hdrID, key, w.hash, r.providerRef(w.h), viaMailbox)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return false, errHistoryPresent
		}
		contact := func(addr, name string) (uuid.UUID, error) {
			id, isNew, err := domain.ImportContactByEmail(ctx, tx, wid, addr, name, "", nil)
			if isNew {
				newContacts = append(newContacts, id)
			}
			return id, err
		}
		authorID, err := contact(sc.sender, sc.senderName)
		if err != nil {
			return false, err
		}
		contactID := authorID
		if sc.customer != sc.sender {
			if contactID, err = contact(sc.customer, sc.customerName); err != nil {
				return false, err
			}
		}
		if t != nil && sc.internal {
			// As live: a teammate's mail joins only a conversation with them or their customer.
			match, err := s.contactMatch(ctx, tx, wid, &threadMatch{ticketID: t.id}, sc.sender, sc.customer)
			if err != nil {
				return false, err
			}
			if match == nil {
				t = nil
			}
		}
		brand, err := domain.ResolveBrand(ctx, tx, wid, m.aliasSettings(sc.receivedAt).BrandID, &m.ID, nil)
		if err != nil {
			return false, err
		}
		subject := strings.Join(strings.Fields(subjectTagRe.ReplaceAllString(pm.Subject, "")), " ")
		if subject == "" {
			subject = NoSubject
		}
		route, err := routing.Resolve(ctx, tx, routing.Input{WorkspaceID: wid, Channel: domain.ChannelEmail, BrandID: brand, MailboxID: &m.ID,
			ReceivedAt: sc.receivedAt, FromEmail: sc.sender, Subject: subject, Body: w.body.text, ContactID: &contactID})
		if err != nil {
			return false, err
		}
		if t != nil && route.TeamID != nil && (t.teamID == nil || *t.teamID != *route.TeamID) {
			// Mail for a private team is never put on a ticket other people can read.
			var private bool
			if err := tx.QueryRow(ctx, `SELECT private FROM teams WHERE workspace_id = $1 AND id = $2`, wid, *route.TeamID).Scan(&private); err != nil {
				return false, err
			}
			if private {
				t = nil
			}
		}
		if t == nil {
			ticket, err := domain.CreateTicket(ctx, tx, domain.NewTicket{WorkspaceID: wid, Subject: subject, Channel: domain.ChannelEmail, Status: domain.StatusClosed,
				MailboxID: &m.ID, ContactID: &contactID, TeamID: route.TeamID, Routed: route.Routed, BrandID: &brand, OriginMailboxID: &m.ID,
				ReceivedAt: sc.receivedAt, RequiredSkillIDs: route.RequiredSkillIDs, Imported: true, CreatedAt: w.h.Dated})
			if err != nil {
				return false, err
			}
			if sc.held {
				if _, err := tx.Exec(ctx, `UPDATE tickets SET spam = true WHERE workspace_id = $1 AND id = $2`, wid, ticket.ID); err != nil {
					return false, err
				}
			}
			t, created = &historyTicket{id: ticket.ID, teamID: ticket.TeamID}, true
		}
		nm.Direction, nm.AuthorType, nm.AuthorContactID = "inbound", "contact", &authorID
		nm.FromEmail, nm.FromName = sc.sender, displayname.Clean(sc.senderName, displayname.Person)
		nm.InboundEmailID, nm.ReceivedAt, nm.AuthFailed, nm.FormSender = &w.inbound, sc.receivedAt, sc.unverified, sc.formSender
		if sc.formSender == "" {
			nm.ReplyTo = pm.replyTo()
		}
	}
	nm.TicketID = t.id
	kept, err := keepTicket(ctx, tx, wid, t.id)
	if err != nil {
		return false, err
	}
	if nm.AttachmentIDs, err = insertAttachments(ctx, tx, wid, w.atts); err != nil {
		return false, err
	}
	msg, err := domain.AddMessage(ctx, tx, s.d.Jobs, nm)
	if err != nil {
		return false, err
	}
	if ref := r.providerRef(w.h); ref != nil {
		// Replies join the conversation at Gmail or Microsoft. Nothing is tidied there.
		if _, err := tx.Exec(ctx, `UPDATE messages SET provider_ref = $3 WHERE workspace_id = $1 AND id = $2`, wid, msg.ID, ref); err != nil {
			return false, err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM mailbox_history_messages WHERE mailbox_id = $1 AND ticket_id = $2 AND state = 'imported')`,
		m.ID, t.id).Scan(&first); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE mailbox_history_messages SET state = 'imported', reason = '', ticket_id = $4, message_id = $5, ticket_created = $6, contact_ids = $7
		WHERE workspace_id = $1 AND mailbox_id = $2 AND id = $3 AND state = 'pending'`, wid, m.ID, w.h.ID, t.id, msg.ID, created, newContacts)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, errHistoryStopped
	}
	return first, r.settleTicket(ctx, tx, t.id, kept, w.h.Dated)
}

// providerRef is where an email lives at Gmail or Microsoft; nil for one read over IMAP.
func (r *historyRun) providerRef(h *historyMail) *providerRef {
	if !r.m.readsAPI() {
		return nil
	}
	return newProviderRef(r.m, h.RemoteID, h.Thread)
}

// memberByEmail is the member with an address, nil when none has it.
func memberByEmail(ctx context.Context, tx pgx.Tx, wid uuid.UUID, addr string) (*uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT m.user_id FROM members m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = $1 AND lower(u.email) = lower($2)`,
		wid, addr).Scan(&id)
	if db.IsNotFound(err) {
		return nil, nil
	}
	return &id, err
}

// keptTicket is what an older email must not change about a ticket the team works on.
type keptTicket struct {
	preview                                                                 string
	unanswered                                                              int
	lastMessage, lastCustomer, waiting, firstResponse, started, snooze, upd *time.Time
}

func keepTicket(ctx context.Context, tx pgx.Tx, wid, id uuid.UUID) (keptTicket, error) {
	var k keptTicket
	err := tx.QueryRow(ctx, `SELECT last_message_preview, unanswered_count, last_message_at, last_customer_message_at, waiting_since, first_responded_at,
		started_at, snoozed_until, updated_at FROM tickets WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, wid, id).
		Scan(&k.preview, &k.unanswered, &k.lastMessage, &k.lastCustomer, &k.waiting, &k.firstResponse, &k.started, &k.snooze, &k.upd)
	return k, err
}

// importedTicketSQL is true for a ticket t the import of mailbox $2 opened and nobody worked
// on since: still closed, with nothing on it the import did not write.
const importedTicketSQL = `t.status = 'closed' AND t.deleted_at IS NULL
	AND EXISTS (SELECT 1 FROM mailbox_history_messages h WHERE h.mailbox_id = $2 AND h.ticket_id = t.id AND h.ticket_created)
	AND NOT EXISTS (SELECT 1 FROM messages x WHERE x.ticket_id = t.id AND NOT EXISTS (
		SELECT 1 FROM mailbox_history_messages h WHERE h.mailbox_id = $2 AND h.ticket_id = t.id AND h.message_id = x.id))`

// settleTicket puts a ticket right after an email dated at was added to it. One the import
// opened reads as if it had been there all along: opened with its first email, answered when it
// was, closed since its last. On any other the older email changes nothing but the count: it
// does not reopen it, move it up a list or leave it waiting.
func (r *historyRun) settleTicket(ctx context.Context, tx pgx.Tx, id uuid.UUID, k keptTicket, at time.Time) error {
	tag, err := tx.Exec(ctx, `UPDATE tickets t SET created_at = a.first_at, updated_at = a.last_at, last_message_at = a.last_at,
			last_message_preview = (SELECT left(btrim(regexp_replace(m.body_text, '\s+', ' ', 'g')), 200) FROM messages m
				WHERE m.ticket_id = t.id AND m.kind = 'reply' ORDER BY m.created_at DESC, m.id DESC LIMIT 1),
			message_count = a.n, last_customer_message_at = a.last_in, waiting_since = NULL, unanswered_count = 0, snoozed_until = NULL,
			solved_at = a.last_at, closed_at = a.last_at, first_solved_at = a.last_at,
			first_responded_at = b.at, started_at = COALESCE(b.at, a.last_at)
		FROM (SELECT min(created_at) AS first_at, max(created_at) AS last_at, count(*) AS n,
				min(created_at) FILTER (WHERE direction = 'inbound') AS first_in, max(created_at) FILTER (WHERE direction = 'inbound') AS last_in
			FROM messages WHERE ticket_id = $3 AND kind = 'reply') a
		LEFT JOIN LATERAL (SELECT min(created_at) AS at FROM messages WHERE ticket_id = $3 AND kind = 'reply' AND direction = 'outbound' AND created_at >= a.first_in) b ON true
		WHERE t.workspace_id = $1 AND t.id = $3 AND `+importedTicketSQL, r.h.WorkspaceID, r.h.MailboxID, id)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE tickets SET last_message_preview = CASE WHEN $3 > $4 THEN last_message_preview ELSE $5 END,
			last_customer_message_at = GREATEST(last_customer_message_at, $6), unanswered_count = $7, waiting_since = $8, first_responded_at = $9,
			started_at = $10, snoozed_until = $11, updated_at = $12
		WHERE workspace_id = $1 AND id = $2`, r.h.WorkspaceID, id, at, k.lastMessage, k.preview, k.lastCustomer, k.unanswered, k.waiting, k.firstResponse,
		k.started, k.snooze, k.upd)
	return err
}

// historyFiles are the plan's limits on files an import copies (contracts/billing.md
// "Imports"), and the workspace's addresses, read once per run.
type historyFiles struct {
	loaded       bool
	own          []string
	perMessage   int
	messageBytes int64
	total, used  int64
}

func (f *historyFiles) load(ctx context.Context, r *historyRun) error {
	if f.loaded {
		return nil
	}
	var err error
	if f.own, err = r.s.ownAddresses(ctx, r.h.WorkspaceID); err != nil {
		return err
	}
	e, err := r.s.d.Plan.Entitlements(ctx, r.s.d.DB.Pool, r.h.WorkspaceID)
	if err != nil {
		return err
	}
	f.perMessage, f.messageBytes, f.total = e.ImportFilesPerMessage, e.ImportMessageBytes, e.ImportBytes
	if f.total > 0 {
		if err := r.s.d.DB.Pool.QueryRow(ctx, `SELECT COALESCE(sum(size_bytes), 0)::bigint FROM attachments WHERE workspace_id = $1 AND imported`,
			r.h.WorkspaceID).Scan(&f.used); err != nil {
			return err
		}
	}
	f.loaded = true
	return nil
}

// trim leaves out of an email the files the limits have no room for, and says how many.
func (f *historyFiles) trim(pm *parsedMail) int {
	left, n := 0, 0
	var size int64
	pm.Parts = slices.DeleteFunc(pm.Parts, func(p *enmime.Part) bool {
		b := int64(len(p.Content))
		if f.perMessage > 0 && n >= f.perMessage || f.messageBytes > 0 && size+b > f.messageBytes || f.total > 0 && f.used+size+b > f.total {
			left++
			return true
		}
		n++
		size += b
		return false
	})
	return left
}
