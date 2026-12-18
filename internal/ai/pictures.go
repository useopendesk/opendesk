package ai

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/useopendesk/opendesk/internal/db"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/images"
	"github.com/useopendesk/opendesk/internal/ocr"
)

// Pictures visitors send the chat agent (contracts/agent.md "Pictures"). settings.ai.widget_images
// says how a reply reads them: the model sees the latest few (vision), gets the text this
// instance's OCR program reads in them, without them leaving the server (ocr), or knows only
// their file names from the conversation (off). A way the instance or the model cannot offer
// steps down: vision to ocr, ocr to file names.

const (
	// visionPictures and ocrPictures are how many of a conversation's latest pictures a reply reads.
	visionPictures = 3
	ocrPictures    = 6
	// pictureTextChars bounds the text of one picture in a prompt, storedTextChars what is kept.
	pictureTextChars = 3000
	storedTextChars  = 20000
	// pictureQueryChars bounds what the newest pictures add to the retrieval query.
	pictureQueryChars = 1000
)

// pictureTypes are the stored types read; the bytes are sniffed and decoded again.
var pictureTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// WithOCR replaces the OCR reader (tests); nil turns OCR off.
func (s *Service) WithOCR(r *ocr.Reader) *Service {
	s.ocr = r
	return s
}

// OCRAvailable reports whether the instance reads text in pictures.
func (s *Service) OCRAvailable() bool { return s != nil && s.ocr.Available() }

// seesPictures reports whether model, on rt, takes pictures as input: Claude models always
// do; on OpenRouter the catalog says (a Claude model when it is out of reach); an
// OpenAI-compatible endpoint does when the instance says so (AI_VISION), a workspace's own
// such endpoint never.
func (s *Service) seesPictures(ctx context.Context, rt *route, model string) bool {
	if rt == nil || rt.p == nil || model == "" {
		return false
	}
	switch rt.p.Name() {
	case "anthropic":
		return true
	case "openrouter":
		var info map[string]ModelInfo
		if rt.own {
			info, _ = s.ownCatalog(ctx, rt)
		} else {
			info = s.catalogInfo(ctx)
		}
		if m, ok := info[model]; ok {
			return m.vision
		}
		return strings.HasPrefix(model, "anthropic/claude")
	case "openai":
		return !rt.own && s.d.Cfg.AIVision
	}
	return false
}

// widgetSeesPictures reports whether the workspace's chat agent model takes pictures.
func (s *Service) widgetSeesPictures(ctx context.Context, wid uuid.UUID, set hd.AISettings) bool {
	if !s.Enabled() {
		return false
	}
	rt, err := s.routeFor(ctx, wid)
	if err != nil {
		return false
	}
	return s.seesPictures(ctx, rt, s.tierModelOn(ctx, rt, set, tierWidget))
}

// pictureMode is how a chat reply reads pictures: the workspace's choice, stepped down to
// what the model and the instance offer.
func (s *Service) pictureMode(ctx context.Context, wid uuid.UUID, set hd.AISettings) string {
	mode := set.WidgetImages
	if mode == hd.WidgetImagesVision && !s.widgetSeesPictures(ctx, wid, set) {
		mode = hd.WidgetImagesOCR
	}
	if mode == hd.WidgetImagesOCR && !s.OCRAvailable() {
		mode = hd.WidgetImagesOff
	}
	return mode
}

// visitorPicture is a picture the visitor sent in a conversation.
type visitorPicture struct {
	ID        uuid.UUID
	MessageID uuid.UUID
	Filename  string
	Key       string
	SentAt    time.Time
}

