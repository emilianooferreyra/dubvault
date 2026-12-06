package catalog

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
)

var libBase = time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)

type libEntry struct {
	id           uuid.UUID
	addedAt      time.Time
	lastListened *time.Time
}

// newLibrary stores a library built to stress the keyset: listened and
// never-listened collections, ties on last_listened_at and on added_at (so
// the id tiebreaker decides), and random UUIDs (so id order is not insertion
// order).
func newLibrary(t *testing.T) (*pgxpool.Pool, uuid.UUID, []libEntry) {
	t.Helper()
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	user := uuid.New()
	if err := q.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}

	at := func(h int) *time.Time { v := libBase.Add(time.Duration(h) * time.Hour); return &v }
	specs := []struct {
		addedH    int
		listenedH *time.Time
	}{
		{0, at(100)}, {1, at(100)}, {2, at(100)}, // tie on last_listened_at
		{3, at(90)}, {4, at(80)}, {5, at(70)},
		{6, at(60)}, {6, at(60)}, // tie on both
		{7, nil}, {7, nil}, {7, nil}, // never listened, tie on added_at
		{8, nil}, {9, nil}, {10, nil},
	}
	entries := make([]libEntry, 0, len(specs))
	for i, s := range specs {
		e := libEntry{id: uuid.New(), addedAt: libBase.Add(time.Duration(s.addedH) * time.Hour), lastListened: s.listenedH}
		if err := q.CreateCollection(ctx, db.CreateCollectionParams{ID: e.id, Type: "playlist", Title: fmt.Sprintf("c%02d", i)}); err != nil {
			t.Fatal(err)
		}
		if err := q.AddToLibrary(ctx, db.AddToLibraryParams{UserID: user, CollectionID: e.id, AddedAt: e.addedAt, LastListenedAt: e.lastListened}); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	return pool, user, entries
}

// expectedOrder is the contract written independently of the SQL: recent puts
// listened collections first (newest first), then never-listened ones by
// added_at; added orders by added_at. Ties go to the larger id.
func expectedOrder(entries []libEntry, sort Sort) []uuid.UUID {
	sorted := slices.Clone(entries)
	byID := func(a, b libEntry) int { return bytes.Compare(b.id[:], a.id[:]) }
	slices.SortFunc(sorted, func(a, b libEntry) int {
		if sort == SortRecent {
			switch {
			case a.lastListened != nil && b.lastListened == nil:
				return -1
			case a.lastListened == nil && b.lastListened != nil:
				return 1
			case a.lastListened != nil:
				if c := b.lastListened.Compare(*a.lastListened); c != 0 {
					return c
				}
				return byID(a, b)
			}
		}
		if c := b.addedAt.Compare(a.addedAt); c != 0 {
			return c
		}
		return byID(a, b)
	})
	ids := make([]uuid.UUID, len(sorted))
	for i, e := range sorted {
		ids[i] = e.id
	}
	return ids
}

// walkDB follows next_cursor until the end, like a client scrolling, calling
// between(page) after each page.
func walkDB(t *testing.T, svc *Service, user uuid.UUID, sort Sort, limit int, between func(page int)) []uuid.UUID {
	t.Helper()
	var ids []uuid.UUID
	cursor := ""
	for page := 1; ; page++ {
		if page > 100 {
			t.Fatal("pagination did not end")
		}
		res, err := svc.Library(context.Background(), user, sort, cursor, limit)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if len(res.Items) > limit {
			t.Fatalf("page %d has %d items, limit %d", page, len(res.Items), limit)
		}
		for _, it := range res.Items {
			ids = append(ids, it.Collection.ID)
		}
		if res.NextCursor == nil {
			return ids
		}
		if len(res.Items) == 0 {
			t.Fatalf("page %d is empty but has a next_cursor", page)
		}
		cursor = *res.NextCursor
		if between != nil {
			between(page)
		}
	}
}

func TestLibraryPaginationHasNoDuplicatesOrGaps(t *testing.T) {
	pool, user, entries := newLibrary(t)
	svc := NewService(db.New(pool), apiBase)

	for _, sort := range []Sort{SortRecent, SortAdded} {
		want := expectedOrder(entries, sort)
		for limit := 1; limit <= len(entries)+1; limit++ {
			t.Run(fmt.Sprintf("%s/limit=%d", sort, limit), func(t *testing.T) {
				if got := walkDB(t, svc, user, sort, limit, nil); !slices.Equal(got, want) {
					t.Fatalf("order differs\n got: %v\nwant: %v", got, want)
				}
			})
		}
	}
}

