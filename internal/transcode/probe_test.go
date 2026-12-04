package transcode

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseProbe(t *testing.T) {
	cases := map[string]struct {
		json string
		want Metadata
	}{
		"format tags, duration rounded to ms": {
			json: `{"format": {"duration": "183.4567", "tags": {"title": "Lithium", "artist": "Nirvana"}}}`,
			want: Metadata{Title: "Lithium", Artist: "Nirvana", DurationMs: 183457},
		},
		"stream tags with capital keys (FLAC, Ogg)": {
			json: `{"streams": [{"tags": {"TITLE": "Polly", "ARTIST": "Nirvana"}}], "format": {"duration": "2.0"}}`,
			want: Metadata{Title: "Polly", Artist: "Nirvana", DurationMs: 2000},
		},
		"format tags win over stream tags": {
			json: `{"streams": [{"tags": {"title": "stream"}}], "format": {"duration": "1", "tags": {"Title": "format"}}}`,
			want: Metadata{Title: "format", DurationMs: 1000},
		},
		"no tags, spaces trimmed": {
			json: `{"format": {"duration": "1.5", "tags": {"title": "  "}}}`,
			want: Metadata{DurationMs: 1500},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := parseProbe([]byte(c.json))
			if err != nil {
				t.Fatalf("parseProbe: %v", err)
			}
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestParseProbeRejectsBadDuration(t *testing.T) {
	for name, js := range map[string]string{
		"missing":      `{"format": {}}`,
		"not a number": `{"format": {"duration": "N/A"}}`,
		"zero":         `{"format": {"duration": "0.0001"}}`,
		"too long":     `{"format": {"duration": "9999999"}}`,
		"not json":     `ffprobe said no`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseProbe([]byte(js)); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestProbeReadsTagsAndDuration(t *testing.T) {
	requireFFmpeg(t)
	in := filepath.Join(t.TempDir(), "tagged.mp3")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3", "-c:a", "libmp3lame",
		"-metadata", "title=Test Tone", "-metadata", "artist=Dubvault", in)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate tagged tone: %v: %s", err, b)
	}

	got, err := (Transcoder{}).Probe(t.Context(), in)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if got.Title != "Test Tone" || got.Artist != "Dubvault" {
		t.Errorf("tags = %q / %q, want Test Tone / Dubvault", got.Title, got.Artist)
	}
	// MP3 encoding adds a few ms of padding.
	if got.DurationMs < 2900 || got.DurationMs > 3100 {
		t.Errorf("DurationMs = %d, want about 3000", got.DurationMs)
	}
}

func TestProbeFailsOnNonAudio(t *testing.T) {
	requireFFmpeg(t)
	_, err := (Transcoder{}).Probe(t.Context(), filepath.Join(t.TempDir(), "missing.mp3"))
	if err == nil || !strings.Contains(err.Error(), "ffprobe failed") {
		t.Fatalf("err = %v, want an ffprobe failure", err)
	}
}
