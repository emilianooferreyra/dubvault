// Command seed wipes the database and loads deterministic demo data:
// one user, two albums, one playlist and one podcast (50 items in total).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/config"
	"github.com/emilianooferreyra/dubvault/internal/platform/database"
)

// demoUserID is fixed so it can be pasted into the X-User-ID header.
var demoUserID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// seedNamespace makes every seeded ID deterministic (UUIDv5): re-running the
// seed keeps the same IDs, so ./media/{item_id} folders stay valid.
var seedNamespace = uuid.MustParse("6f1c2b9e-3d4a-4c1b-9a8e-2f5d7c3b1a00")

// base is a fixed reference time so the seeded order never depends on "now".
var base = time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)

func seedID(key string) uuid.UUID { return uuid.NewSHA1(seedNamespace, []byte(key)) }

func main() {
	if err := run(); err != nil {
		slog.Error("seed failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after a successful Commit is a no-op, so this only undoes failures.
	defer func() { _ = tx.Rollback(ctx) }()

	// Always start from a known state. CASCADE also empties every table that
	// references these three (library, plays, progress, assets...).
	if _, err := tx.Exec(ctx, "TRUNCATE users, playable_items, collections CASCADE"); err != nil {
		return fmt.Errorf("truncate: %w", err)
	}

	if err := seed(ctx, db.New(tx)); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	slog.Info("seed done", "user_id", demoUserID)
	return nil
}

type collectionSpec struct {
	key            string
	kind           string
	title          string
	description    string
	notes          string
	owner          *uuid.UUID
	artist         *string    // albums and podcasts
	releaseDate    *time.Time // albums
	items          []uuid.UUID
	addedAt        time.Time
	lastListenedAt *time.Time
}

func seed(ctx context.Context, q *db.Queries) error {
	if err := q.CreateUser(ctx, demoUserID); err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	tracks := &trackFactory{q: q}

	albumA, err := tracks.create(ctx, "dubplate-sessions", []string{"Kora Vale"}, 12)
	if err != nil {
		return err
	}
	albumB, err := tracks.create(ctx, "basement-echoes", []string{"The Low End Society"}, 10)
	if err != nil {
		return err
	}
	singles, err := tracks.create(ctx, "singles", []string{"Ines Okafor", "Delta Ferro", "Junebug Sound", "Halvard", "Rio Mendes"}, 20)
	if err != nil {
		return err
	}
	episodes, err := createEpisodes(ctx, q)
	if err != nil {
		return err
	}

	// The playlist mixes singles with tracks that also live in the albums, so
	// phase 6 can check that a play only touches the collection it came from.
	var playlist []uuid.UUID
	for i, id := range singles {
		playlist = append(playlist, id)
		if i%5 == 4 {
			playlist = append(playlist, albumA[i/5], albumB[i/5])
		}
	}

	// Two collections were listened to and two never were (NULL last_listened_at),
	// so sort=recent has to deal with NULLs from day one.
	specs := []collectionSpec{
		{
			key: "dubplate-sessions", kind: "album", title: "Dubplate Sessions",
			description: "Debut album by Kora Vale.", notes: "Recorded live to tape.",
			artist: new("Kora Vale"), releaseDate: new(time.Date(2024, time.March, 15, 0, 0, 0, 0, time.UTC)),
			items: albumA, addedAt: base, lastListenedAt: new(base.AddDate(0, 0, 20)),
		},
		{
			key: "late-night-rotation", kind: "playlist", title: "Late Night Rotation",
			description: "Slow, heavy and warm.", owner: &demoUserID,
			items: playlist, addedAt: base.AddDate(0, 0, 2), lastListenedAt: new(base.AddDate(0, 0, 25)),
		},
		{
			key: "sound-system-stories", kind: "podcast", title: "Sound System Stories",
			description: "Conversations about the people behind the speakers.",
			artist:      new("Mara Quist"),
			items:       episodes, addedAt: base.AddDate(0, 0, 5),
		},
		{
			key: "basement-echoes", kind: "album", title: "Basement Echoes",
			description: "Second album by The Low End Society.",
			artist:      new("The Low End Society"),
			releaseDate: new(time.Date(2025, time.October, 3, 0, 0, 0, 0, time.UTC)),
			items:       albumB, addedAt: base.AddDate(0, 0, 10),
		},
	}

	for _, c := range specs {
		if err := createCollection(ctx, q, c); err != nil {
			return err
		}
	}
	return nil
}

var (
	adjectives = []string{"Midnight", "Hollow", "Velvet", "Static", "Northern", "Slow", "Concrete", "Amber"}
	nouns      = []string{"Signal", "Tide", "Echo", "Pressure", "Lanterns", "Rooftops", "Bassline"}
)

// trackFactory hands out unique track titles across every call.
type trackFactory struct {
	q *db.Queries
	n int
}

func (f *trackFactory) create(ctx context.Context, key string, artists []string, count int) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, count)
	for i := range count {
		id := seedID(fmt.Sprintf("item:%s:%d", key, i))
		err := f.q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{
			ID:         id,
			Kind:       "track",
			Title:      adjectives[f.n%len(adjectives)] + " " + nouns[f.n/len(adjectives)],
			Artist:     artists[i%len(artists)],
			DurationMs: int32(150_000 + f.n*37_000%240_000),
		})
		if err != nil {
			return nil, fmt.Errorf("create track %s/%d: %w", key, i, err)
		}
		ids = append(ids, id)
		f.n++
	}
	return ids, nil
}

