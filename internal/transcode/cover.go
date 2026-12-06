package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// CoverFile is the name of an item's cover, next to its HLS files.
const CoverFile = "cover.jpg"

// CoverSize is the side, in pixels, of the square cover. Lock screens and
// list rows show covers square; 600 is sharp on a phone and stays small.
const CoverSize = 600

// CoverArgs builds the ffmpeg command line that writes stream (the index of
// the embedded picture in in) to out as a square JPEG: the center of the
// picture, cropped to its shorter side, then scaled to CoverSize.
func CoverArgs(in, out string, stream int) []string {
	size := strconv.Itoa(CoverSize)
	return []string{"-hide_banner", "-loglevel", "error", "-y", "-i", in,
		"-map", "0:" + strconv.Itoa(stream), "-frames:v", "1",
		"-vf", "crop=w='min(iw,ih)':h='min(iw,ih)',scale=" + size + ":" + size + ",format=yuvj420p",
		"-c:v", "mjpeg", "-q:v", "3", "-f", "image2", "-update", "1", out,
	}
}

// ExtractCover writes the cover embedded in in (an ID3 or MP4 attached
// picture) to out as a CoverSize square JPEG. It reports false, and writes
// nothing, when in has no cover. ffmpeg writes to a temporary file next to
// out that is renamed only on success, so out is never half-written.
func (t Transcoder) ExtractCover(ctx context.Context, in, out string) (bool, error) {
	stream, found, err := t.coverStream(ctx, in)
	if err != nil || !found {
		return false, err
	}

	tmp, err := os.CreateTemp(filepath.Dir(out), ".tmp-cover-*.jpg")
	if err != nil {
		return false, fmt.Errorf("cover: create temp file: %w", err)
	}
	_ = tmp.Close()
	// After a successful rename tmp no longer exists, so this is a no-op.
	defer func() { _ = os.Remove(tmp.Name()) }()

	cmd := exec.CommandContext(ctx, t.binary(), CoverArgs(in, tmp.Name(), stream)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("cover: ffmpeg failed: %w: %s", err, tail(stderr.String(), 2048))
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return false, fmt.Errorf("cover: move into place: %w", err)
	}
	return true, nil
}

// coverStream finds the first attached picture in in. MP3 covers are video
// streams with the attached_pic disposition; a real video track is not one.
func (t Transcoder) coverStream(ctx context.Context, in string) (int, bool, error) {
	cmd := exec.CommandContext(ctx, t.probeBinary(),
		"-v", "error", "-select_streams", "v",
		"-show_entries", "stream=index:stream_disposition=attached_pic",
		"-of", "json", "--", in) // "--": a file named "-x.mp3" is not an option
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, false, fmt.Errorf("cover: ffprobe failed: %w: %s", err, tail(stderr.String(), 2048))
	}
	return parseCoverStream(stdout.Bytes())
}

func parseCoverStream(b []byte) (int, bool, error) {
	var out struct {
		Streams []struct {
			Index       int `json:"index"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return 0, false, fmt.Errorf("cover: decode ffprobe output: %w", err)
	}
	for _, s := range out.Streams {
		if s.Disposition.AttachedPic == 1 {
			return s.Index, true, nil
		}
	}
	return 0, false, nil
}
