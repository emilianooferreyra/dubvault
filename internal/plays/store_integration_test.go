package plays

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
)

// world is one user with a track that is in two collections of their
// library (album and playlist), an episode, and a collection outside the
// library.
type world struct {
	pool                          *pgxpool.Pool
	user, track, episode          uuid.UUID
	album, playlist, notInLibrary uuid.UUID
}

func newWorld(t *testing.T) world {
	t.Helper()
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	w := world{pool: pool, user: uuid.New(), track: uuid.New(), episode: uuid.New(),
		album: uuid.New(), playlist: uuid.New(), notInLibrary: uuid.New()}

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(q.CreateUser(ctx, w.user))
	must(q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: w.track, Kind: "track", Title: "T", Artist: "A", DurationMs: 180_000}))
	must(q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: w.episode, Kind: "episode", Title: "E", Artist: "P", DurationMs: 3_600_000}))
	for _, c := range []struct {
		id   uuid.UUID
		kind string
	}{{w.album, "album"}, {w.playlist, "playlist"}, {w.notInLibrary, "playlist"}} {
		must(q.CreateCollection(ctx, db.CreateCollectionParams{ID: c.id, Type: c.kind, Title: c.kind}))
		must(q.AddCollectionItem(ctx, db.AddCollectionItemParams{CollectionID: c.id, ItemID: w.track, AddedAt: now}))
	}
	must(q.AddToLibrary(ctx, db.AddToLibraryParams{UserID: w.user, CollectionID: w.album, AddedAt: now}))
	must(q.AddToLibrary(ctx, db.AddToLibraryParams{UserID: w.user, CollectionID: w.playlist, AddedAt: now}))
	return w
}

func (w world) lastListened(t *testing.T, collection uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	err := w.pool.QueryRow(context.Background(),
		"SELECT last_listened_at FROM user_library WHERE user_id = $1 AND collection_id = $2", w.user, collection).Scan(&at)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func (w world) countPlays(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), "SELECT count(*) FROM plays").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w world) play(at time.Time, collection *uuid.UUID) Event {
	return Event{EventID: uuid.New(), ItemID: w.track, CollectionID: collection, PlayedAt: at}
}

func TestRecordIsIdempotent(t *testing.T) {
	w := newWorld(t)
	rec := NewDBRecorder(w.pool)
	batch := []Event{w.play(now.Add(-2*time.Minute), &w.album), w.play(now.Add(-time.Minute), nil)}

	first, err := rec.Record(context.Background(), w.user, batch)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := rec.Record(context.Background(), w.user, batch)
	if err != nil {
		t.Fatal(err)
	}

	if first != (Result{Accepted: 2}) || retry != (Result{Duplicates: 2}) {
		t.Fatalf("first = %+v, retry = %+v; want 2 accepted, then 2 duplicates", first, retry)
	}
	if n := w.countPlays(t); n != 2 {
		t.Fatalf("plays rows = %d, want 2", n)
	}
}

func TestLateOlderPlayDoesNotMoveLastListenedBack(t *testing.T) {
	w := newWorld(t)
	rec := NewDBRecorder(w.pool)
	newer, older := now.Add(-time.Minute), now.Add(-time.Hour)

	if _, err := rec.Record(context.Background(), w.user, []Event{w.play(newer, &w.album)}); err != nil {
		t.Fatal(err)
	}
	// The offline batch arrives later, with an older play.
	if _, err := rec.Record(context.Background(), w.user, []Event{w.play(older, &w.album)}); err != nil {
		t.Fatal(err)
	}

	if got := w.lastListened(t, w.album); got == nil || !got.Equal(newer) {
		t.Fatalf("last_listened_at = %v, want %v", got, newer)
	}
}

func TestOutOfOrderEventsInOneBatchKeepTheLatest(t *testing.T) {
	w := newWorld(t)
	latest := now.Add(-time.Minute)
	batch := []Event{w.play(latest, &w.album), w.play(now.Add(-3*time.Hour), &w.album), w.play(now.Add(-2*time.Hour), &w.album)}

	if _, err := NewDBRecorder(w.pool).Record(context.Background(), w.user, batch); err != nil {
		t.Fatal(err)
	}
	if got := w.lastListened(t, w.album); got == nil || !got.Equal(latest) {
		t.Fatalf("last_listened_at = %v, want %v", got, latest)
	}
}

