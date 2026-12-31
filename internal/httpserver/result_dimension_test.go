package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/cache"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

// IXOSS_MAX_RESULT_DIMENSION scales a result down to fit, whichever action made
// it that large, and does nothing to one that fits. It used to leave out what a
// free rotation adds to the canvas, and what a circle leaves of it.
func TestMaxResultDimension(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "scene.png", scene(240, 150, 6, false))
	writePNG(t, dir, "small.png", scene(90, 60, 0, true))
	writePNG(t, dir, "strip.png", scene(2, 400, 0, false))
	// Stored on its side, and large enough to be shrunk while it is loaded.
	writeFile(t, dir, "turned.jpg", withOrientation(jpegOf(t, scene(901, 503, 0, false)), 6))
	// Not a text: that is a little different each time where there is no font.
	writePNG(t, dir, "logo.png", scene(30, 20, 0, false))
	logo := "watermark,image_" + base64.RawURLEncoding.EncodeToString([]byte("logo.png")) + ",g_nw,x_4,y_4"

	free := orderServer(t, dir, nil)
	servers := map[int]*Server{}
	for _, bound := range []int{1, 2, 3, 4, 5, 100} {
		servers[bound] = orderServer(t, dir, func(c *security.Config) { c.MaxResultDimension = bound })
	}
	var jobs []func() error
	check := func(bound int, name string, actions ...string) {
		bounded, chain := servers[bound], strings.Join(actions, "/")
		if strings.Contains(chain, "circle") && strings.Contains(chain, "rounded-corners") {
			return // refused by Validate
		}
		jobs = append(jobs, func() error {
			want, _, err := fetchPNG(free, name, chain)
			if err != nil {
				return err
			}
			got, _, err := fetchPNG(bounded, name, chain)
			if err != nil {
				return err
			}
			full, size := want.Bounds().Size(), got.Bounds().Size()
			if max(full.X, full.Y) <= bound {
				if size != full || !alike(got, want) {
					return fmt.Errorf("%s %s, at most %d: %v fits, but is not left alone: %v", name, chain, bound, full, size)
				}
			} else if long := max(size.X, size.Y); long > bound || long < bound-5 {
				return fmt.Errorf("%s %s, at most %d: %v comes out as %v", name, chain, bound, full, size)
			}
			return nil
		})
	}

	actions := []string{
		"trim", "rotate,90", "rotate,45", "rotate,187",
		"crop,w_130,h_90,g_center", "crop,w_50,h_40", "indexcrop,x_70,i_0",
		"resize,w_60", "resize,w_300,limit_0", "resize,m_pad,w_170,h_70,limit_0",
		"resize,m_fill,w_120,h_50,limit_0",
		"circle,r_20", "circle,r_70", "circle,r_400", "rounded-corners,r_10",
		"blur,r_5,s_2", logo,
	}
	for _, a := range actions {
		for bound := range servers {
			check(bound, "small.png", a)
			check(bound, "turned.jpg", a)
			check(bound, "small.png", "rotate,45", a)
		}
		for _, b := range actions {
			check(100, "scene.png", a, b)
		}
	}
	rng := rand.New(rand.NewPCG(3, 4))
	for range 60 {
		check(100, "scene.png", actions[rng.IntN(len(actions))], actions[rng.IntN(len(actions))], actions[rng.IntN(len(actions))])
		// Every rounding there is on the way to a rotated canvas.
		check(100, "turned.jpg", fmt.Sprintf("crop,w_%d,h_%d", 300+rng.IntN(204), 300+rng.IntN(602)),
			fmt.Sprintf("rotate,%d", 1+rng.IntN(89)+90*rng.IntN(4)))
	}
	// Too thin for a circle, so it stays whole.
	check(100, "strip.png", "circle,r_20")
	check(100, "strip.png", "rotate,45", "circle,r_20")
	// The short side is cut to a pixel, and not left out for being less than one.
	for _, name := range []string{"scene.png", "turned.jpg"} {
		check(100, name, "resize,m_fill,w_300,h_1,limit_0")
		check(100, name, "resize,m_fill,w_1,h_300,limit_0", "rotate,45")
	}
	inParallel(t, jobs)
}

