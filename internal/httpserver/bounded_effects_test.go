package httpserver

import (
	"image"
	"image/color"
	"testing"

	"github.com/vndroid/iXoSS/internal/security"
)

// IXOSS_MAX_RESULT_DIMENSION makes a result smaller, not different: what an
// effect measures in pixels shrinks with the image.
func TestMaxResultDimensionShrinksTheEffects(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "scene.png", scene(400, 400, 40, false))
	free := orderServer(t, dir, nil)
	bounded := orderServer(t, dir, func(c *security.Config) { c.MaxResultDimension = 100 })

	for _, chain := range []string{"rounded-corners,r_100", "rounded-corners,r_4096", "blur,r_30,s_30", "pixelate,80", "circle,r_150"} {
		full, _, err := fetchPNG(free, "scene.png", chain)
		if err != nil {
			t.Fatal(err)
		}
		writePNG(t, dir, "full.png", full)
		want, _, err := fetchPNG(free, "full.png", "resize,w_100")
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := fetchPNG(bounded, "scene.png", chain)
		if err != nil {
			t.Fatal(err)
		}
		if chain == "circle,r_150" { // rounded to an odd side of its own
			if side := got.Bounds().Dx(); side < 98 || side > 100 {
				t.Errorf("%s: side %d", chain, side)
			}
			continue
		}
		if got.Bounds() != want.Bounds() {
			t.Fatalf("%s: %v, want %v", chain, got.Bounds(), want.Bounds())
		}
		// The mask leaves the outermost pixels half transparent at any size.
		for _, img := range []*image.NRGBA{got, want} {
			for i := range 100 {
				for _, p := range []image.Point{{i, 0}, {i, 99}, {0, i}, {99, i}} {
					img.SetNRGBA(p.X, p.Y, color.NRGBA{})
				}
			}
		}
		mean, most := apart(got, want)
		t.Logf("%s: mean difference %.2f, largest %d", chain, mean, most)
		if mean > 2 {
			t.Errorf("%s: mean difference %.2f from the full result scaled down", chain, mean)
		}
	}
}
