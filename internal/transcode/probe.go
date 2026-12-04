package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// Metadata is what ffprobe reads from an audio file. Title and Artist are
// empty when the file has no such tag.
type Metadata struct {
	Title      string
	Artist     string
	DurationMs int32
}

func (t Transcoder) probeBinary() string {
	if t.FFprobe == "" {
		return "ffprobe"
	}
	return t.FFprobe
}

// Probe reads the duration and the title and artist tags of in.
func (t Transcoder) Probe(ctx context.Context, in string) (Metadata, error) {
	// Format tags hold ID3 (MP3) and MP4 tags; the first audio stream's tags
	// hold Vorbis comments (FLAC, Ogg, Opus).
	cmd := exec.CommandContext(ctx, t.probeBinary(),
		"-v", "error", "-select_streams", "a:0",
		"-show_entries", "format=duration:format_tags:stream_tags",
		"-of", "json", "--", in) // "--": a file named "-x.mp3" is not an option
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return Metadata{}, fmt.Errorf("probe: ffprobe failed: %w: %s", err, tail(stderr.String(), 2048))
	}
	return parseProbe(stdout.Bytes())
}

type probeOutput struct {
	Streams []struct {
		Tags map[string]string `json:"tags"`
	} `json:"streams"`
	Format struct {
		Duration string            `json:"duration"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
}

func parseProbe(b []byte) (Metadata, error) {
	var out probeOutput
	if err := json.Unmarshal(b, &out); err != nil {
		return Metadata{}, fmt.Errorf("probe: decode ffprobe output: %w", err)
	}

	seconds, err := strconv.ParseFloat(out.Format.Duration, 64)
	if err != nil {
		return Metadata{}, fmt.Errorf("probe: no duration in the file (%q)", out.Format.Duration)
	}
	ms := math.Round(seconds * 1000)
	// duration_ms is a positive integer column.
	if ms < 1 || ms > math.MaxInt32 {
		return Metadata{}, fmt.Errorf("probe: duration %ss is out of range", out.Format.Duration)
	}

	sources := []map[string]string{out.Format.Tags}
	for _, s := range out.Streams {
		sources = append(sources, s.Tags)
	}
	return Metadata{
		Title:      tag(sources, "title"),
		Artist:     tag(sources, "artist"),
		DurationMs: int32(ms),
	}, nil
}

// tag returns the first non-empty value of key, compared without case
// ("TITLE" in Vorbis comments, "title" in ID3). Within one source the exact
// lowercase key wins, then other spellings in byte order, so the result never
// depends on map iteration order.
func tag(sources []map[string]string, key string) string {
	for _, tags := range sources {
		if v := strings.TrimSpace(tags[key]); v != "" {
			return v
		}
		for _, k := range slices.Sorted(maps.Keys(tags)) {
			if v := strings.TrimSpace(tags[k]); strings.EqualFold(k, key) && v != "" {
				return v
			}
		}
	}
	return ""
}
