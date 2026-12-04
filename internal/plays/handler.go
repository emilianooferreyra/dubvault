package plays

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/platform/auth"
	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

// maxBodyBytes fits MaxBatch events (about 200 bytes each) with room to spare.
const maxBodyBytes = 1 << 20

// ProgressSaver is what the handler needs from ProgressService.
type ProgressSaver interface {
	Save(ctx context.Context, userID, itemID uuid.UUID, p Progress) (Progress, error)
}

type Handler struct {
	recorder Recorder
	progress ProgressSaver
	logger   *slog.Logger
	now      func() time.Time // replaced in tests
}

func NewHandler(recorder Recorder, progress ProgressSaver, logger *slog.Logger) *Handler {
	return &Handler{recorder: recorder, progress: progress, logger: logger, now: time.Now}
}

func (h *Handler) Register(mux *http.ServeMux, requireUser func(http.Handler) http.Handler) {
	mux.Handle("POST /me/plays", requireUser(http.HandlerFunc(h.postPlays)))
	mux.Handle("PUT /me/episodes/{id}/progress", requireUser(http.HandlerFunc(h.putProgress)))
}

func (h *Handler) postPlays(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	var body struct {
		Events []Event `json:"events"`
	}
	if err := decode(w, r, &body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if err := Validate(body.Events, h.now()); err != nil {
		code := "invalid_event"
		if errors.Is(err, ErrTooManyEvents) {
			code = "too_many_events"
		}
		httpx.WriteError(w, http.StatusBadRequest, code, err.Error())
		return
	}

	res, err := h.recorder.Record(r.Context(), userID, body.Events)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) putProgress(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	itemID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "id must be a UUID")
		return
	}

	var p Progress
	if err := decode(w, r, &p); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}

	stored, err := h.progress.Save(r.Context(), userID, itemID, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, stored)
}

// decode reads exactly one JSON value with only known fields.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("body must be valid JSON: " + err.Error())
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("body must hold a single JSON object")
	}
	return nil
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrUnknownUser):
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "user does not exist")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "item not found")
	case errors.Is(err, ErrNotEpisode):
		httpx.WriteError(w, http.StatusBadRequest, "not_an_episode", "progress is only kept for episodes")
	case errors.Is(err, ErrInvalidProgress):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_progress", err.Error())
	default:
		h.logger.ErrorContext(r.Context(), "plays request failed", "path", r.URL.Path, "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}
