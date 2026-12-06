package catalog

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/pagination"
)

// fakeStore applies the same filters and ordering as the SQL keyset queries,
// over an in-memory library for a single user.
type fakeStore struct {
	Store // unused methods panic if called
	rows  []libraryRow
}

// before reports whether (t, id) sorts strictly before (afterT, afterID) in a
// DESC keyset, i.e. the SQL condition (t, id) < (afterT, afterID).
func before(t time.Time, id uuid.UUID, afterT time.Time, afterID uuid.UUID) bool {
	if !t.Equal(afterT) {
		return t.Before(afterT)
	}
	return bytes.Compare(id[:], afterID[:]) < 0
}

func desc(key func(libraryRow) time.Time) func(a, b libraryRow) int {
	return func(a, b libraryRow) int {
		if c := key(b).Compare(key(a)); c != 0 {
			return c
		}
		return bytes.Compare(b.CollectionID[:], a.CollectionID[:])
	}
}

func listenedAt(r libraryRow) time.Time { return *r.LastListenedAt }
func addedAt(r libraryRow) time.Time    { return r.AddedAt }

func (f *fakeStore) query(keep func(libraryRow) bool, key func(libraryRow) time.Time, afterAt time.Time, afterID uuid.UUID, lim int32) []libraryRow {
	var out []libraryRow
	for _, r := range f.rows {
		if keep(r) && before(key(r), r.CollectionID, afterAt, afterID) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, desc(key))
	return out[:min(len(out), int(lim))]
}

func (f *fakeStore) ListLibraryListened(_ context.Context, p db.ListLibraryListenedParams) ([]db.ListLibraryListenedRow, error) {
	var out []db.ListLibraryListenedRow
	for _, r := range f.query(func(r libraryRow) bool { return r.LastListenedAt != nil }, listenedAt, p.AfterAt, p.AfterID, p.Lim) {
		out = append(out, db.ListLibraryListenedRow(r))
	}
	return out, nil
}

func (f *fakeStore) ListLibraryNeverListened(_ context.Context, p db.ListLibraryNeverListenedParams) ([]db.ListLibraryNeverListenedRow, error) {
	var out []db.ListLibraryNeverListenedRow
	for _, r := range f.query(func(r libraryRow) bool { return r.LastListenedAt == nil }, addedAt, p.AfterAt, p.AfterID, p.Lim) {
		out = append(out, db.ListLibraryNeverListenedRow(r))
	}
	return out, nil
}

func (f *fakeStore) ListLibraryByAdded(_ context.Context, p db.ListLibraryByAddedParams) ([]db.ListLibraryByAddedRow, error) {
	var out []db.ListLibraryByAddedRow
	for _, r := range f.query(func(libraryRow) bool { return true }, addedAt, p.AfterAt, p.AfterID, p.Lim) {
		out = append(out, db.ListLibraryByAddedRow(r))
	}
	return out, nil
}

var t0 = time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return t0.AddDate(0, 0, n) }

func row(id string, added int, listened *int) libraryRow {
	r := libraryRow{CollectionID: uuid.MustParse(id), AddedAt: day(added), Type: "album", Title: id}
	if listened != nil {
		t := day(*listened)
		r.LastListenedAt = &t
	}
	return r
}

// fixture: four listened collections (two share the same timestamp, so the
// collection_id tiebreaker matters) and three never listened.
func fixture() *fakeStore {
	return &fakeStore{rows: []libraryRow{
		row("00000000-0000-0000-0000-00000000000a", 1, new(30)),
		row("00000000-0000-0000-0000-00000000000b", 2, new(20)),
		row("00000000-0000-0000-0000-00000000000c", 3, new(20)),
		row("00000000-0000-0000-0000-00000000000d", 4, new(10)),
		row("00000000-0000-0000-0000-00000000000e", 5, nil),
		row("00000000-0000-0000-0000-00000000000f", 9, nil),
		row("00000000-0000-0000-0000-000000000010", 7, nil),
	}}
}

func walk(t *testing.T, svc *Service, sort Sort, limit int) []string {
	t.Helper()
	var ids []string
	cursor := ""
	for range 100 {
		page, err := svc.Library(context.Background(), uuid.Nil, sort, cursor, limit)
		if err != nil {
			t.Fatalf("Library(limit=%d): %v", limit, err)
		}
		if len(page.Items) > limit {
			t.Fatalf("page has %d items, limit %d", len(page.Items), limit)
		}
		for _, it := range page.Items {
			ids = append(ids, it.Collection.Title[len(it.Collection.Title)-2:])
		}
		if page.NextCursor == nil {
			return ids
		}
		cursor = *page.NextCursor
	}
	t.Fatal("pagination did not terminate")
	return nil
}