func TestPlayOnlyTouchesTheCollectionItWasPlayedFrom(t *testing.T) {
	w := newWorld(t)
	if _, err := NewDBRecorder(w.pool).Record(context.Background(), w.user, []Event{w.play(now, &w.album)}); err != nil {
		t.Fatal(err)
	}
	if w.lastListened(t, w.album) == nil {
		t.Error("album: last_listened_at was not set")
	}
	if got := w.lastListened(t, w.playlist); got != nil {
		t.Errorf("playlist also has the track but was not played from: last_listened_at = %v, want NULL", got)
	}
}

func TestPlaysOutsideTheLibraryOrWithoutCollectionAreStored(t *testing.T) {
	w := newWorld(t)
	deleted := uuid.New()
	batch := []Event{w.play(now, &w.notInLibrary), w.play(now, nil), w.play(now, &deleted)}

	res, err := NewDBRecorder(w.pool).Record(context.Background(), w.user, batch)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{Accepted: 3}) {
		t.Fatalf("result = %+v, want 3 accepted", res)
	}
	var stored *uuid.UUID
	if err := w.pool.QueryRow(context.Background(), "SELECT collection_id FROM plays WHERE event_id = $1", batch[2].EventID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != nil {
		t.Errorf("play from a collection that no longer exists: collection_id = %v, want NULL", stored)
	}
}

func TestUnknownItemIsRejectedAndTheRestOfTheBatchIsKept(t *testing.T) {
	w := newWorld(t)
	unknown := w.play(now, nil)
	unknown.ItemID = uuid.New()

	res, err := NewDBRecorder(w.pool).Record(context.Background(), w.user, []Event{w.play(now, nil), unknown})
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{Accepted: 1, Rejected: 1}) {
		t.Fatalf("result = %+v, want 1 accepted, 1 rejected", res)
	}
}

func TestRecordForUnknownUser(t *testing.T) {
	w := newWorld(t)
	_, err := NewDBRecorder(w.pool).Record(context.Background(), uuid.New(), []Event{w.play(now, nil)})
	if !errors.Is(err, ErrUnknownUser) {
		t.Fatalf("err = %v, want ErrUnknownUser", err)
	}
	if n := w.countPlays(t); n != 0 {
		t.Fatalf("plays rows = %d, want 0", n)
	}
}

func TestProgressIsLastWriteWins(t *testing.T) {
	w := newWorld(t)
	svc := NewProgressService(db.New(w.pool))
	svc.now = func() time.Time { return now }
	ctx := context.Background()

	newer := Progress{PositionMs: 600_000, UpdatedAt: now.Add(-time.Minute)}
	if got, err := svc.Save(ctx, w.user, w.episode, newer); err != nil || got != newer {
		t.Fatalf("Save newer = %+v, %v", got, err)
	}
	// A phone that was offline sends an older position afterwards.
	stale := Progress{PositionMs: 60_000, UpdatedAt: now.Add(-time.Hour)}
	got, err := svc.Save(ctx, w.user, w.episode, stale)
	if err != nil || got != newer {
		t.Fatalf("Save stale = %+v, %v; want the stored newer progress %+v", got, err, newer)
	}

	item, err := db.New(w.pool).GetPlayableItem(ctx, db.GetPlayableItemParams{ID: w.episode, UserID: w.user})
	if err != nil || item.ProgressMs == nil || *item.ProgressMs != newer.PositionMs {
		t.Fatalf("GET /items progress_ms = %v (%v), want %d", item.ProgressMs, err, newer.PositionMs)
	}
}

func TestProgressRejectsInvalidInput(t *testing.T) {
	w := newWorld(t)
	svc := NewProgressService(db.New(w.pool))
	svc.now = func() time.Time { return now }
	ok := Progress{PositionMs: 1000, UpdatedAt: now}

	cases := map[string]struct {
		user, item uuid.UUID
		p          Progress
		want       error
	}{
		"unknown item":        {w.user, uuid.New(), ok, ErrNotFound},
		"track":               {w.user, w.track, ok, ErrNotEpisode},
		"negative position":   {w.user, w.episode, Progress{PositionMs: -1, UpdatedAt: now}, ErrInvalidProgress},
		"past the end":        {w.user, w.episode, Progress{PositionMs: 3_600_001, UpdatedAt: now}, ErrInvalidProgress},
		"missing updated_at":  {w.user, w.episode, Progress{PositionMs: 1000}, ErrInvalidProgress},
		"updated_at too late": {w.user, w.episode, Progress{PositionMs: 1000, UpdatedAt: now.Add(MaxClockSkew + time.Second)}, ErrInvalidProgress},
		"unknown user":        {uuid.New(), w.episode, ok, ErrUnknownUser},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.Save(context.Background(), c.user, c.item, c.p); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}