// visitorPictures returns the latest n pictures the visitor sent in the conversation, oldest
// first: PNG, JPEG, GIF and WebP files on the customer's public replies of the ticket, in
// its workspace, within images.MaxReadBytes. SVG, PDF and other files are never among them.
func visitorPictures(ctx context.Context, q db.Querier, wid, tid uuid.UUID, n int) ([]visitorPicture, error) {
	rows, err := q.Query(ctx, `SELECT a.id, m.id, a.filename, a.storage_key, m.created_at FROM attachments a
		JOIN messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND m.ticket_id = $2 AND m.kind = 'reply' AND m.direction = 'inbound'
		AND m.thread_id IS NULL AND m.deleted_at IS NULL
		AND lower(split_part(a.content_type, ';', 1)) = ANY($3) AND a.size_bytes BETWEEN 1 AND $4
		ORDER BY m.created_at DESC, a.created_at DESC, a.id DESC LIMIT $5`, wid, tid, pictureTypes, images.MaxReadBytes, n)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (visitorPicture, error) {
		var p visitorPicture
		err := r.Scan(&p.ID, &p.MessageID, &p.Filename, &p.Key, &p.SentAt)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

// pictureAttrs name a picture in a prompt: its number, file name and when it was sent.
func pictureAttrs(n int, p visitorPicture) []string {
	return []string{"n", strconv.Itoa(n), "file", p.Filename, "sent", p.SentAt.UTC().Format("2006-01-02 15:04 UTC")}
}

// addPictures gives a chat reply the conversation's pictures as the workspace reads them.
// burst are the visitor's messages since the agent's last reply: text read in their pictures
// joins the retrieval query. The email agent, the playground, tests and the handoff line
// read none. A picture that cannot be read is left out; nothing here stops the reply.
func (s *Service) addPictures(ctx context.Context, in *agentInput, burst []uuid.UUID) {
	if in.ticketID == nil || in.email != nil || in.playground || in.handOver || in.needsHuman || in.feature != "answer" {
		return
	}
	switch s.pictureMode(ctx, in.wid, in.set) {
	case hd.WidgetImagesVision:
		in.images = s.picturesToSee(ctx, in.wid, *in.ticketID)
	case hd.WidgetImagesOCR:
		var query string
		in.pictures, query = s.picturesToRead(ctx, in.wid, *in.ticketID, burst)
		if query != "" {
			in.query = clip(strings.TrimSpace(in.query+"\n"+query), 2000)
		}
	}
}

// loadPicture reads a stored picture's bytes, at most images.MaxReadBytes.
func (s *Service) loadPicture(ctx context.Context, p visitorPicture) ([]byte, error) {
	rc, err := s.d.Storage.Get(ctx, p.Key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return images.ReadLimited(rc, images.MaxReadBytes)
}

// picturesToSee prepares the conversation's latest pictures for a model that sees them.
func (s *Service) picturesToSee(ctx context.Context, wid, tid uuid.UUID) []ChatImage {
	pics, err := visitorPictures(ctx, s.d.DB.Pool, wid, tid, visionPictures)
	if err != nil {
		s.d.Log.Warn("agent pictures", "ticket_id", tid, "err", err)
		return nil
	}
	var out []ChatImage
	for _, p := range pics {
		b, err := s.loadPicture(ctx, p)
		if err != nil {
			s.d.Log.Info("agent picture unavailable", "attachment_id", p.ID, "err", err)
			continue
		}
		r, err := images.PrepareReading(ctx, b, images.ForModel)
		if err != nil {
			s.d.Log.Info("agent picture unreadable", "attachment_id", p.ID, "err", err)
			continue
		}
		label := block("picture", pictureAttrs(len(out)+1, p), "The visitor sent the image that follows.")
		out = append(out, ChatImage{Label: label, MediaType: r.MediaType, Data: r.Data, Width: r.Width, Height: r.Height})
	}
	return out
}

// pictureReading is what OCR read in one picture.
type pictureReading struct {
	text     string
	readable bool
}

// picturesToRead returns the text OCR reads in the conversation's latest pictures as a
// <pictures> block, and the text of those in the burst messages for the retrieval query.
// Each picture is read once: what was read is stored (ai_picture_readings).
func (s *Service) picturesToRead(ctx context.Context, wid, tid uuid.UUID, burst []uuid.UUID) (string, string) {
	pics, err := visitorPictures(ctx, s.d.DB.Pool, wid, tid, ocrPictures)
	if err == nil && len(pics) == 0 {
		return "", ""
	}
	var got map[uuid.UUID]pictureReading
	if err == nil {
		got, err = s.storedReadings(ctx, wid, pics)
	}
	if err != nil {
		s.d.Log.Warn("agent pictures", "ticket_id", tid, "err", err)
		return "", ""
	}
	var missing []visitorPicture
	for _, p := range pics {
		if _, ok := got[p.ID]; !ok {
			missing = append(missing, p)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range missing {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, ok := s.readPicture(ctx, wid, p)
			if ok {
				mu.Lock()
				got[p.ID] = r
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var parts []string
	var query []string
	for _, p := range pics {
		r, ok := got[p.ID]
		if !ok {
			continue
		}
		body := "(no text could be read in this picture)"
		if r.readable && r.text != "" {
			body = clip(r.text, pictureTextChars)
			if slices.Contains(burst, p.MessageID) {
				query = append(query, r.text)
			}
		}
		parts = append(parts, block("picture_text", pictureAttrs(len(parts)+1, p), untrusted(body)))
	}
	if len(parts) == 0 {
		return "", ""
	}
	note := "Text read in the latest pictures the visitor sent, by an OCR program: it may hold reading mistakes."
	return block("pictures", nil, note+"\n"+strings.Join(parts, "\n")), clip(strings.Join(query, "\n"), pictureQueryChars)
}

// storedReadings returns what was read before in pics.
func (s *Service) storedReadings(ctx context.Context, wid uuid.UUID, pics []visitorPicture) (map[uuid.UUID]pictureReading, error) {
	ids := make([]uuid.UUID, 0, len(pics))
	for _, p := range pics {
		ids = append(ids, p.ID)
	}
	rows, err := s.d.DB.Pool.Query(ctx, `SELECT attachment_id, text, readable FROM ai_picture_readings
		WHERE workspace_id = $1 AND attachment_id = ANY($2)`, wid, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]pictureReading{}
	for rows.Next() {
		var id uuid.UUID
		var r pictureReading
		if err := rows.Scan(&id, &r.text, &r.readable); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// readPicture reads one picture's text with OCR, masks card numbers and stores the result,
// a picture nothing could be read in included. ok is false when it could not be tried
// (the file is out of reach, the reply was cancelled): it is tried again next time.
func (s *Service) readPicture(ctx context.Context, wid uuid.UUID, p visitorPicture) (pictureReading, bool) {
	b, err := s.loadPicture(ctx, p)
	if err != nil {
		s.d.Log.Info("agent picture unavailable", "attachment_id", p.ID, "err", err)
		return pictureReading{}, false
	}
	var r pictureReading
	prepared, err := images.PrepareReading(ctx, b, images.ForOCR)
	if err == nil {
		r.text, err = s.ocr.Read(ctx, prepared.Data)
	}
	switch {
	case ctx.Err() != nil:
		return pictureReading{}, false
	case errors.Is(err, ocr.ErrUnavailable):
		return pictureReading{}, false
	case err != nil:
		s.d.Log.Info("agent picture unreadable", "attachment_id", p.ID, "err", err)
		r = pictureReading{}
	default:
		r.text, r.readable = clip(maskCards(r.text), storedTextChars), true
	}
	if _, err := s.d.DB.Pool.Exec(context.WithoutCancel(ctx), `INSERT INTO ai_picture_readings (attachment_id, workspace_id, text, readable)
		SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM attachments WHERE id = $1 AND workspace_id = $2)
		ON CONFLICT (attachment_id) DO NOTHING`, p.ID, wid, r.text, r.readable); err != nil {
		s.d.Log.Warn("store picture reading", "attachment_id", p.ID, "err", err)
	}
	return r, true
}

// cardLike is 13 to 19 digits, single spaces or hyphens allowed between them.
var cardLike = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)

// maskCards replaces payment card numbers (13 to 19 digits passing the Luhn check) with
// "[card number ending 1234]".
func maskCards(s string) string {
	return cardLike.ReplaceAllStringFunc(s, func(m string) string {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m)
		if len(digits) < 13 || len(digits) > 19 || !luhn(digits) {
			return m
		}
		return "[card number ending " + digits[len(digits)-4:] + "]"
	})
}

// luhn reports whether a string of digits passes the Luhn check.
func luhn(digits string) bool {
	sum, double := 0, false
	for i := len(digits) - 1; i >= 0; i-- {
		n := int(digits[i] - '0')
		if double {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}
