package httpserver

import (
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// The default offset keeps a watermark off an edge. It used to push one off the
// centre line too, 10 px down or to the right.
func TestWatermarkDefaultOffsets(t *testing.T) {
	dir := t.TempDir()
	solid := func(side int, c color.Color) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, side, side))
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		return img
	}
	writePNG(t, dir, "white.png", solid(200, color.White))
	writePNG(t, dir, "logo.png", solid(20, color.Black))
	s := orderServer(t, dir, nil)
	logo := "watermark,image_" + base64.RawURLEncoding.EncodeToString([]byte("logo.png"))

	for params, want := range map[string]image.Point{
		"":                     {170, 170},
		",g_nw":                {10, 10},
		",g_north":             {90, 10},
		",g_ne":                {170, 10},
		",g_west":              {10, 90},
		",g_center":            {90, 90},
		",g_east":              {170, 90},
		",g_sw":                {10, 170},
		",g_south":             {90, 170},
		",g_se":                {170, 170},
		",g_center,voffset_30": {90, 120},
		",g_center,x_30":       {120, 90},
		",g_west,y_30":         {10, 120},
		",g_west,x_0":          {0, 90},
	} {
		img, _, err := fetchPNG(s, "white.png", logo+params)
		if err != nil {
			t.Fatal(err)
		}
		var ink image.Rectangle
		for y := range 200 {
			for x := range 200 {
				if img.NRGBAAt(x, y).R < 128 {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if ink != image.Rect(want.X, want.Y, want.X+20, want.Y+20) {
			t.Errorf("%q: at %v, want %v", params, ink, want)
		}
	}
}
