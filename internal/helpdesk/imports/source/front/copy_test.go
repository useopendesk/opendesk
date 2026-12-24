package front

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/useopendesk/opendesk/internal/helpdesk/imports/source"
)

// All fixtures are made up.

// withCopy is a Front source on f's server that keeps its local copy in dir.
func withCopy(t *testing.T, f *fake, dir string) *front {
	t.Helper()
	s, err := New(source.Credentials{"token": fixtureCred}, source.Options{Dev: true, BaseURL: f.url, CacheDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return s.(*front)
}

// firstRun reads what an import's first run reads of cnv_1, and returns it in short.
func firstRun(t *testing.T, s *front, f *fake) string {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	tk := firstTicket(t, s)
	if err := s.Load(ctx, &tk); err != nil {
		t.Fatal(err)
	}
	th, err := s.Threading(ctx, "msg_1")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := s.Download(ctx, source.Attachment{URL: f.url + "/messages/msg_2/download/fil_2r"})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	file, _ := io.ReadAll(rc)
	var msgs []string
	for _, m := range tk.Messages {
		msgs = append(msgs, m.ID+":"+m.Text)
	}
	return fmt.Sprint(tk.ID, msgs, th.MessageID, string(file))
}

func (f *fake) hitsOf(paths ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range paths {
		n += f.hits[p]
	}
	return n
}

// What a conversation is made of comes from the copy on a resumed run; the account is
// still asked for.
func TestCopyAnswersAResumedRun(t *testing.T) {
	f, _ := setup(t)
	dir := t.TempDir()
	first := firstRun(t, withCopy(t, f, dir), f)

	parts := []string{"/inboxes/inb_a/conversations", "/conversations/cnv_1/messages", "/conversations/cnv_1/comments",
		"/conversations/cnv_1/inboxes", "/messages/msg_1", "/messages/msg_2/download/fil_2r"}
	read, me := f.hitsOf(parts...), f.hitsOf("/me")
	if read == 0 {
		t.Fatal("the first run read nothing from Front")
	}
	again := firstRun(t, withCopy(t, f, dir), f)
	if again != first {
		t.Errorf("resumed run read %s\nfirst run read  %s", again, first)
	}
	if n := f.hitsOf(parts...); n != read {
		t.Errorf("resumed run asked Front again: %d requests, then %d", read, n)
	}
	if f.hitsOf("/me") == me {
		t.Error("resumed run took the account from the copy")
	}

	// Only the owner can read the copy, and an email keeps only its headers.
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm() != copyFileMode {
			t.Errorf("%s is %v", p, info.Mode().Perm())
		}
		b, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(b), "Message-ID: <a1.bob@mail.example>") && strings.Contains(string(b), "\r\n\r\nIt broke") {
			t.Errorf("%s keeps the email's body", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A refusal is not kept: the next ask goes to Front.
func TestCopyKeepsNoRefusal(t *testing.T) {
	f, _ := setup(t)
	s := withCopy(t, f, t.TempDir())
	f.rawLimited = true
	if _, err := s.Threading(context.Background(), "msg_1"); err == nil {
		t.Fatal("a rate limit was not passed on")
	}
	f.mu.Lock()
	f.rawLimited = false
	f.mu.Unlock()
	if _, err := s.Threading(context.Background(), "msg_1"); err != nil {
		t.Fatalf("after the rate limit: %v", err)
	}
	if _, err := s.Threading(context.Background(), "msg_1"); err != nil {
		t.Fatal(err)
	}
	if n := f.hitsOf("/messages/msg_1"); n != 2 {
		t.Errorf("Front was asked %d times, want 2 (the refusal, then once)", n)
	}
}

// A half-written entry is a miss.
func TestCopyRereadsABrokenEntry(t *testing.T) {
	f, _ := setup(t)
	dir := t.TempDir()
	if _, err := withCopy(t, f, dir).Threading(context.Background(), "msg_1"); err != nil {
		t.Fatal(err)
	}
	metas, _ := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if len(metas) != 1 {
		t.Fatalf("entries = %v", metas)
	}
	if err := os.WriteFile(metas[0], []byte(`{"url":`), copyFileMode); err != nil {
		t.Fatal(err)
	}
	th, err := withCopy(t, f, dir).Threading(context.Background(), "msg_1")
	if err != nil || th.MessageID != "<a1.bob@mail.example>" {
		t.Fatalf("threading = %+v, %v", th, err)
	}
	if n := f.hitsOf("/messages/msg_1"); n != 2 {
		t.Errorf("Front was asked %d times, want 2", n)
	}
}
