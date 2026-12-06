// Package catalog serves the read side: library, collections and items.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/pagination"
)

var (
	ErrNotFound               = errors.New("not found")
	ErrInvalidSort            = errors.New("invalid sort")
	ErrInvalidFromPosition    = errors.New("invalid from_position")
	ErrCursorWithFromPosition = errors.New("cursor combined with from_position")
)

type Sort string

const (
	SortRecent Sort = "recent"
	SortAdded  Sort = "added"
)

// ParseSort defaults to recent, like the library screen.
func ParseSort(raw string) (Sort, error) {
	switch raw {
	case "", string(SortRecent):
		return SortRecent, nil
	case string(SortAdded):
		return SortAdded, nil
	default:
		return "", ErrInvalidSort
	}
}

// ParseFromPosition reads the optional from_position query parameter: nil when
// absent, otherwise a non-negative int32 (positions are int32 in the schema).
// Only plain digits are accepted: no sign, so "+5" and "-0" are rejected.
func ParseFromPosition(raw string) (*int32, error) {
	if raw == "" {
		return nil, nil
	}
	if raw[0] < '0' || raw[0] > '9' {
		return nil, ErrInvalidFromPosition
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || n < 0 {
		return nil, ErrInvalidFromPosition
	}
	return new(int32(n)), nil
}

// Store is the subset of the generated queries the catalog needs. Defined
// here, by the consumer, so tests can use an in-memory fake.
type Store interface {
	ListLibraryListened(ctx context.Context, arg db.ListLibraryListenedParams) ([]db.ListLibraryListenedRow, error)
	ListLibraryNeverListened(ctx context.Context, arg db.ListLibraryNeverListenedParams) ([]db.ListLibraryNeverListenedRow, error)
	ListLibraryByAdded(ctx context.Context, arg db.ListLibraryByAddedParams) ([]db.ListLibraryByAddedRow, error)
	GetCollection(ctx context.Context, id uuid.UUID) (db.GetCollectionRow, error)
	ListCollectionItems(ctx context.Context, arg db.ListCollectionItemsParams) ([]db.ListCollectionItemsRow, error)
	GetPlayableItem(ctx context.Context, arg db.GetPlayableItemParams) (db.GetPlayableItemRow, error)
}

type Service struct {
	store   Store
	baseURL string
}

// NewService builds artwork URLs on baseURL (PUBLIC_BASE_URL), because the
// phone's lock screen needs a full URL, not a path.
func NewService(store Store, baseURL string) *Service {
	return &Service{store: store, baseURL: strings.TrimRight(baseURL, "/")}
}

// artworkURL is {base}/artwork/{item_id}, or nil when the item has no cover.
func (s *Service) artworkURL(id uuid.UUID, has bool) *string {
	if !has {
		return nil
	}
	return new(s.baseURL + "/artwork/" + id.String())
}

// First-page sentinels: every real row compares lower than (maxTime, maxID),
// so the first page runs the same keyset query as every following page.
var (
	maxTime = time.Date(9999, time.December, 31, 0, 0, 0, 0, time.UTC)
	maxID   = uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff")
)

// phaseNever marks a sort=recent cursor that is already inside the
// never-listened group (see docs/decisions.md 009).
const phaseNever = "never"

type libraryCursor struct {
	Sort  Sort      `json:"s"`
	Phase string    `json:"p,omitempty"`
	Value time.Time `json:"v"`
	ID    uuid.UUID `json:"id"`
}

// libraryRow has exactly the fields of the three generated library row types,
// so Go lets us convert any of them with libraryRow(r). If a query's column
// list changes, the conversion stops compiling instead of failing at runtime.
type libraryRow struct {
	CollectionID   uuid.UUID
	AddedAt        time.Time
	LastListenedAt *time.Time
	Type           string
	Title          string
	ItemCount      int32
	ArtworkURL     *string
	Artist         *string
	ReleaseDate    *time.Time
}

func (r libraryRow) toItem() LibraryItem {
	item := LibraryItem{
		Collection: CollectionSummary{
			ID:          r.CollectionID,
			Type:        r.Type,
			Title:       r.Title,
			ItemCount:   r.ItemCount,
			ArtworkURL:  r.ArtworkURL,
			Artist:      r.Artist,
			ReleaseDate: dateString(r.ReleaseDate),
		},
		AddedAt: r.AddedAt.UTC(),
	}
	if r.LastListenedAt != nil {
		t := r.LastListenedAt.UTC()
		item.LastListenedAt = &t
	}
	return item
}

// Library returns one page of the user's library in the requested order.
func (s *Service) Library(ctx context.Context, userID uuid.UUID, sort Sort, rawCursor string, limit int) (LibraryPage, error) {
	var cur *libraryCursor
	if rawCursor != "" {
		cur = &libraryCursor{}
		if err := pagination.Decode(rawCursor, cur); err != nil {
			return LibraryPage{}, err
		}
		// Absent JSON fields decode to zero values, so a zero time or nil ID
		// means the field was missing: the server never issues those.
		if cur.Value.IsZero() || cur.ID == uuid.Nil {
			return LibraryPage{}, pagination.ErrInvalidCursor
		}
		// A cursor is only valid for the sort that produced it.
		validPhase := cur.Phase == "" || (sort == SortRecent && cur.Phase == phaseNever)
		if cur.Sort != sort || !validPhase {
			return LibraryPage{}, pagination.ErrInvalidCursor
		}
	}

	var (
		rows []libraryRow
		next *libraryCursor
		err  error
	)
	if sort == SortAdded {
		rows, next, err = s.libraryByAdded(ctx, userID, cur, limit)
	} else {
		rows, next, err = s.libraryRecent(ctx, userID, cur, limit)
	}
	if err != nil {
		return LibraryPage{}, err
	}

	page := LibraryPage{Items: make([]LibraryItem, 0, len(rows))}
	for _, r := range rows {
		page.Items = append(page.Items, r.toItem())
	}
	if next != nil {
		next.Sort = sort
		c, err := pagination.Encode(next)
		if err != nil {
			return LibraryPage{}, err
		}
		page.NextCursor = &c
	}
	return page, nil
}

func (s *Service) libraryByAdded(ctx context.Context, userID uuid.UUID, cur *libraryCursor, limit int) ([]libraryRow, *libraryCursor, error) {
	afterAt, afterID := maxTime, maxID
	if cur != nil {
		afterAt, afterID = cur.Value, cur.ID
	}

	res, err := s.store.ListLibraryByAdded(ctx, db.ListLibraryByAddedParams{
		UserID: userID, AfterAt: afterAt, AfterID: afterID, Lim: int32(limit + 1),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: list library by added: %w", err)
	}
	rows := make([]libraryRow, 0, len(res))
	for _, r := range res {
		rows = append(rows, libraryRow(r))
	}

	// We asked for limit+1: the extra row only tells us a next page exists.
	if len(rows) <= limit {
		return rows, nil, nil
	}
	rows = rows[:limit]
	last := rows[limit-1]
	return rows, &libraryCursor{Value: last.AddedAt.UTC(), ID: last.CollectionID}, nil
}

// libraryRecent walks two groups in order: collections the user listened to
// (by last_listened_at), then the ones never listened to (by added_at). Each
// group is one index-backed keyset query; a page can span both.
func (s *Service) libraryRecent(ctx context.Context, userID uuid.UUID, cur *libraryCursor, limit int) ([]libraryRow, *libraryCursor, error) {
	var rows []libraryRow
	neverAt, neverID := maxTime, maxID

	if cur == nil || cur.Phase == "" {
		afterAt, afterID := maxTime, maxID
		if cur != nil {
			afterAt, afterID = cur.Value, cur.ID
		}

		res, err := s.store.ListLibraryListened(ctx, db.ListLibraryListenedParams{
			UserID: userID, AfterAt: afterAt, AfterID: afterID, Lim: int32(limit + 1),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("catalog: list listened library: %w", err)
		}
		for _, r := range res {
			rows = append(rows, libraryRow(r))
		}

		if len(rows) > limit {
			rows = rows[:limit]
			return rows, listenedCursor(rows[limit-1]), nil
		}
	} else {
		neverAt, neverID = cur.Value, cur.ID
	}

	// Fill the rest of the page from the never-listened group.
	remaining := limit - len(rows)
	res, err := s.store.ListLibraryNeverListened(ctx, db.ListLibraryNeverListenedParams{
		UserID: userID, AfterAt: neverAt, AfterID: neverID, Lim: int32(remaining + 1),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("catalog: list never-listened library: %w", err)
	}
	never := make([]libraryRow, 0, len(res))
	for _, r := range res {
		never = append(never, libraryRow(r))
	}

	if len(never) <= remaining {
		return append(rows, never...), nil, nil
	}
	if remaining == 0 {
		// The page is full of listened rows but never-listened ones follow.
		// Point at the last listened row: the next call finds no more listened
		// rows and falls through to this group.
		return rows, listenedCursor(rows[len(rows)-1]), nil
	}
	never = never[:remaining]
	last := never[remaining-1]
	return append(rows, never...), &libraryCursor{Phase: phaseNever, Value: last.AddedAt.UTC(), ID: last.CollectionID}, nil
}

func listenedCursor(r libraryRow) *libraryCursor {
	return &libraryCursor{Value: r.LastListenedAt.UTC(), ID: r.CollectionID}
}

// Position is a pointer so a missing "v" is told apart from position 0,
// which is a real position.
type collectionCursor struct {
	Position *int32 `json:"v"`
}

// Collection returns the collection's summary and detail plus one page of
// its items, in playback order. from starts the first page at the first item
// whose position is at least from (see docs/decisions.md 022); later pages use
// the cursor, so the two cannot be combined.
func (s *Service) Collection(ctx context.Context, userID, id uuid.UUID, rawCursor string, from *int32, limit int) (CollectionPage, error) {
	after := int32(-1)
	if from != nil {
		if rawCursor != "" {
			return CollectionPage{}, ErrCursorWithFromPosition
		}
		if *from < 0 {
			return CollectionPage{}, ErrInvalidFromPosition
		}
		// position > from-1 is position >= from; from >= 0, so no underflow.
		after = *from - 1
	}
	if rawCursor != "" {
		var cur collectionCursor
		if err := pagination.Decode(rawCursor, &cur); err != nil {
			return CollectionPage{}, err
		}
		if cur.Position == nil || *cur.Position < 0 {
			return CollectionPage{}, pagination.ErrInvalidCursor
		}
		after = *cur.Position
	}

	col, err := s.store.GetCollection(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CollectionPage{}, ErrNotFound
	}
	if err != nil {
		return CollectionPage{}, fmt.Errorf("catalog: get collection: %w", err)
	}

	res, err := s.store.ListCollectionItems(ctx, db.ListCollectionItemsParams{
		UserID: userID, CollectionID: id, AfterPosition: after, Lim: int32(limit + 1),
	})
	if err != nil {
		return CollectionPage{}, fmt.Errorf("catalog: list collection items: %w", err)
	}

	page := CollectionPage{
		Summary: CollectionSummary{
			ID:          col.ID,
			Type:        col.Type,
			Title:       col.Title,
			ItemCount:   col.ItemCount,
			ArtworkURL:  col.ArtworkURL,
			Artist:      col.Artist,
			ReleaseDate: dateString(col.ReleaseDate),
		},
		Detail: CollectionDetail{Description: col.Description, Notes: col.Notes},
	}

	if len(res) > limit {
		res = res[:limit]
		c, err := pagination.Encode(collectionCursor{Position: new(res[limit-1].Position)})
		if err != nil {
			return CollectionPage{}, err
		}
		page.NextCursor = &c
	}

	page.Items = make([]PlayableItem, 0, len(res))
	for _, r := range res {
		page.Items = append(page.Items, PlayableItem{
			ID:         r.ID,
			Kind:       r.Kind,
			Title:      r.Title,
			Artist:     r.Artist,
			DurationMs: r.DurationMs,
			ArtworkURL: s.artworkURL(r.ID, r.HasArtwork),
			ProgressMs: r.ProgressMs,
			Position:   new(r.Position),
		})
	}
	return page, nil
}

// Item returns one playable item, with the user's progress if it has any.
func (s *Service) Item(ctx context.Context, userID, id uuid.UUID) (PlayableItem, error) {
	r, err := s.store.GetPlayableItem(ctx, db.GetPlayableItemParams{UserID: userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return PlayableItem{}, ErrNotFound
	}
	if err != nil {
		return PlayableItem{}, fmt.Errorf("catalog: get item: %w", err)
	}
	return PlayableItem{
		ID:         r.ID,
		Kind:       r.Kind,
		Title:      r.Title,
		Artist:     r.Artist,
		DurationMs: r.DurationMs,
		ArtworkURL: s.artworkURL(r.ID, r.HasArtwork),
		ProgressMs: r.ProgressMs,
	}, nil
}

// dateString formats a date column as YYYY-MM-DD. A date has no time zone, so
// it must not go out as a timestamp the client could shift to the day before.
func dateString(d *time.Time) *string {
	if d == nil {
		return nil
	}
	return new(d.Format(time.DateOnly))
}
