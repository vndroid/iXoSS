package httpserver

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// trim works on the picture as it is shown, however the file stores it. Equal
// sides used to be those of the stored image, so eh_1 and ev_1 changed places
// on a photo taken upright.
func TestTrimEqualSidesOfATurnedImage(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 200, 120))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	// A margin of its own on every side: 24, 80, 8 and 40.
	draw.Draw(img, image.Rect(24, 8, 120, 80), image.NewUniform(color.NRGBA{A: 255}), image.Point{}, draw.Src)
	jpg := jpegOf(t, img)
	s := orderServer(t, dir, nil)

	for orientation := uint16(1); orientation <= 8; orientation++ {
		turned, upright := fmt.Sprintf("turned%d.jpg", orientation), fmt.Sprintf("upright%d.png", orientation)
		writeFile(t, dir, turned, withOrientation(bytes.Clone(jpg), orientation))
		shown, _, err := fetchPNG(s, turned, "auto-orient,1")
		if err != nil {
			t.Fatal(err)
		}
		writePNG(t, dir, upright, shown)
		for _, chain := range []string{"trim", "trim,eh_1", "trim,ev_1", "trim,eh_1,ev_1", "auto-orient,0/trim,eh_1"} {
			reference := upright
			if chain == "auto-orient,0/trim,eh_1" {
				reference = "upright1.png" // shown as stored
			}
			got, _, err := fetchPNG(s, turned, chain)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := fetchPNG(s, reference, chain)
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds() != want.Bounds() || !alike(got, want) {
				t.Errorf("orientation %d, %s: %v, want %v", orientation, chain, got.Bounds().Size(), want.Bounds().Size())
			}
		}
	}
}
