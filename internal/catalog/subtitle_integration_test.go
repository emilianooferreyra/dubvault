package catalog

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
)

// The subtitle columns reach both screens: the library list and the
// collection detail.
func TestSubtitleFromTheDatabase(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	user, album, playlist := uuid.New(), uuid.New(), uuid.New()
	released := time.Date(1991, time.September, 26, 0, 0, 0, 0, time.UTC)

	if err := q.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	for _, c := range []db.CreateCollectionParams{
		{ID: album, Type: "album", Title: "Nevermind", Artist: new("Nirvana"), ReleaseDate: &released},
		{ID: playlist, Type: "playlist", Title: "Mix"},
	} {
		if err := q.CreateCollection(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := q.AddToLibrary(ctx, db.AddToLibraryParams{UserID: user, CollectionID: c.ID, AddedAt: libBase}); err != nil {
			t.Fatal(err)
		}
	}

	svc := NewService(q)
	lib, err := svc.Library(ctx, user, SortAdded, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range lib.Items {
		c := it.Collection
		switch c.ID {
		case album:
			if c.Artist == nil || *c.Artist != "Nirvana" || c.ReleaseDate == nil || *c.ReleaseDate != "1991-09-26" {
				t.Errorf("library album = %v / %v", c.Artist, c.ReleaseDate)
			}
		case playlist:
			if c.Artist != nil || c.ReleaseDate != nil {
				t.Errorf("library playlist = %v / %v, want nil", c.Artist, c.ReleaseDate)
			}
		}
	}

	page, err := svc.Collection(ctx, user, album, "", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if s := page.Summary; s.Artist == nil || *s.Artist != "Nirvana" || s.ReleaseDate == nil || *s.ReleaseDate != "1991-09-26" {
		t.Errorf("detail summary = %v / %v", s.Artist, s.ReleaseDate)
	}
}
