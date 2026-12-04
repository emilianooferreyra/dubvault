package main

import (
	"context"
	"errors"
	"fmt"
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

// failingCommit is a real transaction whose Commit reports an error after it
// rolls back, like a connection that drops while the commit is in flight.
type failingCommit struct {
	pgx.Tx
}

func (f failingCommit) Commit(ctx context.Context) error {
	_ = f.Tx.Rollback(ctx)
	return errors.New("conn closed")
}

type failingCommitPool struct {
	txBeginner
}

func (p failingCommitPool) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := p.txBeginner.Begin(ctx)
	return failingCommit{tx}, err
}

// A commit error leaves the outcome unknown; any earlier error means the
// transaction was rolled back.
func TestSaveNewItemReportsAnUnknownCommit(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	item := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "track", Title: "T", Artist: "A", DurationMs: 1000}
	asset := db.UpsertAssetParams{ItemID: item.ID, ManifestPath: "m", Renditions: []byte("[]")}

	_, err := saveNewItem(ctx, failingCommitPool{pool}, item, asset, nil)
	if !errors.Is(err, errCommitUnknown) {
		t.Errorf("commit failure: err = %v, want errCommitUnknown", err)
	}

	missing := uuid.New()
	item.ID = uuid.New()
	asset.ItemID = item.ID
	_, err = saveNewItem(ctx, pool, item, asset, &missing)
	if err == nil || errors.Is(err, errCommitUnknown) {
		t.Errorf("missing collection: err = %v, want a plain error", err)
	}
}

func TestDiscardAfterFailedSave(t *testing.T) {
	mediaDir := t.TempDir()
	kept, removed := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{kept, removed} {
		if err := os.MkdirAll(filepath.Join(mediaDir, id.String()), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// The commit may still go through, and then the folder is the item's audio.
	if gone, err := discardAfterFailedSave(fmt.Errorf("save: %w", errCommitUnknown), mediaDir, kept); err != nil || gone {
		t.Errorf("unknown commit: removed = %v, err = %v; want the folder kept", gone, err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, kept.String())); err != nil {
		t.Errorf("kept folder: %v", err)
	}

	if gone, err := discardAfterFailedSave(errors.New("create item: boom"), mediaDir, removed); err != nil || !gone {
		t.Errorf("rolled back: removed = %v, err = %v; want the folder removed", gone, err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, removed.String())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("removed folder still there: %v", err)
	}
}
