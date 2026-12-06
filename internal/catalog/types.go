package catalog

import (
	"time"

	"github.com/google/uuid"
)

// CollectionSummary is the light shape shared by the library and the detail
// screen. It never carries tracks. Artist and ReleaseDate (YYYY-MM-DD) build
// the subtitle ("Album - Nirvana", "Album - 26 Sep 1991"); they are null for
// playlists, and podcasts have an artist but no release date.
type CollectionSummary struct {
	ID          uuid.UUID `json:"id"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	ItemCount   int32     `json:"item_count"`
	ArtworkURL  *string   `json:"artwork_url"`
	Artist      *string   `json:"artist"`
	ReleaseDate *string   `json:"release_date"`
}

// CollectionDetail is extra metadata only the detail screen needs.
type CollectionDetail struct {
	Description string `json:"description"`
	Notes       string `json:"notes"`
}

// LibraryItem is per-user: last_listened_at belongs to the user, not the
// collection, which is why it is not part of CollectionSummary.
type LibraryItem struct {
	Collection     CollectionSummary `json:"collection"`
	AddedAt        time.Time         `json:"added_at"`
	LastListenedAt *time.Time        `json:"last_listened_at"`
}

// PlayableItem is a track (always starts at 0) or an episode (resumes from
// progress_ms, present only when the user has progress for it). Position is
// its place in a collection, present only in collection pages; it is what
// from_position takes, and it can have gaps. ArtworkURL is the item's own
// square cover, served by GET /artwork/{item_id}; null when it has none.
type PlayableItem struct {
	ID         uuid.UUID `json:"id"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Artist     string    `json:"artist"`
	DurationMs int32     `json:"duration_ms"`
	ArtworkURL *string   `json:"artwork_url"`
	ProgressMs *int32    `json:"progress_ms,omitempty"`
	Position   *int32    `json:"position,omitempty"`
}

type LibraryPage struct {
	Items      []LibraryItem `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

type CollectionPage struct {
	Summary    CollectionSummary `json:"summary"`
	Detail     CollectionDetail  `json:"detail"`
	Items      []PlayableItem    `json:"items"`
	NextCursor *string           `json:"next_cursor"`
}
