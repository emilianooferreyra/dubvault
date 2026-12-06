package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestLibraryItemsCarryTheSubtitle(t *testing.T) {
	released := time.Date(1991, time.September, 26, 0, 0, 0, 0, time.UTC)
	album := row("00000000-0000-0000-0000-00000000000a", 1, nil)
	album.Artist, album.ReleaseDate = new("Nirvana"), &released
	playlist := row("00000000-0000-0000-0000-00000000000b", 2, nil)
	playlist.Type = "playlist"

	page, err := NewService(&fakeStore{rows: []libraryRow{album, playlist}}, apiBase).Library(context.Background(), uuid.Nil, SortAdded, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]CollectionSummary{}
	for _, it := range page.Items {
		got[it.Collection.Type] = it.Collection
	}

	a := got["album"]
	if a.Artist == nil || *a.Artist != "Nirvana" || a.ReleaseDate == nil || *a.ReleaseDate != "1991-09-26" {
		t.Errorf("album subtitle = %v / %v, want Nirvana / 1991-09-26", a.Artist, a.ReleaseDate)
	}
	if p := got["playlist"]; p.Artist != nil || p.ReleaseDate != nil {
		t.Errorf("playlist subtitle = %v / %v, want both nil", p.Artist, p.ReleaseDate)
	}
}

// The client builds the subtitle from these two keys, so they are always
// present: a date string, or null.
func TestCollectionSummaryJSON(t *testing.T) {
	b, err := json.Marshal(CollectionSummary{Type: "album", Artist: new("Nirvana"), ReleaseDate: new("1991-09-26")})
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `"artist":"Nirvana"`) || !strings.Contains(s, `"release_date":"1991-09-26"`) {
		t.Errorf("album JSON = %s", s)
	}

	b, err = json.Marshal(CollectionSummary{Type: "playlist"})
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `"artist":null`) || !strings.Contains(s, `"release_date":null`) {
		t.Errorf("playlist JSON = %s", s)
	}
}
