package httpserver

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vndroid/iXoSS/internal/cache"
)

// outcome is a request's result as far as geometry goes: its size, or why it
// was refused.
func outcome(t *testing.T, s *Server, name, chain string) string {
	t.Helper()
	w := get(s, "/"+name+"?x-oss-process=image/"+chain)
	if w.Code != http.StatusOK {
		return fmt.Sprintf("%d %s", w.Code, w.Body)
	}
	cfg, _, err := image.DecodeConfig(w.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", name, chain, err)
	}
	return fmt.Sprintf("%dx%d", cfg.Width, cfg.Height)
}

// A resize or an indexed crop works on the image as the steps before it left
// it. It used to go by the size in the source header, which squashed every
// portrait photo a phone stores on its side, and any image cropped, trimmed or
// turned to other proportions first.
func TestGeometryFollowsTheImage(t *testing.T) {
	dir := t.TempDir()
	stored := testJPEG(t, 400, 300, 0)
	writeFile(t, dir, "landscape.jpg", stored)
	writeFile(t, dir, "portrait.jpg", testJPEG(t, 300, 400, 0))
	writeFile(t, dir, "square.jpg", testJPEG(t, 100, 100, 0))
	writeFile(t, dir, "content.jpg", testJPEG(t, 200, 100, 0))
	for o := 1; o <= 8; o++ {
		writeFile(t, dir, fmt.Sprintf("tag%d.jpg", o), withOrientation(stored, uint16(o)))
	}
	framed := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	for i := range framed.Pix {
		framed.Pix[i] = 0xff
	}
	for y := 100; y < 200; y++ {
		for x := 100; x < 300; x++ {
			framed.SetNRGBA(x, y, color.NRGBA{R: uint8(x), B: uint8(y), A: 0xff})
		}
	}
	writePNG(t, dir, "framed.png", framed)
	s := newFullServer(t, dir, nil)

	// Every pair is one image reached two ways.
	pairs := []struct{ name, before, same string }{
		{"landscape.jpg", "crop,w_100,h_100/", "square.jpg"},
		{"landscape.jpg", "rotate,90/", "portrait.jpg"},
		{"landscape.jpg", "rotate,180/", "landscape.jpg"},
		{"landscape.jpg", "rotate,270/", "portrait.jpg"},
		{"framed.png", "trim/", "content.jpg"},
		{"tag6.jpg", "auto-orient,0/", "landscape.jpg"},
		{"tag6.jpg", "auto-orient,1/", "portrait.jpg"},
		{"tag6.jpg", "rotate,90/", "landscape.jpg"},
	}
	for o := 1; o <= 8; o++ {
		same := "landscape.jpg"
		if o >= 5 {
			same = "portrait.jpg"
		}
		pairs = append(pairs, struct{ name, before, same string }{fmt.Sprintf("tag%d.jpg", o), "", same})
	}
	resizes := []string{
		"resize,w_50", "resize,h_50", "resize,w_350", "resize,h_350", "resize,w_350,limit_0",
		"resize,p_50", "resize,p_200", "resize,p_200,limit_0", "resize,s_60", "resize,l_60", "resize,s_350", "resize,l_350",
		"resize,m_lfit,w_60,h_60", "resize,m_mfit,w_60,h_60", "resize,m_fill,w_60,h_40", "resize,m_pad,w_60,h_40",
		"resize,m_fixed,w_350,h_90", "resize,m_fill,w_350,h_90", "resize,m_pad,w_350,h_350", "resize,m_mfit,w_350,h_90",
	}
	direct := map[string]string{}
	for _, p := range pairs {
		for _, r := range resizes {
			want, ok := direct[p.same+r]
			if !ok {
				want = outcome(t, s, p.same, r+"/format,jpg")
				direct[p.same+r] = want
			}
			if got := outcome(t, s, p.name, p.before+r+"/format,jpg"); got != want {
				t.Errorf("%s %s%s: %s, want %s as for %s", p.name, p.before, r, got, want, p.same)
			}
		}
	}

	// Slices are cut from the image as shown, too.
	for _, tc := range []struct{ name, chain, want string }{
		{"tag6.jpg", "indexcrop,x_100,i_2", "100x400"},
		{"tag6.jpg", "indexcrop,y_150,i_2", "300x100"},
		{"tag6.jpg", "indexcrop,y_150,i_2/resize,w_150", "150x50"},
		{"landscape.jpg", "indexcrop,x_150,i_2/resize,w_50", "50x150"},
		{"landscape.jpg", "indexcrop,x_100,i_3", "100x300"},
	} {
		if got := outcome(t, s, tc.name, tc.chain); got != tc.want {
			t.Errorf("%s %s: %s, want %s", tc.name, tc.chain, got, tc.want)
		}
	}
	w := get(s, "/tag6.jpg?x-oss-process=image/indexcrop,x_100,i_3")
	if w.Code != http.StatusBadRequest || !bytes.Contains(w.Body.Bytes(), []byte("only has 3 slice(s)")) {
		t.Errorf("a slice past the last: %d %s", w.Code, w.Body)
	}
}

