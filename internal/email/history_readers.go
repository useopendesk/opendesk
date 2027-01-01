package email

import (
	"context"
	"encoding/base64"
	"errors"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Reading a mailbox's older email from its server. Nothing here changes anything there:
// folders are opened read-only and messages are read without marking them.

// Emails one step lists.
const (
	historyPage      = 200
	historyGmailPage = 50 // each needs a request of its own
	historyGraphPage = 50
)

// Folder names a provider's API goes by in an import, whatever the account's language.
const historySentFolder = "Sent"

// historyReader reads a mailbox's older email over IMAP, the Gmail API or Microsoft Graph.
type historyReader interface {
	// sentFolder names the folder with what the mailbox sent, "" when there is none it knows.
	sentFolder(ctx context.Context) (string, error)
	// list reads the next page of a folder, newest first, from place: emails dated since or
	// later that known does not have yet, and where the page after it starts. errFolderSkipped
	// is a folder the server refuses to open.
	list(ctx context.Context, folder string, place historyPlace, since *time.Time, known func(validity int64, ids []string) (map[string]bool, error)) ([]foundMail, historyPlace, error)
	// raw reads one email's source; nil when it is not there any more, and errHistoryRelist
	// when its folder was renumbered since it was listed.
	raw(ctx context.Context, h *historyMail) ([]byte, error)
	close()
}

// foundMail is what listing learns about an email: enough to put it in its conversation.
type foundMail struct {
	id, thread string
	emailID    string
	refs       []string
	from       string
	to         []string // To and Cc
	// list is mail a group passed on; its From may be the group's own address.
	list  bool
	dated time.Time
	size  int64
}

// errHistoryRelist: a folder's UIDs changed, so it has to be listed again before the import
// can go on.
var errHistoryRelist = errors.New("the folder's message numbers changed")

// historyReader opens the reader for m's mail.
func (s *service) historyReader(ctx context.Context, m *mailboxRow, h *historyRow) (historyReader, error) {
	if m.readsAPI() {
		// The live sync takes in what is new: mail from before the import was asked for is its
		// own once a pass that started later went through.
		if m.LastSyncedAt == nil || !m.LastSyncedAt.After(h.StartedAt) {
			return nil, errHistoryWait{time.Minute}
		}
		if m.InboundKind == KindMicrosoft {
			return &graphHistory{s: s, m: m, until: h.StartedAt}, nil
		}
		return &gmailHistory{s: s, m: m, until: h.StartedAt}, nil
	}
	sess, err := s.dialIMAP(ctx, m)
	if err != nil {
		return nil, err
	}
	return &imapHistory{s: s, m: m, sess: sess, uids: map[string][]uint32{}}, nil
}

// headerMail reads what listing needs from an email's header block.
func headerMail(raw []byte) foundMail {
	h := readHeader(raw)
	f := foundMail{emailID: normalizeMsgID(h.Get("Message-Id")), refs: threadRefs(h.Get("References"), h.Get("In-Reply-To")), list: h.Get("List-Id") != ""}
	if list, err := mail.ParseAddressList(h.Get("From")); err == nil && len(list) > 0 {
		f.from = strings.ToLower(list[0].Address)
	} else if a := looseAddrRe.FindString(h.Get("From")); a != "" {
		f.from = strings.ToLower(a)
	}
	for _, k := range []string{"To", "Cc"} {
		for _, a := range looseAddrRe.FindAllString(strings.Join(h.Values(k), ", "), 100) {
			if a = strings.ToLower(dropNUL(a)); len(a) <= 320 && !slices.Contains(f.to, a) {
				f.to = append(f.to, a)
			}
		}
	}
	f.from = truncate(dropNUL(f.from), 320)
	if d, err := mail.ParseDate(h.Get("Date")); err == nil {
		f.dated = d
	}
	return f
}

// threadRefs are the Message-IDs an email names, as the parser keeps them (the last 50).
func threadRefs(references, inReplyTo string) []string {
	refs := msgIDList(references, inReplyTo)
	if len(refs) > 50 {
		refs = refs[len(refs)-50:]
	}
	return refs
}

// historyDate is when an email was written: its Date header, unless that is missing or cannot
// be (before 1970, or well after the server received it), else when it was received.
func historyDate(written, received time.Time) time.Time {
	now := timeNow().UTC()
	if received.IsZero() || received.After(now) {
		received = now
	}
	if written.Year() < 1970 || written.After(received.Add(24*time.Hour)) || written.After(now) {
		return received.UTC()
	}
	return written.UTC()
}

// IMAP.

type imapHistory struct {
	s    *service
	m    *mailboxRow
	sess *imapSession
	// open is the folder selected now, and sel what the server said about it.
	open string
	sel  selectInfo
	// uids are a folder's emails in scope, newest first, searched once per run.
	uids map[string][]uint32
}

func (r *imapHistory) close() { r.sess.Close() }

// sentNames are folder names mail clients keep sent mail in, for a server that does not mark
// its Sent folder (SPECIAL-USE).
var sentNames = []string{"sent", "sent items", "sent mail", "sent messages"}

func (r *imapHistory) sentFolder(ctx context.Context) (string, error) {
	if r.m.IMAPSentFolder != "" {
		return r.m.IMAPSentFolder, nil
	}
	var opts *imap.ListOptions
	if r.sess.c.Caps().Has(imap.CapSpecialUse) {
		opts = &imap.ListOptions{ReturnSpecialUse: true}
	}
	list, err := r.sess.c.List("", "*", opts).Collect()
	if err != nil {
		return "", opError("listing folders", err)
	}
	folders := imapFolderList(list)
	for _, f := range folders {
		if f.Special == "sent" {
			return f.Name, nil
		}
	}
	for _, f := range folders {
		name := f.Path
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		if slices.Contains(sentNames, strings.ToLower(name)) {
			return f.Name, nil
		}
	}
	return "", nil
}

// openFolder selects a folder read-only.
func (r *imapHistory) openFolder(name string) error {
	if r.open == name {
		return nil
	}
	sd, err := r.sess.c.Select(name, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		r.open = ""
		var refused *imap.Error
		if errors.As(err, &refused) && refused.Code != imap.ResponseCodeUnavailable && refused.Code != imap.ResponseCodeLimit &&
			refused.Code != imap.ResponseCodeInUse {
			return errFolderSkipped{safeError(opError("opening the folder "+name, err))}
		}
		return opError("opening the folder "+name, err)
	}
	r.open, r.sel = name, selectInfo{Validity: sd.UIDValidity, UIDNext: uint32(sd.UIDNext), Exists: sd.NumMessages}
	return nil
}

// bound is the newest UID that is not the live sync's to take in: where it got to in a folder
// it reads, else the folder's last email. ok is false while the live sync has not read the
// folder yet, or has to read it again because its UIDs changed.
func (r *imapHistory) bound(ctx context.Context, folder string) (uid uint32, ok bool, err error) {
	if slices.Contains(r.m.folders(), folder) {
		cur, err := r.s.loadFolderCursor(ctx, r.m, folder)
		if err != nil || cur.validity != int64(r.sel.Validity) {
			return 0, false, err
		}
		return uint32(cur.lastUID), true, nil
	}
	if r.sel.Exists == 0 {
		return 0, true, nil
	}
	uid, err = lastFolderUID(r.sess.c, r.sel)
	if err != nil {
		return 0, false, opError("listing messages", err)
	}
	return uid, true, nil
}

func (r *imapHistory) list(ctx context.Context, folder string, place historyPlace, since *time.Time,
	known func(int64, []string) (map[string]bool, error)) ([]foundMail, historyPlace, error) {
	if err := r.openFolder(folder); err != nil {
		return nil, place, err
	}
	validity := int64(r.sel.Validity)
	if place.Validity != validity {
		place = historyPlace{Validity: validity}
		delete(r.uids, folder)
	}
	uids, searched := r.uids[folder]
	if !searched {
		top, ok, err := r.bound(ctx, folder)
		if err != nil {
			return nil, place, err
		}
		if !ok {
			return nil, place, errHistoryWait{time.Minute}
		}
		if top > 0 {
			var set imap.UIDSet
			set.AddRange(1, imap.UID(top))
			criteria := &imap.SearchCriteria{UID: []imap.UIDSet{set}}
			if since != nil {
				// A day early: the server compares dates without their time zone.
				criteria.Since = since.Add(-24 * time.Hour)
			}
			found, err := r.sess.c.UIDSearch(criteria, nil).Wait()
			if err != nil {
				return nil, place, opError("searching the folder "+folder, err)
			}
			for _, u := range found.AllUIDs() {
				if uint32(u) <= top {
					uids = append(uids, uint32(u))
				}
			}
			slices.SortFunc(uids, func(a, b uint32) int { return int(int64(b) - int64(a)) })
		}
		r.uids[folder] = uids
	}
	if place.Low > 0 {
		i := slices.IndexFunc(uids, func(u uint32) bool { return u < place.Low })
		if i < 0 {
			i = len(uids)
		}
		uids = uids[i:]
	}
	if len(uids) == 0 {
		place.Done = true
		return nil, place, nil
	}
	page := uids[:min(len(uids), historyPage)]
	ids := make([]string, len(page))
	for i, u := range page {
		ids[i] = strconv.FormatUint(uint64(u), 10)
	}
	have, err := known(validity, ids)
	if err != nil {
		return nil, place, err
	}
	var set imap.UIDSet
	for i, u := range page {
		if !have[ids[i]] {
			set.AddNum(imap.UID(u))
		}
	}
	var out []foundMail
	if len(set) > 0 {
		msgs, err := r.sess.c.Fetch(set, &imap.FetchOptions{UID: true, InternalDate: true, RFC822Size: true,
			BodySection: []*imap.FetchItemBodySection{{Specifier: imap.PartSpecifierHeader, Peek: true,
				HeaderFields: []string{"Message-ID", "In-Reply-To", "References", "From", "To", "Cc", "Date", "List-ID"}}}}).Collect()
		if err != nil {
			return nil, place, opError("listing messages", err)
		}
		for _, msg := range msgs {
			out = append(out, r.found(msg))
		}
	}
	place.Low, place.Done = page[len(page)-1], len(page) == len(uids)
	return out, place, nil
}

func (r *imapHistory) found(msg *imapclient.FetchMessageBuffer) foundMail {
	var f foundMail
	if len(msg.BodySection) > 0 {
		f = headerMail(msg.BodySection[0].Bytes)
	}
	f.id, f.size = strconv.FormatUint(uint64(msg.UID), 10), msg.RFC822Size
	f.dated = historyDate(f.dated, msg.InternalDate)
	return f
}

func (r *imapHistory) raw(_ context.Context, h *historyMail) ([]byte, error) {
	if err := r.openFolder(h.Folder); err != nil {
		return nil, err
	}
	if int64(r.sel.Validity) != h.Validity {
		return nil, errHistoryRelist
	}
	uid, err := strconv.ParseUint(h.RemoteID, 10, 32)
	if err != nil {
		return nil, nil
	}
	var set imap.UIDSet
	set.AddNum(imap.UID(uid))
	msgs, err := r.sess.c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
	if err != nil {
		return nil, opError("fetching a message", err)
	}
	for _, msg := range msgs {
		if uint64(msg.UID) == uid && len(msg.BodySection) > 0 {
			return msg.BodySection[0].Bytes, nil
		}
	}
	return nil, nil
}

// Gmail API: the permission that reads the inbox lists it, and the sent mail, by date.

type gmailHistory struct {
	s     *service
	m     *mailboxRow
	until time.Time
}

func (r *gmailHistory) close() {}

func (r *gmailHistory) sentFolder(context.Context) (string, error) { return historySentFolder, nil }

func (r *gmailHistory) list(ctx context.Context, folder string, place historyPlace, since *time.Time,
	known func(int64, []string) (map[string]bool, error)) ([]foundMail, historyPlace, error) {
	label := "INBOX"
	if folder == historySentFolder {
		label = "SENT"
	}
	q := "before:" + strconv.FormatInt(r.until.Unix(), 10)
	if since != nil {
		q += " after:" + strconv.FormatInt(since.Unix()-1, 10)
	}
	v := url.Values{"labelIds": {label}, "q": {q}, "maxResults": {strconv.Itoa(historyGmailPage)}}
	if place.Page != "" {
		v.Set("pageToken", place.Page)
	}
	var page struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := r.s.apiGetJSON(ctx, r.m, "Gmail", resIMAP, r.s.gmailURL("/messages?"+v.Encode()), 4<<20, nil, &page); err != nil {
		return nil, place, err
	}
	ids := make([]string, 0, len(page.Messages))
	for _, msg := range page.Messages {
		if msg.ID != "" {
			ids = append(ids, msg.ID)
		}
	}
	have, err := known(0, ids)
	if err != nil {
		return nil, place, err
	}
	var out []foundMail
	for _, id := range ids {
		if have[id] {
			continue
		}
		f, ok, err := r.found(ctx, id, folder == historySentFolder)
		if err != nil {
			return nil, place, err
		}
		if ok {
			out = append(out, f)
		}
	}
	place.Page, place.Done = page.NextPageToken, page.NextPageToken == ""
	return out, place, nil
}

// found reads one email's headers; ok is false for one that is gone, or is no mail to or from
// the mailbox (a draft, spam).
func (r *gmailHistory) found(ctx context.Context, id string, sent bool) (foundMail, bool, error) {
	v := url.Values{"format": {"metadata"}, "metadataHeaders": {"Message-ID", "In-Reply-To", "References", "From", "To", "Cc", "Date", "List-ID"}}
	var msg struct {
		ThreadID     string   `json:"threadId"`
		LabelIDs     []string `json:"labelIds"`
		InternalDate string   `json:"internalDate"`
		SizeEstimate int64    `json:"sizeEstimate"`
		Payload      struct {
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"payload"`
	}
	err := r.s.apiGetJSON(ctx, r.m, "Gmail", resIMAP, r.s.gmailURL("/messages/"+url.PathEscape(id)+"?"+v.Encode()), 4<<20, nil, &msg)
	if isAPINotFound(err) {
		return foundMail{}, false, nil
	}
	if err != nil {
		return foundMail{}, false, err
	}
	if skipGmail(msg.LabelIDs) && (!sent || slices.Contains(msg.LabelIDs, "DRAFT") || slices.Contains(msg.LabelIDs, "SPAM")) {
		return foundMail{}, false, nil
	}
	var head strings.Builder
	for _, h := range msg.Payload.Headers {
		head.WriteString(h.Name + ": " + strings.NewReplacer("\r", "", "\n", " ").Replace(h.Value) + "\r\n")
	}
	f := headerMail([]byte(head.String() + "\r\n"))
	var received time.Time
	if ms, err := strconv.ParseInt(msg.InternalDate, 10, 64); err == nil {
		received = time.UnixMilli(ms)
	}
	f.id, f.thread, f.size, f.dated = id, msg.ThreadID, msg.SizeEstimate, historyDate(f.dated, received)
	return f, true, nil
}

func (r *gmailHistory) raw(ctx context.Context, h *historyMail) ([]byte, error) {
	var msg struct {
		Raw string `json:"raw"`
	}
	err := r.s.apiGetJSON(ctx, r.m, "Gmail", resIMAP, r.s.gmailURL("/messages/"+url.PathEscape(h.RemoteID)+"?format=raw"), maxRawBytes*4/3+64<<10, nil, &msg)
	if isAPINotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(msg.Raw, "="))
	if err != nil {
		return nil, &apiError{msg: "Gmail returned an unreadable message."}
	}
	return raw, nil
}

// Microsoft Graph: the permission that reads the inbox lists it, and the sent items, by date.

type graphHistory struct {
	s     *service
	m     *mailboxRow
	until time.Time
}

// The MAPI properties that hold an email's In-Reply-To and References, sent mail's included.
const (
	graphInReplyTo  = "String 0x1042"
	graphReferences = "String 0x1039"
)

func (r *graphHistory) close() {}

func (r *graphHistory) sentFolder(context.Context) (string, error) { return historySentFolder, nil }

func (r *graphHistory) list(ctx context.Context, folder string, place historyPlace, since *time.Time,
	known func(int64, []string) (map[string]bool, error)) ([]foundMail, historyPlace, error) {
	target := place.Page
	// The token only ever goes to Graph itself.
	if !strings.HasPrefix(target, r.s.graphBase+"/") {
		name := "inbox"
		if folder == historySentFolder {
			name = "sentitems"
		}
		filter := "receivedDateTime lt " + r.until.UTC().Format(time.RFC3339)
		if since != nil {
			filter = "receivedDateTime ge " + since.UTC().Format(time.RFC3339) + " and " + filter
		}
		target = r.s.graphBase + "/me/mailFolders/" + name + "/messages?$select=id,conversationId,receivedDateTime,sentDateTime,isDraft,internetMessageId,from,toRecipients,ccRecipients" +
			"&$orderby=" + url.QueryEscape("receivedDateTime desc") + "&$top=" + strconv.Itoa(historyGraphPage) + "&$filter=" + url.QueryEscape(filter) +
			"&$expand=" + url.QueryEscape("singleValueExtendedProperties($filter=id eq '"+graphInReplyTo+"' or id eq '"+graphReferences+"')")
	}
	type address struct {
		EmailAddress struct {
			Address string `json:"address"`
		} `json:"emailAddress"`
	}
	var page struct {
		Value []struct {
			ID             string    `json:"id"`
			ConversationID string    `json:"conversationId"`
			Received       time.Time `json:"receivedDateTime"`
			Sent           time.Time `json:"sentDateTime"`
			IsDraft        bool      `json:"isDraft"`
			MessageID      string    `json:"internetMessageId"`
			From           address   `json:"from"`
			To             []address `json:"toRecipients"`
			Cc             []address `json:"ccRecipients"`
			Props          []struct {
				ID    string `json:"id"`
				Value string `json:"value"`
			} `json:"singleValueExtendedProperties"`
		} `json:"value"`
		NextLink string `json:"@odata.nextLink"`
	}
	if err := r.s.apiGetJSON(ctx, r.m, "Microsoft", resGraph, target, 8<<20, map[string]string{"Prefer": graphImmutableIDs}, &page); err != nil {
		return nil, place, err
	}
	ids := make([]string, 0, len(page.Value))
	for _, v := range page.Value {
		ids = append(ids, v.ID)
	}
	have, err := known(0, ids)
	if err != nil {
		return nil, place, err
	}
	var out []foundMail
	for _, v := range page.Value {
		if v.ID == "" || v.IsDraft || have[v.ID] {
			continue
		}
		f := foundMail{id: v.ID, thread: v.ConversationID, emailID: normalizeMsgID(v.MessageID), from: strings.ToLower(v.From.EmailAddress.Address),
			dated: historyDate(v.Sent, v.Received)}
		for _, a := range append(v.To, v.Cc...) {
			if a := strings.ToLower(a.EmailAddress.Address); a != "" {
				f.to = append(f.to, a)
			}
		}
		refs, reply := "", ""
		for _, p := range v.Props {
			switch {
			case strings.EqualFold(p.ID, graphReferences):
				refs = p.Value
			case strings.EqualFold(p.ID, graphInReplyTo):
				reply = p.Value
			}
		}
		f.refs = threadRefs(refs, reply)
		out = append(out, f)
	}
	place.Page = ""
	if strings.HasPrefix(page.NextLink, r.s.graphBase+"/") {
		place.Page = page.NextLink
	}
	place.Done = place.Page == ""
	return out, place, nil
}

func (r *graphHistory) raw(ctx context.Context, h *historyMail) ([]byte, error) {
	raw, err := r.s.apiGet(ctx, r.m, "Microsoft", resGraph, r.s.graphBase+"/me/messages/"+url.PathEscape(h.RemoteID)+"/$value", maxRawBytes, nil)
	if isAPINotFound(err) {
		return nil, nil
	}
	return raw, err
}
