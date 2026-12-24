package httpserver

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/security"
)

// withOrientation returns a JPEG carrying an EXIF orientation tag.
func withOrientation(jpg []byte, orientation uint16) []byte {
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	tiff = binary.BigEndian.AppendUint16(tiff, 0x0112) // Orientation
	tiff = binary.BigEndian.AppendUint16(tiff, 3)      // SHORT
	tiff = binary.BigEndian.AppendUint32(tiff, 1)
	tiff = binary.BigEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	body := append([]byte("Exif\x00\x00"), tiff...)

	out := append([]byte{}, jpg[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(body)+2))
	return append(append(out, body...), jpg[2:]...)
}

// A resize may not produce more than OSS allows, whichever way a request gets
// there, and the refusal is a 400 that says what was asked for. GET and HEAD
// agree on it.
func TestResizeResultLimit(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("photo.jpg", testJPEG(t, 64, 48, 0))
	write("wide.jpg", testJPEG(t, 2000, 20, 0))
	// Stored 800x100, shown 100x800.
	write("turned.jpg", withOrientation(testJPEG(t, 800, 100, 0), 6))
	writeStrip(t, dir, "strip.png", 1, 15000)
	writeStrip(t, dir, "large.png", 5000, 4000)
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for range 2 {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 10, 10), pal))
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	write("anim.gif", buf.Bytes())

	s := newFullServer(t, dir, nil)
	for _, tc := range []struct {
		path, chain string
		refused     string // part of the message; empty: 200
	}{
		{"/photo.jpg", "resize,m_fixed,w_4096,h_4096,limit_0", ""},
		{"/photo.jpg", "resize,m_fixed,w_4097,h_4096,limit_0", "4097x4096"},
		{"/photo.jpg", "resize,m_fill,w_4097,h_4096,limit_0", "4097x4096"},
		{"/photo.jpg", "resize,m_mfit,w_4096,h_4096,limit_0", "5461x4096"},
		{"/photo.jpg", "resize,w_8000,limit_0", "8000x6000"},
		{"/photo.jpg", "resize,w_16385,limit_0", "between 1 and 16384"},
		{"/wide.jpg", "resize,p_900,limit_0", "18000x180"},

		// A box is not a result: what counts is how much of it gets filled.
		{"/wide.jpg", "resize,w_8000,h_8000,limit_0", ""},
		{"/wide.jpg", "crop,w_20,h_20/resize,w_8000,h_8000,limit_0", "8000x8000"},
		{"/turned.jpg", "resize,w_2048,h_16384,limit_0", "2048x16384"},
		{"/turned.jpg", "auto-orient,0/resize,w_2048,h_16384,limit_0", ""},

		// Pad counts as enlarging only when both sides grow, so limit_1 does
		// not stop this one.
		{"/strip.png", "resize,m_pad,w_16384,h_15000", "16384x15000"},

		{"/photo.jpg", "resize,m_fixed,w_16384,h_1024,limit_0/rotate,45", "12309x12309"},
		{"/photo.jpg", "resize,m_fixed,w_16384,h_16,limit_0/rotate,90", ""},

		// Nothing is resized, so the size of the source does not matter.
		{"/large.png", "resize,w_6000/format,jpg", ""},
		{"/large.png", "resize,w_5000/format,jpg", ""},
		{"/large.png", "format,jpg", ""},
		{"/large.png", "resize,w_4900/format,jpg", "4900x3920"},
		{"/large.png", "resize,w_4500/format,jpg", ""},

		{"/anim.gif", "resize,w_5000,limit_0", "5000x5000"},
	} {
		url := tc.path + "?x-oss-process=image/" + tc.chain
		w := get(s, url)
		want := http.StatusOK
		if tc.refused != "" {
			want = http.StatusBadRequest
		}
		if w.Code != want {
			t.Errorf("%s %s: status %d, want %d: %.200s", tc.path, tc.chain, w.Code, want, w.Body)
			continue
		}
		if tc.refused != "" && (!strings.Contains(w.Body.String(), tc.refused) || !strings.Contains(w.Body.String(), "InvalidArgument")) {
			t.Errorf("%s %s: body does not say %q: %s", tc.path, tc.chain, tc.refused, w.Body)
		}
		if tc.refused != "" {
			if head := status(s, http.MethodHead, url, ""); head != want {
				t.Errorf("%s %s: HEAD %d, GET %d", tc.path, tc.chain, head, want)
			}
		}
	}
}

// IXOSS_MAX_RESULT_DIMENSION scales a result down before the limit is applied,
// so a deployment that sets it keeps answering large requests. It also shrinks
// results nobody asked to resize, and those are not a resize to refuse.
func TestResizeLimitAfterMaxResultDimension(t *testing.T) {
	dir := t.TempDir()
	writeStrip(t, dir, "large.png", 6000, 5000)
	if err := os.WriteFile(filepath.Join(dir, "photo.jpg"), testJPEG(t, 64, 64, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		bound     int
		path      string
		wantW     int
		processed string
	}{
		{1000, "/photo.jpg", 1000, "resize,m_fixed,w_8000,h_8000,limit_0/format,png"},
		{5500, "/large.png", 5500, "format,png"},
	} {
		s := newFullServerWith(t, dir, func(c *security.Config) { c.MaxResultDimension = tc.bound }, nil)
		w := get(s, tc.path+"?x-oss-process=image/"+tc.processed)
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d %.200s", tc.processed, w.Code, w.Body)
			continue
		}
		cfg, _, err := image.DecodeConfig(w.Body)
		if err != nil || cfg.Width != tc.wantW {
			t.Errorf("%s: width %d (%v), want %d", tc.processed, cfg.Width, err, tc.wantW)
		}
	}

	// A resize that another action turns or takes a piece of is not the result.
	s := newFullServerWith(t, dir, func(c *security.Config) { c.MaxResultDimension = 1000 }, nil)
	for _, next := range []string{"crop,w_9,h_9", "circle,r_9", "rotate,90"} {
		url := "/photo.jpg?x-oss-process=image/resize,m_fixed,w_8000,h_8000,limit_0/" + next
		if got := status(s, http.MethodGet, url, ""); got != http.StatusBadRequest {
			t.Errorf("resize and %s: status %d, want 400", next, got)
		}
	}
}
