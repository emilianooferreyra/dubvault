package transcode

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestArgs(t *testing.T) {
	args := Args("in.mp3", "out", DefaultRenditions)
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"-i in.mp3",
		"-c:a aac",
		"-b:a:0 64000", "-b:a:1 128000", "-b:a:2 256000",
		"-hls_time 6",
		"-hls_playlist_type vod",
		"-master_pl_name master.m3u8",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q:\n%s", want, joined)
		}
	}

	// One input audio stream mapped once per rendition.
	if n := strings.Count(joined, "-map 0:a:0"); n != len(DefaultRenditions) {
		t.Errorf("got %d -map, want %d", n, len(DefaultRenditions))
	}

	i := slices.Index(args, "-var_stream_map")
	if i < 0 || args[i+1] != "a:0,name:64k a:1,name:128k a:2,name:256k" {
		t.Errorf("var_stream_map = %v", args[i+1:i+2])
	}
	if last := args[len(args)-1]; last != filepath.Join("out", "%v", "index.m3u8") {
		t.Errorf("output = %q", last)
	}
}

// requireFFmpeg skips tests that need the real binary. CI installs it.
func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
}

// tone writes a short MP3 sine wave, so tests never depend on real music.
func tone(t *testing.T, seconds string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "tone.mp3")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration="+seconds, "-c:a", "libmp3lame", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate tone: %v: %s", err, b)
	}
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPublishWritesHLSPackage(t *testing.T) {
	requireFFprobe(t)
	mediaDir := t.TempDir()
	itemID := uuid.New()
	in := tone(t, "14")

	// Publishing twice must replace the package and leave no temp folders.
	for range 2 {
		pkg, err := (Transcoder{}).Publish(t.Context(), in, mediaDir, itemID, DefaultRenditions)
		if err != nil {
			t.Fatalf("Publish: %v", err)
		}
		if want := itemID.String() + "/master.m3u8"; pkg.Manifest != want {
			t.Errorf("manifest = %q, want %q", pkg.Manifest, want)
		}
	}

	itemDir := filepath.Join(mediaDir, itemID.String())
	master := readFile(t, filepath.Join(itemDir, "master.m3u8"))
	if n := strings.Count(master, "#EXT-X-STREAM-INF"); n != 3 {
		t.Errorf("master has %d variants, want 3:\n%s", n, master)
	}

	for _, r := range DefaultRenditions {
		if !strings.Contains(master, r.Playlist) {
			t.Errorf("master does not reference %s", r.Playlist)
		}
		playlist := readFile(t, filepath.Join(itemDir, r.Playlist))
		if !strings.Contains(playlist, "#EXT-X-ENDLIST") {
			t.Errorf("%s is not a finished VOD playlist", r.Playlist)
		}
		segs, _ := filepath.Glob(filepath.Join(itemDir, r.Name, "seg_*.ts"))
		if len(segs) < 2 {
			t.Errorf("%s has %d segments, want at least 2 for 14s of audio", r.Name, len(segs))
		}
	}

	entries, err := os.ReadDir(mediaDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != itemID.String() {
		t.Errorf("media dir has %v, want only the item folder", entries)
	}
}

func TestPublishFailureKeepsNothing(t *testing.T) {
	requireFFprobe(t)
	mediaDir := t.TempDir()
	bad := filepath.Join(t.TempDir(), "not-audio.mp3")
	if err := os.WriteFile(bad, []byte("this is not audio"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := (Transcoder{}).Publish(t.Context(), bad, mediaDir, uuid.New(), DefaultRenditions)
	if err == nil || !strings.Contains(err.Error(), "ffmpeg failed") {
		t.Fatalf("err = %v, want an ffmpeg failure with its stderr", err)
	}

	entries, _ := os.ReadDir(mediaDir)
	if len(entries) != 0 {
		t.Errorf("media dir has %v after a failure, want it empty", entries)
	}
}
