package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/dbtest"
	"github.com/emilianooferreyra/dubvault/internal/transcode"
)

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	args = append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
	if b, err := exec.CommandContext(t.Context(), "ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v: %s", args, err, b)
	}
}

// song writes a short MP3, with a 16:9 PNG cover when withCover is set, like
// the ones the library is imported from.
func song(t *testing.T, withCover bool) string {
	t.Helper()
	dir := t.TempDir()
	audio := filepath.Join(dir, "tone.mp3")
	ffmpeg(t, "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", audio)
	if !withCover {
		return audio
	}
	png := filepath.Join(dir, "cover.png")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=size=1280x720", "-frames:v", "1", png)
	out := filepath.Join(dir, "song.mp3")
	ffmpeg(t, "-i", audio, "-i", png, "-map", "0:a", "-map", "1:v",
		"-c:a", "copy", "-c:v", "png", "-id3v2_version", "3", "-disposition:v", "attached_pic", out)
	return out
}

// Both the import and the attach path go through publish, so the cover is
// written next to the HLS files and recorded in the asset row.
func TestPublishExtractsTheCover(t *testing.T) {
	mediaDir := t.TempDir()
	item := uuid.New()

	asset, err := publish(t.Context(), transcode.Transcoder{}, song(t, true), mediaDir, item)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	want := item.String() + "/" + transcode.CoverFile
	if asset.ArtworkPath == nil || *asset.ArtworkPath != want {
		t.Fatalf("artwork_path = %v, want %q", asset.ArtworkPath, want)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, filepath.FromSlash(want))); err != nil {
		t.Errorf("cover file: %v", err)
	}

	// Publishing again from a file without a cover drops the old one.
	asset, err = publish(t.Context(), transcode.Transcoder{}, song(t, false), mediaDir, item)
	if err != nil {
		t.Fatalf("publish without cover: %v", err)
	}
	if asset.ArtworkPath != nil {
		t.Errorf("artwork_path = %q, want nil for a file without a cover", *asset.ArtworkPath)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, filepath.FromSlash(want))); !os.IsNotExist(err) {
		t.Errorf("old cover still there: %v", err)
	}
}

func TestUpsertAssetStoresArtworkPath(t *testing.T) {
	pool := dbtest.New(t)
	ctx := t.Context()
	q := db.New(pool)
	item := db.CreatePlayableItemParams{ID: uuid.New(), Kind: "track", Title: "T", Artist: "A", DurationMs: 1000}
	cover := item.ID.String() + "/cover.jpg"
	asset := db.UpsertAssetParams{ItemID: item.ID, ManifestPath: item.ID.String() + "/master.m3u8", Renditions: []byte("[]"), ArtworkPath: &cover}

	if _, err := saveNewItem(ctx, pool, item, asset, nil); err != nil {
		t.Fatalf("saveNewItem: %v", err)
	}
	got, err := q.GetAssetArtwork(ctx, item.ID)
	if err != nil || got == nil || *got != cover {
		t.Fatalf("artwork_path = %v, %v; want %q", got, err, cover)
	}

	// Re-transcoding from a file without a cover clears it.
	asset.ArtworkPath = nil
	if err := q.UpsertAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetAssetArtwork(ctx, item.ID); err != nil || got != nil {
		t.Errorf("after upsert without cover: artwork_path = %v, %v; want nil", got, err)
	}
}
