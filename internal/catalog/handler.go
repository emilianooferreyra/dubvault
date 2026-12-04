package catalog

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/pagination"
	"github.com/emilianooferreyra/dubvault/internal/platform/auth"
	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

var errInvalidID = errors.New("invalid id")

type Handler struct {
	svc    *Service
	logger *slog.Logger
}

func NewHandler(svc *Service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// Register mounts the catalog routes. Every route needs a user because the
// responses carry per-user data (last_listened_at, progress_ms).
func (h *Handler) Register(mux *http.ServeMux, requireUser func(http.Handler) http.Handler) {
	mux.Handle("GET /me/library", requireUser(http.HandlerFunc(h.library)))
	mux.Handle("GET /collections/{id}", requireUser(http.HandlerFunc(h.collection)))
	mux.Handle("GET /items/{id}", requireUser(http.HandlerFunc(h.item)))
}

func (h *Handler) library(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	q := r.URL.Query()

	sort, err := ParseSort(q.Get("sort"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	limit, err := pagination.ParseLimit(q.Get("limit"))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	page, err := h.svc.Library(r.Context(), userID, sort, q.Get("cursor"), limit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (h *Handler) collection(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	limit, err := pagination.ParseLimit(q.Get("limit"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	from, err := ParseFromPosition(q.Get("from_position"))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	page, err := h.svc.Collection(r.Context(), userID, id, q.Get("cursor"), from, limit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (h *Handler) item(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	item, err := h.svc.Item(r.Context(), userID, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, item)
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, errInvalidID
	}
	return id, nil
}

// fail maps domain errors to HTTP. Anything unknown is a 500 and gets logged;
// its details never reach the client.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalidSort):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_sort", "sort must be recent or added")
	case errors.Is(err, pagination.ErrInvalidLimit):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
	case errors.Is(err, pagination.ErrInvalidCursor):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_cursor", "cursor is invalid or belongs to another request")
	case errors.Is(err, ErrInvalidFromPosition):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_from_position", "from_position must be a non-negative integer")
	case errors.Is(err, ErrCursorWithFromPosition):
		httpx.WriteError(w, http.StatusBadRequest, "cursor_with_from_position", "send cursor or from_position, not both")
	case errors.Is(err, errInvalidID):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be a UUID")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
	default:
		h.logger.ErrorContext(r.Context(), "catalog request failed", "path", r.URL.Path, "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}
