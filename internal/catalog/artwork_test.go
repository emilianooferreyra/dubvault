package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
)

const apiBase = "http://api.test"

// artworkStore returns one collection with two items, only the first with a
// cover, and serves the same two as single items.
type artworkStore struct {
	Store              // unused methods panic if called
	withCover, without uuid.UUID
}

func (s artworkStore) GetCollection(_ context.Context, id uuid.UUID) (db.GetCollectionRow, error) {
	return db.GetCollectionRow{ID: id, Type: "album", Title: "A"}, nil
}

func (s artworkStore) ListCollectionItems(context.Context, db.ListCollectionItemsParams) ([]db.ListCollectionItemsRow, error) {
	return []db.ListCollectionItemsRow{
		{Position: 0, ID: s.withCover, Kind: "track", Title: "one", Artist: "x", DurationMs: 1000, HasArtwork: true},
		{Position: 1, ID: s.without, Kind: "track", Title: "two", Artist: "x", DurationMs: 1000},
	}, nil
}

func (s artworkStore) GetPlayableItem(_ context.Context, p db.GetPlayableItemParams) (db.GetPlayableItemRow, error) {
	return db.GetPlayableItemRow{ID: p.ID, Kind: "track", Title: "t", Artist: "x", DurationMs: 1000, HasArtwork: p.ID == s.withCover}, nil
}

func TestItemsCarryTheirArtworkURL(t *testing.T) {
	store := artworkStore{withCover: uuid.New(), without: uuid.New()}
	// A trailing slash in PUBLIC_BASE_URL must not double the slash.
	svc := NewService(store, apiBase+"/")
	want := apiBase + "/artwork/" + store.withCover.String()

	page, err := svc.Collection(context.Background(), uuid.Nil, uuid.New(), "", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Items[0].ArtworkURL; got == nil || *got != want {
		t.Errorf("collection item with cover: artwork_url = %v, want %q", got, want)
	}
	if got := page.Items[1].ArtworkURL; got != nil {
		t.Errorf("collection item without cover: artwork_url = %q, want nil", *got)
	}

	item, err := svc.Item(context.Background(), uuid.Nil, store.withCover)
	if err != nil {
		t.Fatal(err)
	}
	if item.ArtworkURL == nil || *item.ArtworkURL != want {
		t.Errorf("item with cover: artwork_url = %v, want %q", item.ArtworkURL, want)
	}
	item, err = svc.Item(context.Background(), uuid.Nil, store.without)
	if err != nil {
		t.Fatal(err)
	}
	if item.ArtworkURL != nil {
		t.Errorf("item without cover: artwork_url = %q, want nil", *item.ArtworkURL)
	}
}

// The client reads artwork_url on every item, so the key is always there.
func TestPlayableItemArtworkJSON(t *testing.T) {
	b, err := json.Marshal(PlayableItem{Kind: "track"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"artwork_url":null`) {
		t.Errorf("item without cover JSON = %s, want artwork_url null", b)
	}
	b, err = json.Marshal(PlayableItem{Kind: "track", ArtworkURL: new(apiBase + "/artwork/x")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"artwork_url":"http://api.test/artwork/x"`) {
		t.Errorf("item with cover JSON = %s", b)
	}
}

// The queries tell items with a cover from items without one, and from items
// that have no audio yet.
func TestArtworkFromTheDatabase(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	user, coll := uuid.New(), uuid.New()
	withCover, without, noAudio := uuid.New(), uuid.New(), uuid.New()

	if err := q.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := q.CreateCollection(ctx, db.CreateCollectionParams{ID: coll, Type: "album", Title: "A"}); err != nil {
		t.Fatal(err)
	}
	for pos, id := range []uuid.UUID{withCover, without, noAudio} {
		if err := q.CreatePlayableItem(ctx, db.CreatePlayableItemParams{ID: id, Kind: "track", Title: "t", Artist: "x", DurationMs: 1000}); err != nil {
			t.Fatal(err)
		}
		if err := q.AddCollectionItem(ctx, db.AddCollectionItemParams{CollectionID: coll, ItemID: id, Position: int32(pos), AddedAt: libBase}); err != nil {
			t.Fatal(err)
		}
	}
	cover := withCover.String() + "/cover.jpg"
	for id, artwork := range map[uuid.UUID]*string{withCover: &cover, without: nil} {
		if err := q.UpsertAsset(ctx, db.UpsertAssetParams{ItemID: id, ManifestPath: id.String() + "/master.m3u8", Renditions: []byte("[]"), ArtworkPath: artwork}); err != nil {
			t.Fatal(err)
		}
	}

	svc := NewService(q, apiBase)
	want := map[uuid.UUID]string{withCover: apiBase + "/artwork/" + withCover.String()}

	page, err := svc.Collection(ctx, user, coll, "", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("collection has %d items, want 3", len(page.Items))
	}
	for _, it := range page.Items {
		checkArtwork(t, "collection item", it, want[it.ID])
		single, err := svc.Item(ctx, user, it.ID)
		if err != nil {
			t.Fatal(err)
		}
		checkArtwork(t, "item", single, want[it.ID])
	}
}

func checkArtwork(t *testing.T, what string, it PlayableItem, want string) {
	t.Helper()
	switch {
	case want == "" && it.ArtworkURL != nil:
		t.Errorf("%s %s: artwork_url = %q, want nil", what, it.ID, *it.ArtworkURL)
	case want != "" && (it.ArtworkURL == nil || *it.ArtworkURL != want):
		t.Errorf("%s %s: artwork_url = %v, want %q", what, it.ID, it.ArtworkURL, want)
	}
}
