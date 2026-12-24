package front

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A first import of a large Front account runs for hours at Front's pace, and a run that
// stops (a restart, a deploy, Front not answering) would ask Front again for what it had
// already read. With Options.CacheDir set, what a conversation is made of (its listing
// page, messages, comments, inboxes, files and each email's raw headers) and a contact's
// notes are saved there as they are read, and a resumed run reads them from the copy
// instead. Everything else (the account, inboxes, teammates, counts, events) is always
// fetched fresh. The import service deletes the copy when the import ends.

// Files are rw for the owner only.
const (
	copyFileMode = 0o600
	copyDirMode  = 0o700
)

// entry is one saved answer: <key>.json next to <key>.body.
type entry struct {
	URL string `json:"url"`
	// Accept is set for an answer that is not JSON (an email's raw copy).
	Accept    string      `json:"accept,omitempty"`
	Status    int         `json:"status"`
	Header    http.Header `json:"header"`
	FetchedAt time.Time   `json:"fetched_at"`
	Size      int64       `json:"size"`
}

// keptHeaders are the headers a saved answer keeps.
var keptHeaders = []string{"Content-Type", "Content-Disposition", "Content-Length", "Location"}

// localCopy is a read-through copy in front of the paced transport.
type localCopy struct {
	dir  string
	next http.RoundTripper
	// apiHost is the API's host:port (Options.BaseURL in tests).
	apiHost string
}

// rawEmail is the Accept that asks Front for an email's raw copy.
const rawEmail = "message/rfc822"

var rawPath = regexp.MustCompile(`^/messages/msg_[^/]+$`)

// headerRequest says r asks for an email's raw copy, to read its threading headers.
func headerRequest(r *http.Request) bool {
	return rawPath.MatchString(r.URL.Path) && strings.EqualFold(strings.TrimSpace(r.Header.Get("Accept")), rawEmail)
}

// accept tells r's answer apart from another to the same URL: "" for JSON.
func accept(r *http.Request) string {
	if headerRequest(r) {
		return rawEmail
	}
	return ""
}

// copyKey names the answer to GET u with the given accept ("" = JSON).
func copyKey(u, accept string) string {
	k := "GET " + u
	if accept != "" {
		k += "\nAccept: " + accept
	}
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:])
}

func (c *localCopy) paths(u, accept string) (meta, body string) {
	k := copyKey(u, accept)
	d := filepath.Join(c.dir, k[:2])
	return filepath.Join(d, k+".json"), filepath.Join(d, k+".body")
}

// storable says an answer belongs in the copy: not a refusal of the token or the pace,
// and not the source failing.
func storable(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return false
	}
	return status < 500
}

// The copy serves what a conversation is made of and a contact's notes. The rest (account,
// inboxes, teammates, contact listings, events: a few dozen pages) is always fetched.
var (
	listPath     = regexp.MustCompile(`^/inboxes/[^/]+/conversations$`)
	partPath     = regexp.MustCompile(`^/conversations/[^/]+/(messages|comments|inboxes)$`)
	downloadPath = regexp.MustCompile(`/download/`)
	notesPath    = regexp.MustCompile(`^/contacts/[^/]+/notes$`)
)

// cacheable says the copy may answer r: a GET for a conversation's parts on Front's API,
// or any GET off it (the storage a download link redirects to).
func (c *localCopy) cacheable(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	h := r.URL.Hostname()
	if !frontHost(h) && !strings.EqualFold(r.URL.Host, c.apiHost) {
		return true
	}
	p := r.URL.Path
	return listPath.MatchString(p) || partPath.MatchString(p) || downloadPath.MatchString(p) || notesPath.MatchString(p) ||
		headerRequest(r)
}

func (c *localCopy) RoundTrip(r *http.Request) (*http.Response, error) {
	if !c.cacheable(r) {
		return c.next.RoundTrip(r)
	}
	u := r.URL.String()
	if resp, ok := c.read(r, u); ok {
		return resp, nil
	}
	resp, err := c.next.RoundTrip(r)
	if err != nil || !storable(resp.StatusCode) {
		return resp, err
	}
	return c.write(r, u, resp)
}

// read answers from the copy; a missing or half-written entry is a miss.
func (c *localCopy) read(r *http.Request, u string) (*http.Response, bool) {
	metaPath, bodyPath := c.paths(u, accept(r))
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, false
	}
	var e entry
	if json.Unmarshal(raw, &e) != nil || e.URL != u || e.Accept != accept(r) {
		return nil, false
	}
	f, err := os.Open(bodyPath)
	if err != nil {
		return nil, false
	}
	h := http.Header{}
	for k, v := range e.Header {
		h[k] = v
	}
	return &http.Response{Status: strconv.Itoa(e.Status) + " " + http.StatusText(e.Status), StatusCode: e.Status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: h, Body: f, ContentLength: e.Size, Request: r}, true
}

// write saves the answer (body first, then its entry, each by rename, so a crash leaves
// a miss and never half an answer) and returns it read back from the copy.
func (c *localCopy) write(r *http.Request, u string, resp *http.Response) (*http.Response, error) {
	defer resp.Body.Close()
	metaPath, bodyPath := c.paths(u, accept(r))
	dir := filepath.Dir(metaPath)
	if err := os.MkdirAll(dir, copyDirMode); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".body-*")
	if err != nil {
		return nil, err
	}
	var body io.Reader = resp.Body
	if headerRequest(r) && resp.StatusCode == http.StatusOK {
		// Only the header block is ever read; the rest can be a large attachment.
		body, err = headerBlock(resp.Body)
		if err != nil {
			tmp.Close()
			_ = os.Remove(tmp.Name())
			return nil, err
		}
	}
	n, err := io.Copy(tmp, body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), copyFileMode)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), bodyPath)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	e := entry{URL: u, Accept: accept(r), Status: resp.StatusCode, Header: http.Header{}, FetchedAt: time.Now().UTC(), Size: n}
	for _, k := range keptHeaders {
		if v := resp.Header.Values(k); len(v) > 0 {
			e.Header[k] = v
		}
	}
	e.Header.Set("Content-Length", strconv.FormatInt(n, 10))
	raw, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(metaPath, raw); err != nil {
		return nil, err
	}
	out, ok := c.read(r, u)
	if !ok {
		return nil, errors.New("front copy: an answer just saved could not be read back")
	}
	// Front's rate limit headers still steer the pacer.
	for _, k := range []string{"X-Ratelimit-Remaining", "X-Ratelimit-Reset", "Retry-After"} {
		if v := resp.Header.Get(k); v != "" {
			out.Header.Set(k, v)
		}
	}
	return out, nil
}

// headerBlock reads an email up to and including the blank line that ends its headers, at
// most maxHeaderBytes.
func headerBlock(r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(io.LimitReader(r, maxHeaderBytes))
	var out bytes.Buffer
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			out.Write(line)
			continue
		}
		out.Write(line)
		if err == io.EOF {
			return &out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			return &out, nil
		}
	}
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), copyFileMode)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
