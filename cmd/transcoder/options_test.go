package main

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/transcode"
)

func TestParseFlagsCreateMode(t *testing.T) {
	coll := uuid.New()
	opts, err := parseFlags([]string{"-in", "song.mp3", "-title", "T", "-artist", "A", "-kind", "episode", "-collection", coll.String()})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if opts.item != uuid.Nil || opts.in != "song.mp3" || opts.title != "T" || opts.artist != "A" || opts.kind != "episode" {
		t.Errorf("opts = %+v", opts)
	}
	if opts.collection == nil || *opts.collection != coll {
		t.Errorf("collection = %v, want %s", opts.collection, coll)
	}

	opts, err = parseFlags([]string{"-in", "song.mp3"})
	if err != nil || opts.kind != "track" || opts.collection != nil {
		t.Errorf("defaults: opts = %+v, err = %v; want kind track and no collection", opts, err)
	}
}

// The previous behavior: -item attaches audio to an existing item.
func TestParseFlagsAttachMode(t *testing.T) {
	item := uuid.New()
	opts, err := parseFlags([]string{"-item", item.String(), "-in", "song.mp3"})
	if err != nil || !opts.attach || opts.item != item || opts.in != "song.mp3" {
		t.Fatalf("opts = %+v, err = %v", opts, err)
	}

	// The nil UUID parses: it is still attach mode, so the command fails with
	// "item does not exist" instead of importing a new item.
	opts, err = parseFlags([]string{"-item", uuid.Nil.String(), "-in", "song.mp3"})
	if err != nil || !opts.attach || opts.item != uuid.Nil {
		t.Fatalf("nil UUID: opts = %+v, err = %v; want attach mode", opts, err)
	}

	opts, err = parseFlags([]string{"-in", "song.mp3"})
	if err != nil || opts.attach {
		t.Fatalf("no -item: opts = %+v, err = %v; want import mode", opts, err)
	}
}

func TestParseFlagsErrors(t *testing.T) {
	item := uuid.NewString()
	cases := map[string]struct {
		args []string
		want string
	}{
		"no input": {[]string{"-title", "T"}, "-in is required"},
		"bad item": {[]string{"-item", "nope", "-in", "a.mp3"}, "-item must be a UUID"},
		// make transcode with ITEM unset passes -item "": a typo, not an import.
		"empty item":           {[]string{"-item", "", "-in", "a.mp3"}, "-item must be a UUID"},
		"bad collection":       {[]string{"-collection", "nope", "-in", "a.mp3"}, "-collection must be a UUID"},
		"bad kind":             {[]string{"-kind", "album", "-in", "a.mp3"}, `-kind must be "track" or "episode"`},
		"item with title":      {[]string{"-item", item, "-in", "a.mp3", "-title", "T"}, "-item attaches audio"},
		"item with collection": {[]string{"-item", item, "-in", "a.mp3", "-collection", uuid.NewString()}, "-item attaches audio"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseFlags(c.args)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestNewItemFlagsOverrideTags(t *testing.T) {
	meta := transcode.Metadata{Title: "Tag title", Artist: "Tag artist", DurationMs: 183_000}

	item, err := newItem(options{kind: "track"}, meta)
	if err != nil {
		t.Fatalf("newItem: %v", err)
	}
	if item.Title != "Tag title" || item.Artist != "Tag artist" || item.DurationMs != 183_000 || item.Kind != "track" {
		t.Errorf("from tags: %+v", item)
	}

	item, err = newItem(options{kind: "episode", title: "Flag title", artist: "Flag artist"}, meta)
	if err != nil {
		t.Fatalf("newItem: %v", err)
	}
	if item.Title != "Flag title" || item.Artist != "Flag artist" || item.Kind != "episode" {
		t.Errorf("from flags: %+v", item)
	}
}

func TestNewItemNeedsTitleAndArtist(t *testing.T) {
	if _, err := newItem(options{kind: "track", artist: "A"}, transcode.Metadata{DurationMs: 1}); err == nil ||
		!strings.Contains(err.Error(), "no title: pass -title") {
		t.Errorf("missing title: err = %v", err)
	}
	if _, err := newItem(options{kind: "track"}, transcode.Metadata{Title: "T", DurationMs: 1}); err == nil ||
		!strings.Contains(err.Error(), "no artist: pass -artist") {
		t.Errorf("missing artist: err = %v", err)
	}
}
