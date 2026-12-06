package transcode

import (
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// withCover writes a short MP3 whose embedded cover is a w x h PNG: green
// in the middle with red bands on the left and right, so a center crop to a
// square keeps only green.
func withCover(t *testing.T, w, h int) string {
	t.Helper()
	dir := t.TempDir()
	band := (w - h) / 2
	png := filepath.Join(dir, "cover.png")
	size := strconv.Itoa(w) + "x" + strconv.Itoa(h)
	ffmpeg(t, "-f", "lavfi", "-i", "color=c=green:s="+size+
		",drawbox=x=0:y=0:w="+strconv.Itoa(band)+":h="+strconv.Itoa(h)+":color=red:t=fill"+
		",drawbox=x="+strconv.Itoa(w-band)+":y=0:w="+strconv.Itoa(band)+":h="+strconv.Itoa(h)+":color=red:t=fill",
		"-frames:v", "1", png)

	out := filepath.Join(dir, "song.mp3")
	ffmpeg(t, "-i", tone(t, "2"), "-i", png, "-map", "0:a", "-map", "1:v",
		"-c:a", "copy", "-c:v", "png", "-id3v2_version", "3", "-disposition:v", "attached_pic", out)
	return out
}

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	args = append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
	if b, err := exec.CommandContext(t.Context(), "ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v: %s", args, err, b)
	}
}

func decodeJPEG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatalf("%s is not a JPEG: %v", path, err)
	}
	return img
}

func TestExtractCoverCropsToASquare(t *testing.T) {
	requireFFprobe(t)
	for _, size := range [][2]int{{1280, 720}, {640, 480}} {
		t.Run(strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1]), func(t *testing.T) {
			in := withCover(t, size[0], size[1])
			out := filepath.Join(t.TempDir(), CoverFile)

			found, err := (Transcoder{}).ExtractCover(t.Context(), in, out)
			if err != nil || !found {
				t.Fatalf("ExtractCover = %v, %v; want true, nil", found, err)
			}

			img := decodeJPEG(t, out)
			if b := img.Bounds(); b.Dx() != CoverSize || b.Dy() != CoverSize {
				t.Fatalf("cover is %dx%d, want %dx%d", b.Dx(), b.Dy(), CoverSize, CoverSize)
			}
			// The red bands were outside the center square: every edge is green.
			for _, p := range []image.Point{{2, 2}, {CoverSize - 3, 2}, {2, CoverSize - 3}, {CoverSize - 3, CoverSize - 3}, {CoverSize / 2, CoverSize / 2}} {
				r, g, _, _ := img.At(p.X, p.Y).RGBA()
				if g < 0x6000 || r > 0x3000 {
					t.Errorf("pixel %v = r %#x g %#x, want green (not cropped to the center)", p, r, g)
				}
			}
			assertOnlyFile(t, filepath.Dir(out), CoverFile)
		})
	}
}

func TestExtractCoverWithoutCoverIsNotAnError(t *testing.T) {
	requireFFprobe(t)
	out := filepath.Join(t.TempDir(), CoverFile)

	found, err := (Transcoder{}).ExtractCover(t.Context(), tone(t, "1"), out)
	if err != nil || found {
		t.Fatalf("ExtractCover = %v, %v; want false, nil", found, err)
	}
	assertOnlyFile(t, filepath.Dir(out))
}

// A failed ffmpeg run leaves neither the cover nor its temporary file.
func TestExtractCoverFailureLeavesNoFile(t *testing.T) {
	requireFFprobe(t)
	in := withCover(t, 640, 480)
	out := filepath.Join(t.TempDir(), CoverFile)

	broken := Transcoder{FFmpeg: filepath.Join(t.TempDir(), "no-such-ffmpeg")}
	if _, err := broken.ExtractCover(t.Context(), in, out); err == nil {
		t.Fatal("ExtractCover succeeded with a missing ffmpeg")
	}
	assertOnlyFile(t, filepath.Dir(out))
}

// assertOnlyFile fails unless dir holds exactly the given names.
func assertOnlyFile(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != len(names) || (len(names) == 1 && got[0] != names[0]) {
		t.Errorf("%s has %v, want %v", dir, got, names)
	}
}