var episodeTopics = []string{
	"Building a speaker stack from scrap",
	"The first dubplate",
	"Tuning a room by ear",
	"Selectors and their crates",
	"Running a sound on a generator",
	"Lovers rock and the slow dance",
	"From cassette to pressing plant",
	"What the next generation hears",
}

func createEpisodes(ctx context.Context, q *db.Queries) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(episodeTopics))
	for i, topic := range episodeTopics {
		id := seedID(fmt.Sprintf("item:sound-system-stories:%d", i))
		err := q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{
			ID:         id,
			Kind:       "episode",
			Title:      fmt.Sprintf("Ep. %d: %s", i+1, topic),
			Artist:     "Mara Quist",
			DurationMs: int32(1_800_000 + i*300_000),
		})
		if err != nil {
			return nil, fmt.Errorf("create episode %d: %w", i, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func createCollection(ctx context.Context, q *db.Queries, c collectionSpec) error {
	id := seedID("collection:" + c.key)
	artwork := "https://picsum.photos/seed/" + c.key + "/600"

	err := q.CreateCollection(ctx, db.CreateCollectionParams{
		ID:          id,
		Type:        c.kind,
		Title:       c.title,
		Description: c.description,
		Notes:       c.notes,
		ArtworkURL:  &artwork,
		OwnerID:     c.owner,
		Artist:      c.artist,
		ReleaseDate: c.releaseDate,
	})
	if err != nil {
		return fmt.Errorf("create collection %s: %w", c.key, err)
	}

	for pos, itemID := range c.items {
		err := q.AddCollectionItem(ctx, db.AddCollectionItemParams{
			CollectionID: id,
			ItemID:       itemID,
			Position:     int32(pos),
			AddedAt:      c.addedAt.Add(time.Duration(pos) * time.Minute),
		})
		if err != nil {
			return fmt.Errorf("add item %d to %s: %w", pos, c.key, err)
		}
	}

	if err := q.RefreshCollectionItemCount(ctx, id); err != nil {
		return fmt.Errorf("count items of %s: %w", c.key, err)
	}

	err = q.AddToLibrary(ctx, db.AddToLibraryParams{
		UserID:         demoUserID,
		CollectionID:   id,
		AddedAt:        c.addedAt,
		LastListenedAt: c.lastListenedAt,
	})
	if err != nil {
		return fmt.Errorf("add %s to library: %w", c.key, err)
	}
	return nil
}