// A play while the user scrolls moves a collection to the top. The keyset
// cursor keeps going from where it was: nothing is repeated, and every
// collection that did not move is still listed once. (With OFFSET, every row
// after the moved one would shift and one would be shown twice.)
func TestLibraryKeepsPagingWhenACollectionMovesUp(t *testing.T) {
	pool, user, entries := newLibrary(t)
	svc := NewService(db.New(pool), apiBase)
	want := expectedOrder(entries, SortRecent)
	moved := want[len(want)-1] // last one, not reached yet

	got := walkDB(t, svc, user, SortRecent, 4, func(page int) {
		if page != 1 {
			return
		}
		if _, err := pool.Exec(context.Background(),
			"UPDATE user_library SET last_listened_at = $1 WHERE user_id = $2 AND collection_id = $3",
			libBase.Add(1000*time.Hour), user, moved); err != nil {
			t.Fatal(err)
		}
	})

	seen := map[uuid.UUID]int{}
	for _, id := range got {
		seen[id]++
		if seen[id] > 1 {
			t.Fatalf("collection %s listed twice: %v", id, got)
		}
	}
	for _, id := range want {
		if id != moved && seen[id] != 1 {
			t.Fatalf("collection %s missing after the move: %v", id, got)
		}
	}
}

func TestCollectionPagesItemsInPositionOrder(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	user, coll, episode := uuid.New(), uuid.New(), uuid.New()
	if err := q.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := q.CreateCollection(ctx, db.CreateCollectionParams{ID: coll, Type: "podcast", Title: "P", Description: "d", Notes: "n"}); err != nil {
		t.Fatal(err)
	}

	var want []uuid.UUID
	for pos := range 7 {
		id := uuid.New()
		if pos == 3 {
			id = episode
		}
		if err := q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: id, Kind: "episode", Title: fmt.Sprint(pos), Artist: "A", DurationMs: 60_000}); err != nil {
			t.Fatal(err)
		}
		// Positions with gaps (0, 10, 20...), as after removing items.
		if err := q.AddCollectionItem(ctx, db.AddCollectionItemParams{CollectionID: coll, ItemID: id, Position: int32(pos * 10), AddedAt: libBase}); err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}
	if err := q.RefreshCollectionItemCount(ctx, coll); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO episode_progress (user_id, item_id, position_ms, updated_at) VALUES ($1, $2, 42000, now())", user, episode); err != nil {
		t.Fatal(err)
	}

	svc := NewService(q, apiBase)
	var got []uuid.UUID
	cursor := ""
	for {
		page, err := svc.Collection(ctx, user, coll, cursor, nil, 3)
		if err != nil {
			t.Fatal(err)
		}
		if page.Summary.ItemCount != 7 || page.Detail.Notes != "n" {
			t.Fatalf("summary/detail = %+v %+v", page.Summary, page.Detail)
		}
		for _, it := range page.Items {
			got = append(got, it.ID)
			if (it.ID == episode) != (it.ProgressMs != nil && *it.ProgressMs == 42000) {
				t.Errorf("item %s progress_ms = %v", it.ID, it.ProgressMs)
			}
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Fatalf("items\n got: %v\nwant: %v", got, want)
	}
}

// from_position starts the first page at the first item whose position is
// at least the given one (positions may have gaps), and the next pages
// continue with next_cursor as usual.
func TestCollectionStartsFromPosition(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	user, coll := uuid.New(), uuid.New()
	if err := q.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := q.CreateCollection(ctx, db.CreateCollectionParams{ID: coll, Type: "playlist", Title: "P"}); err != nil {
		t.Fatal(err)
	}
	for pos := range 6 {
		id := uuid.New()
		if err := q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: id, Kind: "track", Title: fmt.Sprint(pos), Artist: "A", DurationMs: 60_000}); err != nil {
			t.Fatal(err)
		}
		// Positions 0, 10, 20, 30, 40, 50.
		if err := q.AddCollectionItem(ctx, db.AddCollectionItemParams{CollectionID: coll, ItemID: id, Position: int32(pos * 10), AddedAt: libBase}); err != nil {
			t.Fatal(err)
		}
	}

	svc := NewService(q, apiBase)
	var got []int32
	first := true
	cursor := ""
	for {
		var from *int32
		if first {
			from = new(int32(15)) // between 10 and 20: starts at 20
		}
		page, err := svc.Collection(ctx, user, coll, cursor, from, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			if it.Position == nil {
				t.Fatalf("item %s has no position", it.ID)
			}
			got = append(got, *it.Position)
		}
		if page.NextCursor == nil {
			break
		}
		first, cursor = false, *page.NextCursor
	}
	if want := []int32{20, 30, 40, 50}; !slices.Equal(got, want) {
		t.Fatalf("positions = %v, want %v", got, want)
	}
}
