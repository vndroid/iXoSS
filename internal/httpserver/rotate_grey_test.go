package httpserver

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writePNG(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, name, buf.Bytes())
}

// Greyscale images have one band, two with the alpha a free rotation adds, and
// turning them by such an angle answered 500.
func TestRotateGreyscale(t *testing.T) {
	dir := t.TempDir()
	r := image.Rect(0, 0, 60, 40)
	grey, grey16 := image.NewGray(r), image.NewGray16(r)
	for y := range 40 {
		for x := range 60 {
			grey.SetGray(x, y, color.Gray{Y: 90})
			grey16.SetGray16(x, y, color.Gray16{Y: 90 << 8})
		}
	}
	writePNG(t, dir, "grey.png", grey)
	writePNG(t, dir, "grey16.png", grey16)
	s := newFullServer(t, dir, nil)
	for _, name := range []string{"grey.png", "grey16.png"} {
		for format, corner := range map[string]color.NRGBA{
			"png": {},                               // transparent
			"jpg": {R: 255, G: 255, B: 255, A: 255}, // no alpha: OSS's white
		} {
			w := get(s, "/"+name+"?x-oss-process=image/rotate,45/format,"+format)
			img, _, err := image.Decode(w.Body)
			if w.Code != http.StatusOK || err != nil {
				t.Errorf("%s %s: %d %v", name, format, w.Code, err)
				continue
			}
			size := img.Bounds().Size()
			if size.X < 70 || size.X > 72 || size.Y < 70 || size.Y > 72 {
				t.Errorf("%s %s: %v, want about 71x71", name, format, size)
			}
			if got := color.NRGBAModel.Convert(img.At(1, 1)).(color.NRGBA); got.A != corner.A || got.A != 0 && got.R < 250 {
				t.Errorf("%s %s: corner %v, want %v", name, format, got, corner)
			}
			if got := color.NRGBAModel.Convert(img.At(size.X/2, size.Y/2)).(color.NRGBA); got.A != 255 || got.R < 85 || got.R > 95 {
				t.Errorf("%s %s: centre %v, want grey 90", name, format, got)
			}
		}
	}
}
