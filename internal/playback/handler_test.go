package playback

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const baseURL = "http://api.test"

type fakeStore map[uuid.UUID]string

func (f fakeStore) GetAssetManifest(_ context.Context, itemID uuid.UUID) (string, error) {
	m, ok := f[itemID]
	if !ok {
		return "", pgx.ErrNoRows
	}
	return m, nil
}

type fixture struct {
	mux    *http.ServeMux
	signer *Signer
	item   uuid.UUID
}

// newFixture lays out a media dir with one transcoded item, plus a file the
// item's URLs must never reach (media/secret.m3u8).
func newFixture(t *testing.T) fixture {
	t.Helper()
	mediaDir := t.TempDir()
	item := uuid.New()
	files := map[string]string{
		filepath.Join(item.String(), "master.m3u8"):       "#EXTM3U\n64k/index.m3u8\n",
		filepath.Join(item.String(), "64k", "index.m3u8"): "#EXTM3U\n#EXTINF:6.0,\nseg_000.ts\n#EXTINF:2.5,\nseg_001.ts\n#EXT-X-ENDLIST\n",
		filepath.Join(item.String(), "64k", "seg_000.ts"): "segment-bytes",
		filepath.Join(item.String(), "64k", "seg_001.ts"): "last-segment",
		filepath.Join(item.String(), "notes.txt"):         "not media",
		"secret.m3u8": "#EXTM3U\nsecret\n",
	}
	for name, body := range files {
		p := filepath.Join(mediaDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	signer := testSigner(t, time.Now())
	store := fakeStore{item: item.String() + "/master.m3u8"}
	downloadSigner, err := NewSigner([]byte(strings.Repeat("k", MinSecretBytes)), 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	downloads := NewDownloads(store, downloadSigner, baseURL+"/", mediaDir)
	h := NewHandler(NewService(store, signer, baseURL+"/"), downloads, signer, mediaDir, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	h.Register(mux, func(next http.Handler) http.Handler { return next })
	return fixture{mux: mux, signer: signer, item: item}
}

func (f fixture) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func (f fixture) mediaURL(item uuid.UUID, file string) string {
	token, exp := f.signer.Sign(item)
	return "/media/" + token + "/" + strconv.FormatInt(exp.Unix(), 10) + "/" + item.String() + "/" + file
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %q", rec.Body.String())
	}
	return body.Error.Code
}

func TestStreamReturnsSignedManifestURLThatServes(t *testing.T) {
	f := newFixture(t)

	rec := f.get(t, "/items/"+f.item.String()+"/stream")
	if rec.Code != http.StatusOK {
		t.Fatalf("stream status = %d, body %s", rec.Code, rec.Body)
	}
	var info StreamInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Type != "hls" {
		t.Errorf("type = %q, want hls", info.Type)
	}
	wantPrefix := baseURL + "/media/"
	wantSuffix := "/" + strconv.FormatInt(info.ExpiresAt.Unix(), 10) + "/" + f.item.String() + "/master.m3u8"
	if !strings.HasPrefix(info.ManifestURL, wantPrefix) || !strings.HasSuffix(info.ManifestURL, wantSuffix) {
		t.Fatalf("manifest_url = %q, want %s{token}%s", info.ManifestURL, wantPrefix, wantSuffix)
	}
	if left := time.Until(info.ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("expires_at is %v away, want about 1h", left)
	}

	// The client fetches the manifest at the URL it was given.
	media := f.get(t, strings.TrimPrefix(info.ManifestURL, baseURL))
	if media.Code != http.StatusOK || !strings.HasPrefix(media.Body.String(), "#EXTM3U") {
		t.Fatalf("manifest fetch: status %d, body %q", media.Code, media.Body)
	}
}

func TestStreamWithoutAudioIsNotFound(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, "/items/"+uuid.NewString()+"/stream")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("status = %d, body %s; want 404 not_found", rec.Code, rec.Body)
	}
}

func TestStreamRejectsInvalidID(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, "/items/nope/stream")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_id" {
		t.Fatalf("status = %d, body %s; want 400 invalid_id", rec.Code, rec.Body)
	}
}

func TestMediaServesManifestAndSegments(t *testing.T) {
	f := newFixture(t)
	cases := map[string]struct{ ctype, body string }{
		"master.m3u8":    {"application/vnd.apple.mpegurl", "#EXTM3U\n64k/index.m3u8\n"},
		"64k/seg_000.ts": {"video/mp2t", "segment-bytes"},
	}
	for file, want := range cases {
		t.Run(file, func(t *testing.T) {
			rec := f.get(t, f.mediaURL(f.item, file))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); got != want.ctype {
				t.Errorf("Content-Type = %q, want %q", got, want.ctype)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
				t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
			}
			if body, _ := io.ReadAll(rec.Body); string(body) != want.body {
				t.Errorf("body = %q, want %q", body, want.body)
			}
		})
	}
}

func TestMediaRejectsBadSignatures(t *testing.T) {
	f := newFixture(t)
	token, exp := f.signer.Sign(f.item)
	rawExp := strconv.FormatInt(exp.Unix(), 10)
	otherToken, _ := f.signer.Sign(uuid.New())

	cases := map[string]string{
		"token of another item": "/media/" + otherToken + "/" + rawExp + "/" + f.item.String() + "/master.m3u8",
		"forged later exp":      "/media/" + token + "/" + strconv.FormatInt(exp.Unix()+60, 10) + "/" + f.item.String() + "/master.m3u8",
		"item is not a UUID":    "/media/" + token + "/" + rawExp + "/not-a-uuid/master.m3u8",
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			rec := f.get(t, target)
			if rec.Code != http.StatusForbidden || errorCode(t, rec) != "invalid_signature" {
				t.Fatalf("status = %d, body %s; want 403 invalid_signature", rec.Code, rec.Body)
			}
		})
	}
}

func TestMediaRejectsExpiredURL(t *testing.T) {
	f := newFixture(t)
	target := f.mediaURL(f.item, "master.m3u8")
	f.signer.now = func() time.Time { return time.Now().Add(2 * time.Hour) }

	rec := f.get(t, target)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "url_expired" {
		t.Fatalf("status = %d, body %s; want 403 url_expired", rec.Code, rec.Body)
	}
}

func TestMediaOnlyServesHLSFilesOfTheSignedItem(t *testing.T) {
	f := newFixture(t)
	cases := map[string]string{
		"missing file":              "64k/seg_999.ts",
		"file type outside HLS":     "notes.txt",
		"directory":                 "64k",
		"escape with encoded slash": "..%2Fsecret.m3u8",
	}
	for name, file := range cases {
		t.Run(name, func(t *testing.T) {
			rec := f.get(t, f.mediaURL(f.item, file))
			if rec.Code == http.StatusOK {
				t.Fatalf("served %q: %q", file, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatalf("leaked a file outside the item folder: %q", rec.Body)
			}
		})
	}
}

func TestOpenMediaStaysInsideItemFolder(t *testing.T) {
	mediaDir := t.TempDir()
	item := uuid.New()
	if err := os.MkdirAll(filepath.Join(mediaDir, item.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "secret.m3u8"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mediaDir, item.String(), "link.m3u8")
	if err := os.Symlink(filepath.Join(mediaDir, "secret.m3u8"), link); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"../secret.m3u8", "link.m3u8"} {
		if f, _, err := openMedia(mediaDir, item, name); err == nil {
			_ = f.Close()
			t.Errorf("openMedia(%q) escaped the item folder", name)
		}
	}
}
