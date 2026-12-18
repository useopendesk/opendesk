package imports

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/useopendesk/opendesk/internal/helpdesk/imports/source"
	"github.com/useopendesk/opendesk/internal/ids"
)

// The first run gets a local copy, a sync reads the source as it is, the copy goes when
// the import completes, and the sweep removes copies no import can resume from.
func TestLocalCopy(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	e.s.CopyRoot = root
	var mu sync.Mutex
	var dirs []string
	inner := e.s.Factories[Zendesk]
	e.s.Factories[Zendesk] = func(c source.Credentials, o source.Options) (source.Source, error) {
		mu.Lock()
		dirs = append(dirs, o.CacheDir)
		mu.Unlock()
		if o.CacheDir != "" {
			// What a source keeping a copy leaves behind.
			if err := os.MkdirAll(o.CacheDir, 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(o.CacheDir, "page"), []byte("{}"), 0o600); err != nil {
				return nil, err
			}
		}
		return inner(c, o)
	}

	x := e.start(t, e.zendeskBody())
	own := filepath.Join(root, x.ID.String())
	// Starting signs in with no copy; only the runs count.
	dirs = nil
	if done := e.drive(t, x.ID); done.Status != StatusCompleted {
		t.Fatalf("import %s %s", done.Status, done.LastError)
	}
	if len(dirs) == 0 {
		t.Fatal("the first run built no source")
	}
	for _, d := range dirs {
		if d != own {
			t.Fatalf("first run copy dirs = %v, want %s", dirs, own)
		}
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Errorf("copy after the import completed: %v", err)
	}

	dirs = nil
	e.Do("POST", "/v1/imports/"+x.ID.String()+"/sync", e.admin, nil).Want(t, 200)
	if done := e.drive(t, x.ID); done.Status != StatusCompleted {
		t.Fatalf("sync %s %s", done.Status, done.LastError)
	}
	if len(dirs) == 0 {
		t.Fatal("the sync built no source")
	}
	for _, d := range dirs {
		if d != "" {
			t.Fatalf("a sync kept a copy in %s", d)
		}
	}

	// A paused import keeps its copy; one for no import, or one that ended, goes.
	orphan, other := filepath.Join(root, ids.New().String()), filepath.Join(root, "not-an-import")
	for _, d := range []string{own, orphan, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.Exec(`UPDATE imports SET status = 'paused' WHERE id = $1`, x.ID)
	if err := e.s.sweep(e.Ctx); err != nil {
		t.Fatal(err)
	}
	for d, want := range map[string]bool{own: true, orphan: false, other: true} {
		if _, err := os.Stat(d); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", filepath.Base(d), err == nil, want)
		}
	}
	e.Exec(`UPDATE imports SET status = 'completed' WHERE id = $1`, x.ID)
	if err := e.s.sweep(e.Ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Errorf("copy of a completed import after the sweep: %v", err)
	}
}