// A circle too large for the bound is the same one, only smaller. What is around
// it does not come into view.
func TestMaxResultDimensionShrinksTheCircle(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(99, 49, 300, 250), image.NewUniform(color.NRGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	writePNG(t, dir, "square.png", img)
	for _, bound := range []int{0, 201, 200, 100, 99, 40} {
		s := orderServer(t, dir, func(c *security.Config) { c.MaxResultDimension = bound })
		got, _, err := fetchPNG(s, "square.png", "circle,r_100")
		if err != nil {
			t.Fatal(err)
		}
		if side := got.Bounds().Dx(); side != got.Bounds().Dy() || bound > 0 && (side > bound || side < bound-1) {
			t.Errorf("at most %d: %v", bound, got.Bounds().Size())
		}
		for i := 0; i < len(got.Pix); i += 4 {
			if got.Pix[i+3] == 255 && got.Pix[i] > 60 {
				t.Errorf("at most %d: shows more than the circle", bound)
				break
			}
		}
	}
}

// The shortcut that sends the original file does not send one that is too large.
func TestPassthroughKeepsToMaxResultDimension(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "photo.jpg", testJPEG(t, 400, 300, 0))
	w := get(newFullServer(t, dir, nil), "/photo.jpg?x-oss-process=image/format,tiff")
	if w.Code != http.StatusOK {
		t.Fatalf("fixture: %d %.200s", w.Code, w.Body)
	}
	// The server has no parser for its header, and has to measure it.
	writeFile(t, dir, "photo.tiff", w.Body.Bytes())

	for _, tc := range []struct{ bound, want int }{{0, 400}, {400, 400}, {399, 399}, {200, 200}} {
		s := newFullServerWith(t, dir, func(c *security.Config) { c.MaxResultDimension = tc.bound },
			func(c *processing.Config) { c.StripMetadata, c.StripColorProfile = false, false })
		s.cfg.AllowOriginalPassthrough = true
		for _, url := range []string{
			"/photo.jpg?x-oss-process=image/format,jpg", "/photo.jpg?x-oss-process=image/resize,w_400",
			"/photo.tiff?x-oss-process=image/format,tiff", "/photo.tiff?x-oss-process=image/resize,w_400",
		} {
			w := get(s, url)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %.200s", url, w.Code, w.Body)
			}
			if original := w.Header().Get("X-IXoSS-Cache") == "BYPASS"; original != (tc.want == 400) {
				t.Errorf("%s, at most %d: the original file sent: %v", url, tc.bound, original)
			}
			writeFile(t, dir, "result", w.Body.Bytes())
			var info map[string]struct{ Value string }
			if err := json.Unmarshal(get(s, "/result?x-oss-process=image/info").Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			if got := info["ImageWidth"].Value; got != strconv.Itoa(tc.want) {
				t.Errorf("%s, at most %d: %s pixels wide, want %d", url, tc.bound, got, tc.want)
			}
		}
	}
}

// Results that came out in the wrong size are not served from the cache any
// more; the rest of it stays valid.
func TestWronglyBoundedResultsMissTheOldCache(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "photo.jpg", testJPEG(t, 64, 48, 0))
	for _, bound := range []int{0, 50} {
		s := newFullServerWith(t, dir, func(c *security.Config) { c.MaxResultDimension = bound }, nil)
		disk, err := cache.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s.cache = disk
		info, err := s.src.Stat(context.Background(), "/photo.jpg")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			version, chain string
			wrong          bool
		}{
			{"processed-v2", "image/rotate,45", true},
			{"processed-v3", "image/resize,w_32/rotate,45", true},
			{"processed-v2", "image/circle,r_9", true},
			{"processed-v2", "image/rotate,90", false},
			{"processed-v3", "image/resize,w_32", false},
			// A side of less than a pixel once scaled down, which was not cropped.
			{"processed-v3", "image/resize,m_fill,w_3000,h_1,limit_0", true},
			{"processed-v3", "image/resize,m_fill,w_1,h_3000,limit_0/format,png", true},
			{"processed-v3", "image/resize,m_fill,w_90,h_60,limit_0", false},
		} {
			key := s.cacheKey(info, tc.version+"\x00"+s.cfg.CacheVariant+"\x00"+tc.chain+"\x00")
			if err := disk.Put(key, testJPEG(t, 5, 5, 0)); err != nil {
				t.Fatal(err)
			}
			want := "HIT"
			if tc.wrong && bound > 0 {
				want = "MISS"
			}
			w := get(s, "/photo.jpg?x-oss-process="+tc.chain)
			if got := w.Header().Get("X-IXoSS-Cache"); w.Code != http.StatusOK || got != want {
				t.Errorf("at most %d, %s: %d %s, want %s", bound, tc.chain, w.Code, got, want)
			}
		}
	}
}
