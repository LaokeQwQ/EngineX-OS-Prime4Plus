package webui

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// Discussion 567, covers: what a linked player shows of a track on a rekordbox stick is the larger of rekordbox's two pictures, too, and
// the small one where the large one is missing or no picture.
func TestTheLinkedPlayerGetsTheLargeRekordboxCover_567(t *testing.T) {
	picture := func(side int, c color.Color) []byte {
		img := image.NewRGBA(image.Rect(0, 0, side, side))
		for i := range side {
			img.Set(i, i, c)
		}
		var b bytes.Buffer
		_ = jpeg.Encode(&b, img, nil)
		return b.Bytes()
	}
	small, large := picture(80, color.RGBA{G: 200, A: 255}), picture(240, color.RGBA{R: 200, A: 255})
	for _, folder := range []string{"PIONEER", ".PIONEER"} {
		mount := t.TempDir()
		dir := filepath.Join(mount, folder, "Artwork", "00001")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		put := func(name string, b []byte) {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		put("a1.jpg", small)
		put("a1_m.jpg", large)
		put("a2.jpg", small)
		put("a3.jpg", small)
		put("a3_m.jpg", []byte("no picture"))
		put("a4.jpg", small)
		if err := os.Symlink(filepath.Join(mount, "elsewhere.jpg"), filepath.Join(dir, "a4_m.jpg")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "elsewhere.jpg"), large, 0o644); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string][]byte{"a1.jpg": large, "a2.jpg": small, "a3.jpg": small, "a4.jpg": small} {
			if got := bridgeDisplayArtwork(mount, "/PIONEER/Artwork/00001/"+name); !bytes.Equal(got, want) {
				t.Errorf("%s/%s: %d bytes, want %d", folder, name, len(got), len(want))
			}
		}
	}
}