func TestLibraryPaginationHasNoGapsOrDuplicates(t *testing.T) {
	cases := []struct {
		sort Sort
		want []string
	}{
		// Listened by last_listened_at DESC (c before b: same time, higher id),
		// then never listened by added_at DESC.
		{SortRecent, []string{"0a", "0c", "0b", "0d", "0f", "10", "0e"}},
		{SortAdded, []string{"0f", "10", "0e", "0d", "0c", "0b", "0a"}},
	}
	for _, tc := range cases {
		for limit := 1; limit <= 8; limit++ {
			got := walk(t, NewService(fixture(), apiBase), tc.sort, limit)
			if !slices.Equal(got, tc.want) {
				t.Errorf("sort=%s limit=%d: got %v, want %v", tc.sort, limit, got, tc.want)
			}
		}
	}
}

func TestLibraryRejectsCursorFromAnotherSort(t *testing.T) {
	svc := NewService(fixture(), apiBase)
	page, err := svc.Library(context.Background(), uuid.Nil, SortRecent, "", 2)
	if err != nil || page.NextCursor == nil {
		t.Fatalf("first page: err=%v next=%v", err, page.NextCursor)
	}

	_, err = svc.Library(context.Background(), uuid.Nil, SortAdded, *page.NextCursor, 2)
	if !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Errorf("err = %v, want ErrInvalidCursor", err)
	}
}

func TestLibraryRejectsIncompleteCursor(t *testing.T) {
	svc := NewService(fixture(), apiBase)
	for _, raw := range []map[string]any{
		{"s": "recent"},
		{"s": "recent", "v": "2026-11-20T00:00:00Z"},
		{"s": "recent", "id": "00000000-0000-0000-0000-00000000000a"},
	} {
		c, err := pagination.Encode(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Library(context.Background(), uuid.Nil, SortRecent, c, 2); !errors.Is(err, pagination.ErrInvalidCursor) {
			t.Errorf("cursor %v: err = %v, want ErrInvalidCursor", raw, err)
		}
	}
}

func (f *fakeStore) GetCollection(context.Context, uuid.UUID) (db.GetCollectionRow, error) {
	return db.GetCollectionRow{}, pgx.ErrNoRows
}

func TestCollectionCursorRequiresPosition(t *testing.T) {
	svc := NewService(fixture(), apiBase)
	missing, _ := pagination.Encode(map[string]any{})
	if _, err := svc.Collection(context.Background(), uuid.Nil, uuid.Nil, missing, nil, 2); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Errorf("cursor {}: err = %v, want ErrInvalidCursor", err)
	}

	// Position 0 is a real position: the cursor is valid, so the call reaches
	// the store (which reports the collection as missing).
	zero, _ := pagination.Encode(map[string]any{"v": 0})
	if _, err := svc.Collection(context.Background(), uuid.Nil, uuid.Nil, zero, nil, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("cursor {v:0}: err = %v, want ErrNotFound", err)
	}
}

func TestParseFromPosition(t *testing.T) {
	if got, err := ParseFromPosition(""); err != nil || got != nil {
		t.Errorf("ParseFromPosition(\"\") = %v, %v; want nil, nil", got, err)
	}
	for raw, want := range map[string]int32{"0": 0, "15": 15} {
		if got, err := ParseFromPosition(raw); err != nil || got == nil || *got != want {
			t.Errorf("ParseFromPosition(%q) = %v, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"-1", "+5", "-0", "abc", "1.5", "2147483648"} {
		if _, err := ParseFromPosition(raw); !errors.Is(err, ErrInvalidFromPosition) {
			t.Errorf("ParseFromPosition(%q) err = %v, want ErrInvalidFromPosition", raw, err)
		}
	}
}

func TestCollectionRejectsCursorWithFromPosition(t *testing.T) {
	svc := NewService(fixture(), apiBase)
	cursor, _ := pagination.Encode(map[string]any{"v": 0})
	if _, err := svc.Collection(context.Background(), uuid.Nil, uuid.Nil, cursor, new(int32(5)), 2); !errors.Is(err, ErrCursorWithFromPosition) {
		t.Errorf("cursor and from_position: err = %v, want ErrCursorWithFromPosition", err)
	}
}

func TestParseSort(t *testing.T) {
	for raw, want := range map[string]Sort{"": SortRecent, "recent": SortRecent, "added": SortAdded} {
		if got, err := ParseSort(raw); err != nil || got != want {
			t.Errorf("ParseSort(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := ParseSort("popular"); !errors.Is(err, ErrInvalidSort) {
		t.Errorf("ParseSort(popular) err = %v, want ErrInvalidSort", err)
	}
}
