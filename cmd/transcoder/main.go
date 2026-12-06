// Command transcoder turns one audio file into HLS and records it in assets.
//
// Without -item it imports a new song: it creates the playable item with the
// title and artist from the flags or the file's tags and the duration read by
// ffprobe, and optionally appends it to a collection:
//
//	transcoder -in <file> [-title T] [-artist A] [-kind track|episode] [-collection <uuid>]
//
// With -item it attaches the audio to an item that already exists:
//
//	transcoder -item <uuid> -in <file>
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/config"
	"github.com/emilianooferreyra/dubvault/internal/platform/database"
	"github.com/emilianooferreyra/dubvault/internal/transcode"
)

func main() {
	if err := run(); err != nil {
		slog.Error("transcode failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	opts, err := parseFlags(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Stat(opts.in); err != nil {
		return fmt.Errorf("input file: %w", err)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Ctrl+C or the timeout cancels ctx, and exec.CommandContext kills ffmpeg.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	tc := transcode.Transcoder{FFmpeg: cfg.FFmpegPath, FFprobe: cfg.FFprobePath}
	if opts.attach {
		return attach(ctx, db.New(pool), tc, cfg.MediaDir, opts)
	}
	return importNew(ctx, pool, tc, cfg.MediaDir, opts)
}

// attach transcodes the audio for an item that already exists.
func attach(ctx context.Context, q *db.Queries, tc transcode.Transcoder, mediaDir string, opts options) error {
	// Check before transcoding: the foreign key would reject the asset anyway,
	// but only after minutes of ffmpeg work.
	exists, err := q.PlayableItemExists(ctx, opts.item)
	if err != nil {
		return fmt.Errorf("check item: %w", err)
	}
	if !exists {
		return fmt.Errorf("item %s does not exist", opts.item)
	}

	start := time.Now()
	asset, err := publish(ctx, tc, opts.in, mediaDir, opts.item)
	if err != nil {
		return err
	}
	if err := q.UpsertAsset(ctx, asset); err != nil {
		return fmt.Errorf("save asset: %w", err)
	}

	slog.Info("transcoded", "item_id", opts.item, "manifest", asset.ManifestPath, "media_dir", mediaDir,
		"took", time.Since(start).Round(time.Millisecond))
	return nil
}

// importNew creates a playable item from the file. The database rows are
// written only after ffmpeg succeeds, so a failed transcode leaves nothing.
func importNew(ctx context.Context, pool txBeginnerQuerier, tc transcode.Transcoder, mediaDir string, opts options) error {
	meta, err := tc.Probe(ctx, opts.in)
	if err != nil {
		return err
	}
	item, err := newItem(opts, meta)
	if err != nil {
		return err
	}

	// Checked again under a lock when saving; this only avoids transcoding
	// for nothing.
	if opts.collection != nil {
		exists, err := db.New(pool).CollectionExists(ctx, *opts.collection)
		if err != nil {
			return fmt.Errorf("check collection: %w", err)
		}
		if !exists {
			return fmt.Errorf("collection %s does not exist", *opts.collection)
		}
	}

	// The ID is made here, not by the database, because the HLS folder is
	// named after it before the row exists. v7, like the column default.
	item.ID, err = uuid.NewV7()
	if err != nil {
		return fmt.Errorf("new item id: %w", err)
	}

	start := time.Now()
	asset, err := publish(ctx, tc, opts.in, mediaDir, item.ID)
	if err != nil {
		return err
	}
	position, err := saveNewItem(ctx, pool, item, asset, opts.collection)
	if err != nil {
		folder := filepath.Join(mediaDir, item.ID.String())
		removed, cleanupErr := discardAfterFailedSave(err, mediaDir, item.ID)
		switch {
		case cleanupErr != nil:
			slog.Warn("could not remove the folder of the failed import; delete it by hand",
				"item_id", item.ID, "folder", folder, "err", cleanupErr)
		case !removed:
			slog.Warn("the commit failed, so the import may be saved; its folder was kept. "+
				"If the item is not in the database, delete the folder by hand",
				"item_id", item.ID, "folder", folder)
		}
		return err
	}

	attrs := []any{"item_id", item.ID, "title", item.Title, "artist", item.Artist,
		"duration_ms", item.DurationMs, "manifest", asset.ManifestPath, "took", time.Since(start).Round(time.Millisecond)}
	if position != nil {
		attrs = append(attrs, "collection_id", *opts.collection, "position", *position)
	}
	slog.Info("imported", attrs...)
	return nil
}

// txBeginnerQuerier is satisfied by *pgxpool.Pool: it runs single queries
// and opens transactions.
type txBeginnerQuerier interface {
	db.DBTX
	txBeginner
}

// publish writes the HLS package for itemID, plus its cover when the file
// has one, and returns its asset row.
func publish(ctx context.Context, tc transcode.Transcoder, in, mediaDir string, itemID uuid.UUID) (db.UpsertAssetParams, error) {
	manifest, err := tc.Publish(ctx, in, mediaDir, itemID, transcode.DefaultRenditions)
	if err != nil {
		return db.UpsertAssetParams{}, err
	}
	renditions, err := json.Marshal(transcode.DefaultRenditions)
	if err != nil {
		return db.UpsertAssetParams{}, fmt.Errorf("encode renditions: %w", err)
	}
	artwork, err := cover(ctx, tc, in, mediaDir, itemID)
	if err != nil {
		return db.UpsertAssetParams{}, err
	}
	return db.UpsertAssetParams{ItemID: itemID, ManifestPath: manifest, Renditions: renditions, ArtworkPath: artwork}, nil
}

// cover extracts the file's embedded cover into the item folder Publish just
// wrote, and returns its path relative to mediaDir, or nil when there is no
// cover. A cover that fails to extract is logged and skipped: the audio is
// what matters, and the item shows the app's placeholder instead.
func cover(ctx context.Context, tc transcode.Transcoder, in, mediaDir string, itemID uuid.UUID) (*string, error) {
	// itemID is a UUID, so the path cannot escape mediaDir.
	rel := path.Join(itemID.String(), transcode.CoverFile)
	found, err := tc.ExtractCover(ctx, in, filepath.Join(mediaDir, filepath.FromSlash(rel)))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		slog.Warn("could not extract the cover; the item has no artwork", "item_id", itemID, "err", err)
		return nil, nil
	case !found:
		return nil, nil
	}
	return &rel, nil
}
