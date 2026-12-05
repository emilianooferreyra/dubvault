package playback

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDownloadListsEveryFileOfOneRenditionWithLongLivedURLs(t *testing.T) {
	f := newFixture(t)

	rec := f.get(t, "/items/"+f.item.String()+"/download?rendition=64k")
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	var info DownloadInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Type != "hls" || info.Rendition != "64k" {
		t.Errorf("type = %q, rendition = %q; want hls, 64k", info.Type, info.Rendition)
	}
	// Download URLs live longer than stream URLs (1h), so a whole song fits.
	if left := time.Until(info.ExpiresAt); left < 5*time.Hour+59*time.Minute || left > 6*time.Hour {
		t.Errorf("expires_at is %v away, want about 6h", left)
	}

	// The client stores the playlist and its segments side by side, under the
	// names the playlist uses, and every URL serves the matching file.
	if !strings.HasSuffix(info.PlaylistURL, "/"+f.item.String()+"/64k/index.m3u8") {
		t.Errorf("playlist_url = %q, want the 64k playlist", info.PlaylistURL)
	}
	playlist := f.get(t, strings.TrimPrefix(info.PlaylistURL, baseURL))
	if playlist.Code != http.StatusOK || !strings.Contains(playlist.Body.String(), "seg_001.ts") {
		t.Fatalf("playlist fetch: status %d, body %q", playlist.Code, playlist.Body)
	}

	want := []struct{ path, body string }{{"seg_000.ts", "segment-bytes"}, {"seg_001.ts", "last-segment"}}
	if len(info.Segments) != len(want) {
		t.Fatalf("segments = %+v, want %d", info.Segments, len(want))
	}
	for i, w := range want {
		s := info.Segments[i]
		if s.Path != w.path {
			t.Errorf("segment %d path = %q, want %q", i, s.Path, w.path)
		}
		media := f.get(t, strings.TrimPrefix(s.URL, baseURL))
		if body, _ := io.ReadAll(media.Body); media.Code != http.StatusOK || string(body) != w.body {
			t.Errorf("segment %d fetch: status %d, body %q; want %q", i, media.Code, body, w.body)
		}
	}
}

func TestDownloadRejectsMissingOrUnknownRendition(t *testing.T) {
	f := newFixture(t)
	for name, query := range map[string]string{"missing": "", "unknown": "?rendition=999k", "path": "?rendition=..%2F64k"} {
		t.Run(name, func(t *testing.T) {
			rec := f.get(t, "/items/"+f.item.String()+"/download"+query)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_rendition" {
				t.Fatalf("status = %d, body %s; want 400 invalid_rendition", rec.Code, rec.Body)
			}
			// The message names the renditions the item has, so the client can pick one.
			if !strings.Contains(rec.Body.String(), "64k") {
				t.Errorf("message does not list the available renditions: %s", rec.Body)
			}
		})
	}
}

func TestDownloadWithoutAudioIsNotFound(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, "/items/"+uuid.NewString()+"/download?rendition=64k")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("status = %d, body %s; want 404 not_found", rec.Code, rec.Body)
	}
}

func TestDownloadRejectsInvalidID(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, "/items/nope/download?rendition=64k")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_id" {
		t.Fatalf("status = %d, body %s; want 400 invalid_id", rec.Code, rec.Body)
	}
}

// newPackage writes an HLS package for one item from files (paths relative
// to the item folder) and returns a Downloads that serves it.
func newPackage(t *testing.T, files map[string]string) (*Downloads, uuid.UUID, string) {
	t.Helper()
	mediaDir := t.TempDir()
	item := uuid.New()
	for name, body := range files {
		p := filepath.Join(mediaDir, item.String(), name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := NewDownloads(fakeStore{item: item.String() + "/master.m3u8"}, testSigner(t, time.Now()), baseURL, mediaDir)
	return d, item, mediaDir
}

// wantInternalError checks that err is neither "no audio" nor a client error.
func wantInternalError(t *testing.T, err error) {
	t.Helper()
	if err == nil || errors.Is(err, ErrNoStream) {
		t.Fatalf("err = %v, want an internal error", err)
	}
	if _, ok := errors.AsType[*UnknownRenditionError](err); ok {
		t.Fatalf("err = %v, want an internal error, not a client error", err)
	}
}

// A playlist that points outside its rendition folder is a broken package,
// not a file to sign.
func TestDownloadRefusesSegmentsOutsideTheRendition(t *testing.T) {
	d, item, _ := newPackage(t, map[string]string{
		"master.m3u8":    "#EXTM3U\n64k/index.m3u8\n",
		"64k/index.m3u8": "#EXTM3U\n../secret.ts\n",
	})
	_, err := d.Download(context.Background(), item, "64k")
	wantInternalError(t, err)
}

// A playlist over the read limit must fail, not come back cut, with
// segments missing from the list.
func TestDownloadRefusesPlaylistOverTheLimit(t *testing.T) {
	line := "#EXTINF:6.0,\nseg_000.ts\n"
	big := "#EXTM3U\n" + strings.Repeat(line, maxPlaylistBytes/len(line)+1)
	d, item, _ := newPackage(t, map[string]string{
		"master.m3u8":    "#EXTM3U\n64k/index.m3u8\n",
		"64k/index.m3u8": big,
	})
	_, err := d.Download(context.Background(), item, "64k")
	wantInternalError(t, err)

	// A playlist of exactly the limit is still read.
	exact := big[:maxPlaylistBytes]
	exact = exact[:strings.LastIndex(exact, "\n")+1]
	exact += strings.Repeat("#", maxPlaylistBytes-len(exact))
	d, item, _ = newPackage(t, map[string]string{
		"master.m3u8":    "#EXTM3U\n64k/index.m3u8\n",
		"64k/index.m3u8": exact,
	})
	if _, err := d.Download(context.Background(), item, "64k"); err != nil {
		t.Fatalf("playlist of exactly %d bytes: %v", maxPlaylistBytes, err)
	}
}

// Publishing an item again replaces its files under the same segment names.
// The version changes, so a client that resumes a download knows that the
// segments it saved belong to the old audio.
func TestDownloadVersionChangesWhenTheAudioIsPublishedAgain(t *testing.T) {
	d, item, mediaDir := newPackage(t, map[string]string{
		"master.m3u8":    "#EXTM3U\n64k/index.m3u8\n",
		"64k/index.m3u8": "#EXTM3U\nseg_000.ts\n",
	})
	first, err := d.Download(context.Background(), item, "64k")
	if err != nil {
		t.Fatal(err)
	}
	if first.Version == "" {
		t.Fatal("version is empty")
	}
	again, err := d.Download(context.Background(), item, "64k")
	if err != nil {
		t.Fatal(err)
	}
	if again.Version != first.Version {
		t.Fatalf("version changed with no new publish: %q, then %q", first.Version, again.Version)
	}

	// Same content, new files: what Publish does when it swaps the folder.
	playlist := filepath.Join(mediaDir, item.String(), "64k", "index.m3u8")
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(playlist, later, later); err != nil {
		t.Fatal(err)
	}
	republished, err := d.Download(context.Background(), item, "64k")
	if err != nil {
		t.Fatal(err)
	}
	if republished.Version == first.Version {
		t.Fatalf("version %q did not change after a new publish", first.Version)
	}
}
