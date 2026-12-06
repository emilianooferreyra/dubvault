package playback

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// artworkPaths maps an item to its stored artwork_path; a nil value is an
// asset without a cover, a missing key an item with no asset.
type artworkPaths map[uuid.UUID]*string

func (a artworkPaths) GetAssetArtwork(_ context.Context, itemID uuid.UUID) (*string, error) {
	p, ok := a[itemID]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return p, nil
}

type failingArtwork struct{}

func (failingArtwork) GetAssetArtwork(context.Context, uuid.UUID) (*string, error) {
	return nil, errors.New("db down")
}

type artworkFixture struct {
	mux                                     *http.ServeMux
	withCover, noCover, missingFile, escape uuid.UUID
}

func newArtworkFixture(t *testing.T, store ArtworkStore) artworkFixture {
	t.Helper()
	f := artworkFixture{withCover: uuid.New(), noCover: uuid.New(), missingFile: uuid.New(), escape: uuid.New()}
	mediaDir := t.TempDir()
	for name, body := range map[string]string{
		filepath.Join(f.withCover.String(), "cover.jpg"): "jpeg-bytes",
		"secret.jpg": "not this item's",
	} {
		p := filepath.Join(mediaDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if store == nil {
		store = artworkPaths{
			f.withCover:   new(f.withCover.String() + "/cover.jpg"),
			f.noCover:     nil,
			f.missingFile: new(f.missingFile.String() + "/cover.jpg"),
			// A row pointing outside the item folder is never served.
			f.escape: new(f.escape.String() + "/../secret.jpg"),
		}
	}
	f.mux = http.NewServeMux()
	NewArtwork(store, mediaDir, slog.New(slog.DiscardHandler)).Register(f.mux)
	return f
}

func (f artworkFixture) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	// No X-User-ID: the lock screen cannot send headers.
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestArtworkServesTheCover(t *testing.T) {
	f := newArtworkFixture(t, nil)
	rec := f.get(t, "/artwork/"+f.withCover.String())
	if rec.Code != http.StatusOK || rec.Body.String() != "jpeg-bytes" {
		t.Fatalf("status = %d, body %q; want 200 with the cover", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q, want image/jpeg", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control = %q, want public, max-age=86400", cc)
	}
}

func TestArtworkErrors(t *testing.T) {
	f := newArtworkFixture(t, nil)
	for name, tc := range map[string]struct {
		target string
		status int
		code   string
	}{
		"invalid id":         {"/artwork/nope", http.StatusBadRequest, "invalid_id"},
		"unknown item":       {"/artwork/" + uuid.NewString(), http.StatusNotFound, "not_found"},
		"no cover":           {"/artwork/" + f.noCover.String(), http.StatusNotFound, "not_found"},
		"file missing":       {"/artwork/" + f.missingFile.String(), http.StatusNotFound, "not_found"},
		"path outside items": {"/artwork/" + f.escape.String(), http.StatusNotFound, "not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.get(t, tc.target)
			if rec.Code != tc.status || errorCode(t, rec) != tc.code {
				t.Fatalf("status = %d, body %s; want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
		})
	}
}

func TestArtworkStoreFailureIsInternal(t *testing.T) {
	f := newArtworkFixture(t, failingArtwork{})
	rec := f.get(t, "/artwork/"+uuid.NewString())
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "internal" {
		t.Fatalf("status = %d, body %s; want 500 internal", rec.Code, rec.Body)
	}
}
