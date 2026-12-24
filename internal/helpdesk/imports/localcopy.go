package imports

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// An import's first run may keep a local copy of what it read from the source, under
// DATA_DIR/imports/<import id>, so a resumed run doesn't ask the source again
// (source.Options.CacheDir). The copy goes when the import completes, is canceled or
// undone, and the sweep removes any copy whose import can no longer resume.

// copyDir is the local copy's directory for import id ("" when copies are off).
func (s *Service) copyDir(id uuid.UUID) string {
	if s.CopyRoot == "" {
		return ""
	}
	return filepath.Join(s.CopyRoot, id.String())
}

// dropCopy deletes import id's local copy, if any.
func (s *Service) dropCopy(id uuid.UUID) {
	if d := s.copyDir(id); d != "" {
		if err := os.RemoveAll(d); err != nil {
			slog.Warn("imports: remove local copy", "import", id, "err", err)
		}
	}
}

// sweepCopies removes every local copy whose import is gone or can no longer resume: one
// that isn't running, paused or failed, or has lost its credentials.
func (s *Service) sweepCopies(ctx context.Context) error {
	if s.CopyRoot == "" {
		return nil
	}
	ents, err := os.ReadDir(s.CopyRoot)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var found []uuid.UUID
	for _, e := range ents {
		if id, err := uuid.Parse(e.Name()); err == nil && e.IsDir() {
			found = append(found, id)
		}
	}
	if len(found) == 0 {
		return nil
	}
	keep, err := pgxCollect[uuid.UUID](s.d.DB.Pool.Query(ctx, `SELECT id FROM imports WHERE id = ANY($1)
		AND status IN ('running', 'paused', 'failed') AND credentials_enc IS NOT NULL`, found))
	if err != nil {
		return err
	}
	kept := make(map[uuid.UUID]bool, len(keep))
	for _, id := range keep {
		kept[id] = true
	}
	for _, id := range found {
		if !kept[id] {
			s.dropCopy(id)
		}
	}
	return nil
}
