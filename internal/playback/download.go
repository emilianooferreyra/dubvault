package playback

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// maxPlaylistBytes bounds how much of a playlist is read. A song of one hour
// in 6-second segments is about 600 lines, far below this.
const maxPlaylistBytes = 1 << 20

// UnknownRenditionError means the client asked for a rendition the item does
// not have. Available lists the ones it has, for the error message.
type UnknownRenditionError struct {
	Requested string
	Available []string
}

func (e *UnknownRenditionError) Error() string {
	return fmt.Sprintf("rendition %q not found; available: %s", e.Requested, strings.Join(e.Available, ", "))
}

// DownloadFile is one file the client saves, under Path, next to the playlist.
type DownloadFile struct {
	Path string `json:"path"`
	URL  string `json:"url"`
}

// DownloadInfo is what GET /items/{id}/download returns: one rendition's
// playlist and every segment it lists, all signed with the same expiry.
type DownloadInfo struct {
	Type      string `json:"type"`
	Rendition string `json:"rendition"`
	// Version changes each time the item's audio is published again. A
	// client that resumes a download with another version starts over.
	Version     string         `json:"version"`
	PlaylistURL string         `json:"playlist_url"`
	Segments    []DownloadFile `json:"segments"`
	ExpiresAt   time.Time      `json:"expires_at"`
}

// Downloads signs the files of one rendition so the client can save them
// and play them offline. Its signer has a longer TTL than streaming
// (DOWNLOAD_URL_TTL) and the same secret, so /media accepts its URLs.
type Downloads struct {
	store    Store
	signer   *Signer
	baseURL  string
	mediaDir string
}

func NewDownloads(store Store, signer *Signer, baseURL, mediaDir string) *Downloads {
	return &Downloads{store: store, signer: signer, baseURL: strings.TrimRight(baseURL, "/"), mediaDir: mediaDir}
}

// Download reads the item's master playlist to find the rendition, then that
// rendition's playlist to list its segments. Reading the playlists instead of
// the folder means the client gets exactly the files the player will ask for.
func (d *Downloads) Download(ctx context.Context, itemID uuid.UUID, rendition string) (DownloadInfo, error) {
	manifest, err := d.store.GetAssetManifest(ctx, itemID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DownloadInfo{}, ErrNoStream
	}
	if err != nil {
		return DownloadInfo{}, fmt.Errorf("get asset: %w", err)
	}
	masterName, ok := strings.CutPrefix(manifest, itemID.String()+"/")
	if !ok {
		return DownloadInfo{}, fmt.Errorf("asset %s: manifest %q is outside the item folder", itemID, manifest)
	}

	variants, _, err := d.readPlaylist(itemID, masterName)
	if err != nil {
		return DownloadInfo{}, err
	}
	// A variant line is "{rendition}/index.m3u8", relative to the master.
	masterDir := path.Dir(masterName)
	var playlist string
	available := make([]string, 0, len(variants))
	for _, v := range variants {
		name := path.Base(path.Dir(v))
		available = append(available, name)
		if name == rendition {
			playlist = path.Join(masterDir, v)
		}
	}
	if playlist == "" {
		return DownloadInfo{}, &UnknownRenditionError{Requested: rendition, Available: available}
	}

	segments, written, err := d.readPlaylist(itemID, playlist)
	if err != nil {
		return DownloadInfo{}, err
	}

	token, exp := d.signer.Sign(itemID)
	prefix := d.baseURL + "/media/" + token + "/" + strconv.FormatInt(exp.Unix(), 10) + "/" + itemID.String() + "/"
	info := DownloadInfo{
		Type:      "hls",
		Rendition: rendition,
		// Publishing again writes new files under the same names, so the
		// time the playlist was written tells one package from the next.
		Version:     strconv.FormatInt(written.UnixNano(), 10),
		PlaylistURL: prefix + playlist,
		Segments:    make([]DownloadFile, 0, len(segments)),
		ExpiresAt:   exp,
	}
	renditionDir := path.Dir(playlist)
	for _, s := range segments {
		// The client saves each segment next to the playlist under the same
		// name, so the local copy plays with no rewriting. A name with a
		// folder in it would break that, and ".." would leave the rendition.
		if s != path.Base(s) || s == ".." {
			return DownloadInfo{}, fmt.Errorf("item %s: playlist %q lists %q outside its folder", itemID, playlist, s)
		}
		info.Segments = append(info.Segments, DownloadFile{Path: s, URL: prefix + path.Join(renditionDir, s)})
	}
	return info, nil
}

// readPlaylist returns the URI lines of an HLS playlist (every line that is
// not blank and not a # tag or comment) and the time the file was written.
func (d *Downloads) readPlaylist(itemID uuid.UUID, name string) ([]string, time.Time, error) {
	f, info, err := openMedia(d.mediaDir, itemID, name)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("item %s: open %q: %w", itemID, name, err)
	}
	defer f.Close()

	// One byte over the limit tells a playlist that is too long from one
	// that ends exactly at it, so a long playlist fails instead of coming
	// back cut, with segments missing.
	data, err := io.ReadAll(io.LimitReader(f, maxPlaylistBytes+1))
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("item %s: read %q: %w", itemID, name, err)
	}
	if len(data) > maxPlaylistBytes {
		return nil, time.Time{}, fmt.Errorf("item %s: playlist %q is over %d bytes", itemID, name, maxPlaylistBytes)
	}

	var uris []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			uris = append(uris, line)
		}
	}
	return uris, info.ModTime(), sc.Err()
}
