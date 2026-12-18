// Package ocr reads the text in a picture with tesseract, on this server: the picture never
// leaves it (contracts/agent.md "Pictures"). The program gets a PNG that internal/images
// encoded (images.PrepareReading), on stdin, and answers on stdout: no shell, no file name,
// none of this process's environment. At most two run at once, each for at most 20 seconds
// and 64 KB of output.
package ocr

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Limits on one reading.
const (
	Timeout     = 20 * time.Second
	MaxOutput   = 64 << 10
	Concurrency = 2
	// DefaultLangs is the tesseract language when OCR_LANGS is unset.
	DefaultLangs = "eng"
)

var (
	// ErrUnavailable means the instance has no OCR program.
	ErrUnavailable = errors.New("ocr: not available")
	// ErrNotPNG means the input is not a PNG: only images.PrepareReading output is read.
	ErrNotPNG = errors.New("ocr: input is not a PNG")
	// ErrTimeout means the program did not finish within Timeout.
	ErrTimeout = errors.New("ocr: timed out")
	// ErrFailed means the program failed.
	ErrFailed = errors.New("ocr: reading failed")
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Reader runs the OCR program. A nil Reader reads nothing (ErrUnavailable).
type Reader struct {
	path    string
	langs   string
	slots   chan struct{}
	timeout time.Duration
	maxOut  int
}

// New returns the reader for OCR_TESSERACT and OCR_LANGS. setting "off" turns OCR off (nil,
// nil); "" looks for tesseract on PATH and is off without one (nil, nil); anything else is
// the program's path, which must be there (an error otherwise). langs is tesseract's -l
// value (ValidLangs); "" means DefaultLangs.
func New(setting, langs string) (*Reader, error) {
	setting = strings.TrimSpace(setting)
	if strings.EqualFold(setting, "off") {
		return nil, nil
	}
	if langs == "" {
		langs = DefaultLangs
	}
	l, ok := ValidLangs(langs)
	if !ok {
		return nil, errors.New("ocr: OCR_LANGS must be tesseract language names joined with +, such as eng+deu")
	}
	named := setting != ""
	if !named {
		setting = "tesseract"
	}
	path, err := exec.LookPath(setting)
	if err != nil {
		if named {
			return nil, errors.New("ocr: OCR_TESSERACT is not an executable program")
		}
		return nil, nil
	}
	if path, err = filepath.Abs(path); err != nil {
		return nil, errors.New("ocr: OCR_TESSERACT is not an executable program")
	}
	return &Reader{path: path, langs: l, slots: make(chan struct{}, Concurrency), timeout: Timeout, maxOut: MaxOutput}, nil
}

// Available reports whether r reads pictures.
func (r *Reader) Available() bool { return r != nil }

// langName is one tesseract language or script model: eng, chi_sim, script/Latin.
var langName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{1,31}(/[A-Za-z][A-Za-z0-9_]{1,31})?$`)

// ValidLangs normalizes OCR_LANGS (names joined with + or commas) to tesseract's -l form.
func ValidLangs(s string) (string, bool) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '+' || r == ',' || unicode.IsSpace(r) })
	if len(parts) == 0 || len(parts) > 8 {
		return "", false
	}
	for _, p := range parts {
		if !langName.MatchString(p) {
			return "", false
		}
	}
	return strings.Join(parts, "+"), true
}

// Read returns the text tesseract reads in a PNG, tidied (Tidy). It waits for a free slot
// as long as ctx allows.
func (r *Reader) Read(ctx context.Context, png []byte) (string, error) {
	if r == nil {
		return "", ErrUnavailable
	}
	if !bytes.HasPrefix(png, pngSignature) {
		return "", ErrNotPNG
	}
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-r.slots }()
	run, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cmd := exec.CommandContext(run, r.path, "stdin", "stdout", "-l", r.langs)
	cmd.Env = []string{} // nothing of this process's environment, its secrets included
	cmd.Stdin = bytes.NewReader(png)
	out := &capped{max: r.maxOut}
	cmd.Stdout = out
	cmd.WaitDelay = time.Second // a child left holding the pipe cannot hold the reading
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case errors.Is(run.Err(), context.DeadlineExceeded):
			return "", ErrTimeout
		}
		return "", ErrFailed
	}
	return Tidy(out.buf.String()), nil
}

// capped keeps the first max bytes written to it and drops the rest.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// Tidy turns OCR output into plain lines: valid UTF-8, no control or invisible characters,
// one space between words, at most one blank line between blocks.
func Tidy(s string) string {
	s = strings.ToValidUTF8(s, "")
	var lines []string
	gap := false
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		ln = strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
				return -1
			}
			return r
		}, ln)
		ln = strings.Join(strings.Fields(ln), " ")
		if ln == "" {
			gap = len(lines) > 0
			continue
		}
		if gap {
			lines = append(lines, "")
			gap = false
		}
		lines = append(lines, ln)
	}
	return strings.Join(lines, "\n")
}
