package playback

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

// contentTypes lists the only files /media serves: HLS playlists and
// segments. Anything else in the folder stays private.
var contentTypes = map[string]string{
	".m3u8": "application/vnd.apple.mpegurl",
	".ts":   "video/mp2t",
}

type Handler struct {
	svc       *Service
	downloads *Downloads
	signer    *Signer
	mediaDir  string
	logger    *slog.Logger
}

func NewHandler(svc *Service, downloads *Downloads, signer *Signer, mediaDir string, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, downloads: downloads, signer: signer, mediaDir: mediaDir, logger: logger}
}

// Register mounts the playback routes. /media needs no X-User-ID: the player
// fetches segments on its own and cannot add headers, so the signed URL is the
// authorization.
func (h *Handler) Register(mux *http.ServeMux, requireUser func(http.Handler) http.Handler) {
	mux.Handle("GET /items/{id}/stream", requireUser(http.HandlerFunc(h.stream)))
	mux.Handle("GET /items/{id}/download", requireUser(http.HandlerFunc(h.download)))
	mux.HandleFunc("GET /media/{token}/{exp}/{item}/{file...}", h.media)
}

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be a UUID")
		return
	}

	info, err := h.svc.Stream(r.Context(), id)
	switch {
	case errors.Is(err, ErrNoStream):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "item not found or has no audio yet")
	case err != nil:
		h.logger.ErrorContext(r.Context(), "stream request failed", "item_id", id, "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
	default:
		// The URL is personal and short-lived: no shared caches.
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, http.StatusOK, info)
	}
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be a UUID")
		return
	}

	info, err := h.downloads.Download(r.Context(), id, r.URL.Query().Get("rendition"))
	unknown, isUnknown := errors.AsType[*UnknownRenditionError](err)
	switch {
	case errors.Is(err, ErrNoStream):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "item not found or has no audio yet")
	case isUnknown:
		httpx.WriteError(w, http.StatusBadRequest, "invalid_rendition",
			"rendition must be one of: "+strings.Join(unknown.Available, ", "))
	case err != nil:
		h.logger.ErrorContext(r.Context(), "download request failed", "item_id", id, "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
	default:
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, http.StatusOK, info)
	}
}

func (h *Handler) media(w http.ResponseWriter, r *http.Request) {
	itemID, err := uuid.Parse(r.PathValue("item"))
	if err != nil {
		httpx.WriteError(w, http.StatusForbidden, "invalid_signature", "media URL is not valid")
		return
	}
	exp, err := h.signer.Verify(r.PathValue("token"), r.PathValue("exp"), itemID)
	switch {
	case errors.Is(err, ErrExpired):
		httpx.WriteError(w, http.StatusForbidden, "url_expired", "media URL expired; ask for a new one at /items/{id}/stream")
		return
	case err != nil:
		httpx.WriteError(w, http.StatusForbidden, "invalid_signature", "media URL is not valid")
		return
	}

	f, info, err := openMedia(h.mediaDir, itemID, r.PathValue("file"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			h.logger.WarnContext(r.Context(), "media file refused", "item_id", itemID, "file", r.PathValue("file"), "err", err)
		}
		httpx.WriteError(w, http.StatusNotFound, "not_found", "media file not found")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", contentTypes[path.Ext(info.Name())])
	// Browsers (the web client) may load media from another origin. The
	// signed URL is the authorization, so any origin can use it.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// A segment never changes under the same signed URL; cache it while the
	// URL is valid, only on the device.
	maxAge := max(0, int(exp.Sub(h.signer.now()).Seconds()))
	w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(maxAge))
	// ServeContent handles Range and If-Modified-Since requests.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// openMedia opens name inside {mediaDir}/{itemID}. os.Root refuses any path
// that leaves that folder, through ".." or through a symlink, so a URL signed
// for one item can never read another item's files or anything else on disk.
// Only regular files with an HLS extension are returned.
func openMedia(mediaDir string, itemID uuid.UUID, name string) (*os.File, fs.FileInfo, error) {
	if _, ok := contentTypes[path.Ext(name)]; !ok {
		return nil, nil, fmt.Errorf("%q: %w", name, fs.ErrNotExist)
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
		return nil, nil, fmt.Errorf("%q is not a regular file: %w", name, fs.ErrNotExist)
	}
	return f, info, nil
}
