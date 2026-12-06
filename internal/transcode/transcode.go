// Package transcode wraps ffmpeg: it turns one audio file into an HLS VOD
// package with several AAC renditions, so players can switch bitrate.
package transcode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// MasterPlaylist is the entry point a player loads; it lists every rendition.
const MasterPlaylist = "master.m3u8"

// segmentSeconds is the target HLS segment length. Shorter segments start
// playback and switch bitrate faster; longer ones mean fewer requests.
const segmentSeconds = 6

// Rendition is one bitrate of the same audio. It is stored as JSON in
// assets.renditions.
type Rendition struct {
	Name     string `json:"name"`     // folder name, e.g. "128k"
	Bitrate  int    `json:"bitrate"`  // bits per second
	Playlist string `json:"playlist"` // relative to the item folder
}

func rendition(kbps int) Rendition {
	name := strconv.Itoa(kbps) + "k"
	return Rendition{Name: name, Bitrate: kbps * 1000, Playlist: name + "/index.m3u8"}
}

// DefaultRenditions: low for bad networks, high for good ones.
var DefaultRenditions = []Rendition{rendition(64), rendition(128), rendition(256)}

// Transcoder runs ffmpeg and ffprobe. The zero value uses both from $PATH.
type Transcoder struct {
	FFmpeg  string
	FFprobe string
}

func (t Transcoder) binary() string {
	if t.FFmpeg == "" {
		return "ffmpeg"
	}
	return t.FFmpeg
}

// Args builds the ffmpeg command line. Compared with a minimal multi-variant
// HLS command it changes three things: rendition folders are named by bitrate (64k/
// instead of 0/), only the first audio stream is mapped (an input with two
// audio tracks would otherwise produce six renditions), and logs are reduced
// to errors so stderr stays short enough to quote.
func Args(in, outDir string, renditions []Rendition) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", in, "-vn"}
	for range renditions {
		args = append(args, "-map", "0:a:0")
	}
	args = append(args, "-c:a", "aac")

	streamMap := make([]string, 0, len(renditions))
	for i, r := range renditions {
		args = append(args, fmt.Sprintf("-b:a:%d", i), strconv.Itoa(r.Bitrate))
		streamMap = append(streamMap, fmt.Sprintf("a:%d,name:%s", i, r.Name))
	}

	return append(args,
		"-f", "hls",
		"-hls_time", strconv.Itoa(segmentSeconds),
		"-hls_playlist_type", "vod",
		"-hls_segment_filename", filepath.Join(outDir, "%v", "seg_%03d.ts"),
		"-master_pl_name", MasterPlaylist,
		"-var_stream_map", strings.Join(streamMap, " "),
		filepath.Join(outDir, "%v", "index.m3u8"),
	)
}

// Run transcodes in into outDir. The context bounds ffmpeg: cancelling it
// kills the process.
func (t Transcoder) Run(ctx context.Context, in, outDir string, renditions []Rendition) error {
	if len(renditions) == 0 {
		return errors.New("transcode: no renditions")
	}

	cmd := exec.CommandContext(ctx, t.binary(), Args(in, outDir, renditions)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("transcode: ffmpeg failed: %w: %s", err, tail(stderr.String(), 2048))
	}
	return nil
}

// Package is what Publish wrote, as paths relative to mediaDir: the values
// stored in assets.
type Package struct {
	Manifest string
	// Cover is empty when the input has no cover or it could not be
	// extracted; CoverErr then says why, if there was one to extract.
	Cover    string
	CoverErr error
}

// Publish transcodes into a temporary folder inside mediaDir, extracts the
// input's cover there, and only then swaps the folder into mediaDir/{itemID}.
// A reader never sees a half-written package, and a failed or cancelled run
// leaves the previous one (audio and cover) in place. A cover that fails to
// extract does not fail the run: the audio is what matters.
func (t Transcoder) Publish(ctx context.Context, in, mediaDir string, itemID uuid.UUID, renditions []Rendition) (Package, error) {
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return Package{}, fmt.Errorf("transcode: create media dir: %w", err)
	}

	tmp, err := os.MkdirTemp(mediaDir, ".tmp-"+itemID.String()+"-")
	if err != nil {
		return Package{}, fmt.Errorf("transcode: create temp dir: %w", err)
	}
	// After a successful rename tmp no longer exists, so this is a no-op.
	defer func() { _ = os.RemoveAll(tmp) }()

	if err := t.Run(ctx, in, tmp, renditions); err != nil {
		return Package{}, err
	}

	// itemID is a UUID, so these paths cannot escape mediaDir.
	pkg := Package{Manifest: path.Join(itemID.String(), MasterPlaylist)}
	found, err := t.ExtractCover(ctx, in, filepath.Join(tmp, CoverFile))
	switch {
	case ctx.Err() != nil:
		return Package{}, ctx.Err()
	case err != nil:
		pkg.CoverErr = err
	case found:
		pkg.Cover = path.Join(itemID.String(), CoverFile)
	}

	// itemID is a UUID, so the folder name cannot escape mediaDir.
	final := filepath.Join(mediaDir, itemID.String())
	if err := os.RemoveAll(final); err != nil {
		return Package{}, fmt.Errorf("transcode: remove previous package: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return Package{}, fmt.Errorf("transcode: move package into place: %w", err)
	}

	return pkg, nil
}

// tail keeps the end of ffmpeg's stderr, where the actual error is.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}