// An indexed slice of a turned photo has to be the part of the picture shown
// there, not just the right size.
func TestIndexCropOfTurnedImageKeepsTheRightPart(t *testing.T) {
	dir := t.TempDir()
	// Stored left to right in three bands; tag 6 shows them top to bottom.
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	bands := []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}}
	for y := range 100 {
		for x := range 300 {
			img.SetNRGBA(x, y, bands[x/100])
		}
	}
	writeFile(t, dir, "bands.jpg", withOrientation(jpegOf(t, img), 6))
	s := newFullServer(t, dir, nil)
	for i, want := range bands {
		w := get(s, fmt.Sprintf("/bands.jpg?x-oss-process=image/indexcrop,y_100,i_%d/format,png", i))
		got, err := png.Decode(w.Body)
		if err != nil {
			t.Fatalf("slice %d: %d %v", i, w.Code, err)
		}
		r, g, b, _ := got.At(50, 50).RGBA()
		near := func(have uint32, want uint8) bool { return max(have>>8, uint32(want))-min(have>>8, uint32(want)) < 12 }
		if got.Bounds().Dx() != 100 || got.Bounds().Dy() != 100 || !near(r, want.R) || !near(g, want.G) || !near(b, want.B) {
			t.Errorf("slice %d: %v, colour %d,%d,%d, want %v", i, got.Bounds(), r>>8, g>>8, b>>8, want)
		}
	}
}

// libvips finds the border through a window of 3x3 pixels, so trim answered 500
// for an image without room for one.
func TestTrimLeavesThinImagesAlone(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "scene.png", scene(240, 150, 0, false))
	s := newFullServer(t, dir, nil)
	for _, size := range []image.Point{{X: 1, Y: 1}, {X: 2, Y: 2}, {X: 300, Y: 1}, {X: 1, Y: 300}, {X: 300, Y: 2}, {X: 2, Y: 300}, {X: 3, Y: 3}} {
		want := fmt.Sprintf("%dx%d", size.X, size.Y)
		for _, alpha := range []bool{false, true} {
			writePNG(t, dir, "thin.png", scene(size.X, size.Y, 0, alpha))
			if got := outcome(t, s, "thin.png", "trim"); got != want {
				t.Errorf("%s, alpha %v: %s", want, alpha, got)
			}
		}
		if got := outcome(t, s, "scene.png", fmt.Sprintf("resize,m_fixed,w_%d,h_%d,limit_0/trim", size.X, size.Y)); got != want {
			t.Errorf("resized to %s: %s", want, got)
		}
	}
}

// Results that depended on the size in the header are not served from the cache
// any more; the rest of the cache stays valid.
func TestSizeDependentResultsMissTheOldCache(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "photo.jpg", testJPEG(t, 64, 48, 0))
	s := newFullServer(t, dir, nil)
	disk, err := cache.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.cache = disk
	info, err := s.src.Stat(context.Background(), "/photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for chain, want := range map[string]string{
		"image/resize,w_32":           "MISS",
		"image/crop,w_9/resize,w_3":   "MISS",
		"image/indexcrop,x_10,i_0":    "MISS",
		"image/format,png":            "HIT",
		"image/crop,w_9,h_9":          "HIT",
		"image/rotate,90/quality,q_9": "HIT",
		"image/rotate,90/crop,w_9":    "HIT",
		"image/crop,w_9/rotate,90":    "MISS", // not the pipeline's order
		"image/contrast,9/bright,9":   "HIT",
		"image/bright,9/contrast,9":   "MISS",
	} {
		if err := disk.Put(s.cacheKey(info, "processed-v2\x00"+s.cfg.CacheVariant+"\x00"+chain+"\x00"), testJPEG(t, 5, 5, 0)); err != nil {
			t.Fatal(err)
		}
		w := get(s, "/photo.jpg?x-oss-process="+chain)
		if got := w.Header().Get("X-IXoSS-Cache"); w.Code != http.StatusOK || got != want {
			t.Errorf("%s: %d %s, want %s", chain, w.Code, got, want)
		}
	}
}

// The shortcut that sends the original file judges a turned photo by the size
// it is shown at.
func TestPassthroughOfTurnedImage(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "turned.jpg", withOrientation(testJPEG(t, 400, 300, 0), 6))
	s := newFullServer(t, dir, nil)
	s.cfg.AllowOriginalPassthrough = true
	for chain, want := range map[string]string{
		"resize,w_700":         "BYPASS", // limit_1 leaves it alone either way
		"resize,p_100":         "BYPASS",
		"resize,w_400,limit_0": "400x533", // the stored width, not the shown one
		"resize,h_300":         "225x300",
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/turned.jpg?x-oss-process=image/"+chain, nil))
		got := w.Header().Get("X-IXoSS-Cache")
		if got != "BYPASS" {
			cfg, _, err := image.DecodeConfig(w.Body)
			if err != nil {
				t.Fatalf("%s: %d %v", chain, w.Code, err)
			}
			got = fmt.Sprintf("%dx%d", cfg.Width, cfg.Height)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", chain, got, want)
		}
	}
}
