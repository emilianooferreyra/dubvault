package transcode

import (
	"os"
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

// The same key in two cases: the lowercase one wins on every run, not
// whichever the map iteration reaches first.
func TestParseProbeTagChoiceIsDeterministic(t *testing.T) {
	js := []byte(`{"format": {"duration": "1", "tags": {"TITLE": "upper", "Title": "mixed", "title": "lower"}}}`)
	for range 50 {
		got, err := parseProbe(js)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "lower" {
			t.Fatalf("Title = %q, want lower", got.Title)
		}
	}
	// No lowercase key: the first key in byte order wins ("TITLE" < "Title").
	js = []byte(`{"format": {"duration": "1", "tags": {"Title": "mixed", "TITLE": "upper"}}}`)
	for range 50 {
		got, err := parseProbe(js)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "upper" {
			t.Fatalf("Title = %q, want upper", got.Title)
		}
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

// requireFFprobe skips tests that need ffprobe (and ffmpeg, to make input).
func requireFFprobe(t *testing.T) {
	t.Helper()
	requireFFmpeg(t)
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
}

func TestProbeReadsTagsAndDuration(t *testing.T) {
	requireFFprobe(t)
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

// A file name that starts with "-" is a file, not an ffprobe option.
func TestProbeReadsFileNamedLikeAnOption(t *testing.T) {
	requireFFprobe(t)
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=duration=1", "-c:a", "libmp3lame", filepath.Join(dir, "-song.mp3"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate tone: %v: %s", err, b)
	}
	t.Chdir(dir)

	got, err := (Transcoder{}).Probe(t.Context(), "-song.mp3")
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if got.DurationMs < 900 || got.DurationMs > 1100 {
		t.Errorf("DurationMs = %d, want about 1000", got.DurationMs)
	}
}

func TestProbeFailsOnNonAudio(t *testing.T) {
	requireFFprobe(t)
	bad := filepath.Join(t.TempDir(), "not-audio.mp3")
	if err := os.WriteFile(bad, []byte("this is not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := (Transcoder{}).Probe(t.Context(), bad)
	if err == nil || !strings.Contains(err.Error(), "ffprobe failed") || !strings.Contains(err.Error(), "not-audio.mp3") {
		t.Fatalf("err = %v, want an ffprobe failure naming the file", err)
	}
}
