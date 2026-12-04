package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/transcode"
)

// options are the parsed command-line flags. With attach set (-item given),
// the audio goes to that existing item; otherwise a new item is created from
// the file.
type options struct {
	attach     bool
	item       uuid.UUID
	in         string
	title      string
	artist     string
	kind       string
	collection *uuid.UUID
	timeout    time.Duration
}

// createOnly are the flags that describe a new item, so they cannot be
// combined with -item.
var createOnly = []string{"title", "artist", "kind", "collection"}

func parseFlags(args []string) (options, error) {
	fs := flag.NewFlagSet("transcoder", flag.ContinueOnError)
	item := fs.String("item", "", "attach the audio to this existing playable item (UUID) instead of creating one")
	in := fs.String("in", "", "input audio file (required)")
	title := fs.String("title", "", "title of the new item (default: the file's title tag)")
	artist := fs.String("artist", "", "artist of the new item (default: the file's artist tag)")
	kind := fs.String("kind", "track", `kind of the new item: "track" or "episode"`)
	collection := fs.String("collection", "", "add the new item at the end of this collection (UUID)")
	timeout := fs.Duration("timeout", 10*time.Minute, "maximum transcoding time")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}

	opts := options{in: *in, title: *title, artist: *artist, kind: *kind, timeout: *timeout}

	// An explicit -item "" (make transcode with ITEM unset) is a mistake, not
	// a request to import, so it fails like any other bad UUID.
	itemSet := false
	fs.Visit(func(f *flag.Flag) { itemSet = itemSet || f.Name == "item" })

	if itemSet {
		id, err := uuid.Parse(*item)
		if err != nil {
			return options{}, fmt.Errorf("-item must be a UUID: %w", err)
		}
		if opts.in == "" {
			return options{}, errors.New("-in is required")
		}
		var set []string
		fs.Visit(func(f *flag.Flag) {
			for _, name := range createOnly {
				if f.Name == name {
					set = append(set, "-"+name)
				}
			}
		})
		if len(set) > 0 {
			return options{}, fmt.Errorf("-item attaches audio to an existing item; %s only apply when creating one",
				strings.Join(set, ", "))
		}
		opts.attach, opts.item = true, id
		return opts, nil
	}

	if opts.in == "" {
		return options{}, errors.New("-in is required")
	}
	if opts.kind != "track" && opts.kind != "episode" {
		return options{}, fmt.Errorf(`-kind must be "track" or "episode", got %q`, opts.kind)
	}
	if *collection != "" {
		id, err := uuid.Parse(*collection)
		if err != nil {
			return options{}, fmt.Errorf("-collection must be a UUID: %w", err)
		}
		opts.collection = &id
	}
	return opts, nil
}

// newItem builds the item to create: flags win over the file's tags, and the
// duration always comes from the file. The caller sets the ID.
func newItem(opts options, meta transcode.Metadata) (db.CreatePlayableItemParams, error) {
	title := cmp.Or(strings.TrimSpace(opts.title), meta.Title)
	artist := cmp.Or(strings.TrimSpace(opts.artist), meta.Artist)
	if title == "" {
		return db.CreatePlayableItemParams{}, errors.New("no title: pass -title or add a title tag to the file")
	}
	if artist == "" {
		return db.CreatePlayableItemParams{}, errors.New("no artist: pass -artist or add an artist tag to the file")
	}
	return db.CreatePlayableItemParams{Kind: opts.kind, Title: title, Artist: artist, DurationMs: meta.DurationMs}, nil
}
