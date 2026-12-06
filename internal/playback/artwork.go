package playback

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

// ArtworkStore is the subset of the generated queries the artwork route needs.
type ArtworkStore interface {
	GetAssetArtwork(ctx context.Context, itemID uuid.UUID) (*string, error)
}

// Artwork serves the square cover the transcoder extracted for each item.
type Artwork struct {
	store    ArtworkStore
	mediaDir string
	logger   *slog.Logger
}

func NewArtwork(store ArtworkStore, mediaDir string, logger *slog.Logger) *Artwork {
	return &Artwork{store: store, mediaDir: mediaDir, logger: logger}
}

// Register mounts GET /artwork/{item_id}. It needs no X-User-ID: the phone's
// lock screen fetches the cover on its own and cannot add headers, and a cover
// is not private (see docs/decisions.md 027).
func (a *Artwork) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /artwork/{item_id}", a.serve)
}

func (a *Artwork) serve(w http.ResponseWriter, r *http.Request) {
	itemID, err := uuid.Parse(r.PathValue("item_id"))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "item_id must be a UUID")
		return
	}

	stored, err := a.store.GetAssetArtwork(r.Context(), itemID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		a.logger.ErrorContext(r.Context(), "artwork request failed", "item_id", itemID, "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
		return
	}
	if stored == nil {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "item not found or has no artwork")
		return
	}

	f, info, err := openArtwork(a.mediaDir, itemID, *stored)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			a.logger.WarnContext(r.Context(), "artwork file refused", "item_id", itemID, "path", *stored, "err", err)
		}
		httpx.WriteError(w, http.StatusNotFound, "not_found", "item not found or has no artwork")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	// The URL is the same for everyone and a cover rarely changes: shared
	// caches may keep it for a day. A new cover shows up within that day.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	// ServeContent handles Range and If-Modified-Since requests.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// openArtwork opens the stored artwork path, relative to mediaDir, only when
// it lies inside {mediaDir}/{itemID}. os.Root refuses any path that leaves
// that folder, through ".." or through a symlink, so a bad row can never
// serve another item's files or anything else on disk.
func openArtwork(mediaDir string, itemID uuid.UUID, stored string) (*os.File, fs.FileInfo, error) {
	name, ok := strings.CutPrefix(stored, itemID.String()+"/")
	if !ok {
		return nil, nil, fmt.Errorf("artwork %q is outside the item folder", stored)
	}

	root, err := os.OpenRoot(filepath.Join(mediaDir, itemID.String()))
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()

	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%q is not a regular file: %w", stored, fs.ErrNotExist)
	}
	return f, info, nil
}
