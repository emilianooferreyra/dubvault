package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
)

func TestSaveNewItemAppendsToCollection(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	q := db.New(pool)

	// A collection with gaps in its positions: the new item goes after the last one.
	coll := uuid.New()
	if err := q.CreateCollection(ctx, db.CreateCollectionParams{ID: coll, Type: "playlist", Title: "Mix"}); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []int32{0, 5} {
		id := uuid.New()
		if err := q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: id, Kind: "track", Title: "old", Artist: "A", DurationMs: 1000}); err != nil {
			t.Fatal(err)
		}
		if err := q.AddCollectionItem(ctx, db.AddCollectionItemParams{CollectionID: coll, ItemID: id, Position: pos, AddedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.RefreshCollectionItemCount(ctx, coll); err != nil {
		t.Fatal(err)
	}

	item := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "track", Title: "Lithium", Artist: "Nirvana", DurationMs: 257_000}
	asset := db.UpsertAssetParams{ItemID: item.ID, ManifestPath: item.ID.String() + "/master.m3u8", Renditions: []byte("[]")}
	pos, err := saveNewItem(ctx, pool, item, asset, &coll)
	if err != nil {
		t.Fatalf("saveNewItem: %v", err)
	}
	if pos == nil || *pos != 6 {
		t.Errorf("position = %v, want 6", pos)
	}

	got, err := q.GetPlayableItem(ctx, db.GetPlayableItemParams{ID: item.ID, UserID: uuid.New()})
	if err != nil {
		t.Fatalf("item not saved: %v", err)
	}
	if got.Title != "Lithium" || got.Artist != "Nirvana" || got.DurationMs != 257_000 || got.Kind != "track" {
		t.Errorf("item = %+v", got)
	}
	if manifest, err := q.GetAssetManifest(ctx, item.ID); err != nil || manifest != asset.ManifestPath {
		t.Errorf("asset = %q, %v", manifest, err)
	}
	c, err := q.GetCollection(ctx, coll)
	if err != nil {
		t.Fatal(err)
	}
	if c.ItemCount != 3 {
		t.Errorf("item_count = %d, want 3", c.ItemCount)
	}
}

func TestSaveNewItemWithoutCollection(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	item := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "episode", Title: "E1", Artist: "Pod", DurationMs: 60_000}
	asset := db.UpsertAssetParams{ItemID: item.ID, ManifestPath: "m", Renditions: []byte("[]")}

	pos, err := saveNewItem(ctx, pool, item, asset, nil)
	if err != nil || pos != nil {
		t.Fatalf("pos = %v, err = %v; want nil, nil", pos, err)
	}
	if _, err := db.New(pool).GetAssetManifest(ctx, item.ID); err != nil {
		t.Errorf("asset not saved: %v", err)
	}
}

// A missing collection rolls back the item and the asset.
func TestSaveNewItemMissingCollectionSavesNothing(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	item := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "track", Title: "T", Artist: "A", DurationMs: 1000}
	asset := db.UpsertAssetParams{ItemID: item.ID, ManifestPath: "m", Renditions: []byte("[]")}
	missing := uuid.New()

	if _, err := saveNewItem(ctx, pool, item, asset, &missing); err == nil {
		t.Fatal("expected an error for a missing collection")
	}
	exists, err := db.New(pool).PlayableItemExists(ctx, item.ID)
	if err != nil || exists {
		t.Errorf("item exists = %v (err %v), want it rolled back", exists, err)
	}
	if _, err := db.New(pool).GetAssetManifest(ctx, item.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("asset lookup err = %v, want no rows", err)
	}
}

// After a failed save the HLS folder goes only if the item is really not in
// the database: a commit error can hide a commit that went through.
func TestDiscardPackageKeepsAudioOfSavedItems(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	q := db.New(pool)
	mediaDir := t.TempDir()

	saved := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "track", Title: "T", Artist: "A", DurationMs: 1000}
	if err := q.CreatePlayableItem(ctx, saved); err != nil {
		t.Fatal(err)
	}
	unsaved := uuid.New()
	for _, id := range []uuid.UUID{saved.ID, unsaved} {
		if err := os.MkdirAll(filepath.Join(mediaDir, id.String()), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if removed, err := discardPackage(ctx, q, mediaDir, saved.ID); err != nil || removed {
		t.Errorf("saved item: removed = %v, err = %v; want the folder kept", removed, err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, saved.ID.String())); err != nil {
		t.Errorf("saved item folder: %v", err)
	}

	if removed, err := discardPackage(ctx, q, mediaDir, unsaved); err != nil || !removed {
		t.Errorf("unsaved item: removed = %v, err = %v; want the folder removed", removed, err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, unsaved.String())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unsaved item folder still there: %v", err)
	}
}
