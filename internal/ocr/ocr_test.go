package ocr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake writes a stand-in for tesseract: a shell script with body.
func fake(t *testing.T, body string) *Reader {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "tesseract")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := New(p, "eng, deu")
	if err != nil || r == nil {
		t.Fatalf("new: %v", err)
	}
	return r
}

var picture = append([]byte("\x89PNG\r\n\x1a\n"), []byte("invoice 42")...)

func TestArguments(t *testing.T) {
	r := fake(t, `printf '%s\n' "$@"`)
	got, err := r.Read(context.Background(), picture)
	if err != nil {
		t.Fatal(err)
	}
	// Input on stdin, output on stdout, the languages: no file name, nothing else.
	if got != "stdin\nstdout\n-l\neng+deu" {
		t.Fatalf("args %q", got)
	}
}

func TestNoEnvironment(t *testing.T) {
	t.Setenv("OD_OCR_TEST_SECRET", "s3cret-value")
	r := fake(t, "export -p")
	got, err := r.Read(context.Background(), picture)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "s3cret") || strings.Contains(got, "OD_OCR_TEST_SECRET") || strings.Contains(got, "PATH=") {
		t.Fatalf("environment leaked: %q", got)
	}
}

func TestStdin(t *testing.T) {
	r := fake(t, "cat")
	got, err := r.Read(context.Background(), picture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "invoice 42") || strings.ContainsAny(got, "\x1a\r") {
		t.Fatalf("stdin %q", got)
	}
	if _, err := r.Read(context.Background(), []byte("<svg/>")); !errors.Is(err, ErrNotPNG) {
		t.Fatalf("not png: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	r := fake(t, "sleep 10")
	r.timeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := r.Read(context.Background(), picture); !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Read(ctx, picture); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestFailure(t *testing.T) {
	r := fake(t, "echo partial; exit 3")
	if _, err := r.Read(context.Background(), picture); !errors.Is(err, ErrFailed) {
		t.Fatalf("got %v", err)
	}
	var none *Reader
	if _, err := none.Read(context.Background(), picture); !errors.Is(err, ErrUnavailable) || none.Available() {
		t.Fatalf("nil reader: %v", err)
	}
}

func TestBoundedOutput(t *testing.T) {
	r := fake(t, `i=0; while [ $i -lt 4000 ]; do printf '%s\n' "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"; i=$((i+1)); done`)
	got, err := r.Read(context.Background(), picture)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > MaxOutput || len(got) < MaxOutput/2 {
		t.Fatalf("output %d bytes", len(got))
	}
}

func TestConcurrency(t *testing.T) {
	r := fake(t, "sleep 0.3")
	start := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Read(context.Background(), picture); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	// Four readings, two at a time: two rounds at least.
	if d := time.Since(start); d < 550*time.Millisecond {
		t.Fatalf("four readings in %v", d)
	}
}

func TestNew(t *testing.T) {
	if r, err := New("off", ""); r != nil || err != nil {
		t.Fatalf("off: %v %v", r, err)
	}
	if _, err := New("/nonexistent/tesseract", ""); err == nil {
		t.Fatal("a named program that is not there")
	}
	t.Setenv("PATH", t.TempDir())
	if r, err := New("", ""); r != nil || err != nil {
		t.Fatalf("none on PATH: %v %v", r, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tesseract"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	r, err := New("", "")
	if err != nil || r == nil || r.langs != DefaultLangs || !filepath.IsAbs(r.path) {
		t.Fatalf("on PATH: %+v %v", r, err)
	}
	if _, err := New(filepath.Join(dir, "tesseract"), "-psm 0"); err == nil {
		t.Fatal("languages that look like a flag")
	}
}

func TestValidLangs(t *testing.T) {
	for in, want := range map[string]string{"eng": "eng", "eng+deu": "eng+deu", "eng, fra": "eng+fra", "chi_sim+script/Latin": "chi_sim+script/Latin", "eng+": "eng"} {
		if got, ok := ValidLangs(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "-l", "eng;rm", "../eng", "e", "ab+cd+ef+gh+ij+kl+mn+op+qr"} {
		if got, ok := ValidLangs(in); ok {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestTidy(t *testing.T) {
	in := "  Order   #1042\r\n\tTotal: $25\x00​\n\n\n\nThanks\f\n\xff"
	if got := Tidy(in); got != "Order #1042\nTotal: $25\n\nThanks" {
		t.Fatalf("%q", got)
	}
	if Tidy("\n \f\n") != "" {
		t.Fatal("blank")
	}
}
