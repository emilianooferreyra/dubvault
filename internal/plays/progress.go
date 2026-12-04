package plays

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
)

var (
	ErrNotFound        = errors.New("item not found")
	ErrNotEpisode      = errors.New("item is not an episode")
	ErrInvalidProgress = errors.New("invalid progress")
)

// Progress is the body of PUT /me/episodes/{id}/progress and its response.
type Progress struct {
	PositionMs int32     `json:"position_ms"`
	UpdatedAt  time.Time `json:"updated_at"` // client clock: last write wins
}

// ProgressStore is the subset of the generated queries progress needs.
type ProgressStore interface {
	UserExists(ctx context.Context, id uuid.UUID) (bool, error)
	GetItemKind(ctx context.Context, id uuid.UUID) (db.GetItemKindRow, error)
	UpsertEpisodeProgress(ctx context.Context, arg db.UpsertEpisodeProgressParams) error
	GetEpisodeProgress(ctx context.Context, arg db.GetEpisodeProgressParams) (db.GetEpisodeProgressRow, error)
}

type ProgressService struct {
	store ProgressStore
	now   func() time.Time // replaced in tests
}

func NewProgressService(store ProgressStore) *ProgressService {
	return &ProgressService{store: store, now: time.Now}
}

// Save applies p if it is newer than the stored progress and returns what is
// stored afterwards. When another device wrote later, the response carries
// that newer position, so the client can jump to it.
func (s *ProgressService) Save(ctx context.Context, userID, itemID uuid.UUID, p Progress) (Progress, error) {
	item, err := s.store.GetItemKind(ctx, itemID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Progress{}, ErrNotFound
	}
	if err != nil {
		return Progress{}, fmt.Errorf("get item: %w", err)
	}
	if item.Kind != "episode" {
		return Progress{}, ErrNotEpisode
	}

	switch {
	case p.PositionMs < 0 || p.PositionMs > item.DurationMs:
		return Progress{}, fmt.Errorf("%w: position_ms must be between 0 and %d", ErrInvalidProgress, item.DurationMs)
	case p.UpdatedAt.IsZero():
		return Progress{}, fmt.Errorf("%w: updated_at is required", ErrInvalidProgress)
	case p.UpdatedAt.After(s.now().Add(MaxClockSkew)):
		return Progress{}, fmt.Errorf("%w: updated_at is in the future", ErrInvalidProgress)
	}

	exists, err := s.store.UserExists(ctx, userID)
	if err != nil {
		return Progress{}, fmt.Errorf("check user: %w", err)
	}
	if !exists {
		return Progress{}, ErrUnknownUser
	}

	if err := s.store.UpsertEpisodeProgress(ctx, db.UpsertEpisodeProgressParams{
		UserID:     userID,
		ItemID:     itemID,
		PositionMs: p.PositionMs,
		UpdatedAt:  p.UpdatedAt,
	}); err != nil {
		return Progress{}, fmt.Errorf("upsert progress: %w", err)
	}

	stored, err := s.store.GetEpisodeProgress(ctx, db.GetEpisodeProgressParams{UserID: userID, ItemID: itemID})
	if err != nil {
		return Progress{}, fmt.Errorf("read progress: %w", err)
	}
	return Progress{PositionMs: stored.PositionMs, UpdatedAt: stored.UpdatedAt.UTC()}, nil
}
