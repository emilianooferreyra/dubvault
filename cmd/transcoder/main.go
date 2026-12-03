// Command transcoder turns one audio file into HLS for a playable item and
// records it in assets:
//
//	transcoder -item <uuid> -in <file.mp3>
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
	itemFlag := flag.String("item", "", "playable item UUID (required)")
	in := flag.String("in", "", "input audio file (required)")
	timeout := flag.Duration("timeout", 10*time.Minute, "maximum transcoding time")
	flag.Parse()

	itemID, err := uuid.Parse(*itemFlag)
	if err != nil {
		return fmt.Errorf("-item must be a UUID: %w", err)
	}
	if *in == "" {
		return errors.New("-in is required")
	}
	if _, err := os.Stat(*in); err != nil {
		return fmt.Errorf("input file: %w", err)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Ctrl+C or the timeout cancels ctx, and exec.CommandContext kills ffmpeg.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	q := db.New(pool)

	// Check before transcoding: the foreign key would reject the asset anyway,
	// but only after minutes of ffmpeg work.
	exists, err := q.PlayableItemExists(ctx, itemID)
	if err != nil {
		return fmt.Errorf("check item: %w", err)
	}
	if !exists {
		return fmt.Errorf("item %s does not exist", itemID)
	}

	start := time.Now()
	tc := transcode.Transcoder{FFmpeg: cfg.FFmpegPath}
	manifest, err := tc.Publish(ctx, *in, cfg.MediaDir, itemID, transcode.DefaultRenditions)
	if err != nil {
		return err
	}

	renditions, err := json.Marshal(transcode.DefaultRenditions)
	if err != nil {
		return fmt.Errorf("encode renditions: %w", err)
	}
	err = q.UpsertAsset(ctx, db.UpsertAssetParams{
		ItemID:       itemID,
		ManifestPath: manifest,
		Renditions:   renditions,
	})
	if err != nil {
		return fmt.Errorf("save asset: %w", err)
	}

	slog.Info("transcoded", "item_id", itemID, "manifest", manifest, "media_dir", cfg.MediaDir,
		"took", time.Since(start).Round(time.Millisecond))
	return nil
}
