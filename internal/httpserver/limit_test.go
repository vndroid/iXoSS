package httpserver

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

func TestOverLimit(t *testing.T) {
	tests := []struct {
		name  string
		limit int64
		size  int64
		want  bool
	}{
		{"under", 100, 99, false},
		{"exactly at the limit", 100, 100, false},
		{"over", 100, 101, true},
		{"no limit configured", 0, 1 << 40, false},
		{"negative limit is no limit", -1, 1 << 40, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := overLimit(tt.size, tt.limit); got != tt.want {
				t.Errorf("overLimit(%d, %d) = %v, want %v", tt.size, tt.limit, got, tt.want)
			}
		})
	}
}

func TestErrSourceTooLargeStatus(t *testing.T) {
	err := errSourceTooLarge{size: 200, limit: 100}

	if err.StatusCode() != http.StatusRequestEntityTooLarge {
		t.Errorf("StatusCode() = %d, want %d", err.StatusCode(), http.StatusRequestEntityTooLarge)
	}
	if err.Error() == "" {
		t.Error("Error() is empty")
	}
}

// bmpFile writes a BMP of the given total size. BMP is a container imageinfo has
// no header walk for, so an info request for one takes the libvips fallback —
// the path that reads the file whole, and therefore the path the size limit has
// to cover.
func bmpFile(t *testing.T, dir, name string, size int) string {
	t.Helper()

	b := make([]byte, size)
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[2:], uint32(size))
	binary.LittleEndian.PutUint32(b[10:], 54) // pixel data offset
	binary.LittleEndian.PutUint32(b[14:], 40) // DIB header size
	binary.LittleEndian.PutUint32(b[18:], 16) // width
	binary.LittleEndian.PutUint32(b[22:], 16) // height
	binary.LittleEndian.PutUint16(b[26:], 1)  // planes
	binary.LittleEndian.PutUint16(b[28:], 24) // bits per pixel

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newLimitedServer(t *testing.T, root string, limit int64) *Server {
	t.Helper()

	s, err := New(
		Config{Root: root, MaxSourceBytes: limit},
		func(auximageprovider.Provider) (*processing.Processor, error) { return nil, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// The info endpoint used to have no size limit at all, which made it the
// cheapest way to ask the process for memory: a transform of a 192 MB file was
// refused with 413 while info on the same file returned 200 after reading every
// byte of it. The fallback now reads the file in place, so the limit bounds
// what it reads: a BMP's header is 54 bytes whatever the file's size, and an
// oversized one is answered from it.
func TestInfoAnswersOversizedSourceFromItsHeader(t *testing.T) {
	dir := t.TempDir()
	bmpFile(t, dir, "big.bmp", 4096)

	s := newLimitedServer(t, dir, 1024)

	w := httptest.NewRecorder()
	s.serveInfo(w, httptest.NewRequest(http.MethodGet, "/big.bmp", nil))

	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ImageWidth":{"value":"16"}`) {
		t.Errorf("status = %d, body: %s; want 200 with the header's geometry", w.Code, w.Body)
	}
}

// A limit too low to tell even the format from is still the limit's doing, not
// the image's.
func TestInfoOverTheLimitWhileDetectingTheFormat(t *testing.T) {
	dir := t.TempDir()
	bmpFile(t, dir, "big.bmp", 4096)
	for _, limit := range []int64{1, 10, 60, 200} {
		w := httptest.NewRecorder()
		newLimitedServer(t, dir, limit).serveInfo(w, httptest.NewRequest(http.MethodGet, "/big.bmp", nil))
		if w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusOK || limit <= 10 && w.Code == http.StatusOK {
			t.Errorf("limit %d: status = %d, body: %s; want 413", limit, w.Code, w.Body)
		}
	}
}

// jpegWithLeadingComments puts n maximal COM segments between a small JPEG's
// SOI and the rest of it. They push its SOF n x 64 KiB into the file: past the
// header walk's window, so info falls back to a libvips load, which has to read
// every one of them before it reaches the geometry.
func jpegWithLeadingComments(t *testing.T, n int) []byte {
	t.Helper()
	b := testJPEG(t, 16, 16, 0)
	seg := make([]byte, 4+65533)
	seg[0], seg[1] = 0xFF, 0xFE
	binary.BigEndian.PutUint16(seg[2:], 65535)
	for i := 4; i < len(seg); i++ {
		seg[i] = 'x'
	}
	out := append([]byte(nil), b[:2]...)
	for range n {
		out = append(out, seg...)
	}
	return append(out, b[2:]...)
}

// What a fallback may read is bounded whatever the format: a load that runs
// past IXOSS_MAX_SOURCE_BYTES stops there and gets the 413 a transform of the
// same source would.
func TestInfoStopsReadingAtTheLimit(t *testing.T) {
	dir := t.TempDir()
	b := jpegWithLeadingComments(t, 20) // the SOF is about 1.3 MB in
	if err := os.WriteFile(filepath.Join(dir, "late.jpg"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	newLimitedServer(t, dir, 256<<10).serveInfo(w, httptest.NewRequest(http.MethodGet, "/late.jpg", nil))
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "SourceTooLarge") {
		t.Errorf("SOF past the limit: status = %d, body: %s; want a 413 SourceTooLarge", w.Code, w.Body)
	}

	w = httptest.NewRecorder()
	newLimitedServer(t, dir, 4<<20).serveInfo(w, httptest.NewRequest(http.MethodGet, "/late.jpg", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ImageWidth":{"value":"16"}`) {
		t.Errorf("SOF within the limit: status = %d, body: %s; want 200 with the geometry", w.Code, w.Body)
	}
}

// noiseGIF encodes a side x side GIF of random palette indices, which LZW
// cannot shrink below the header walk's 64 KiB window.
func noiseGIF(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, side, side), palette.Plan9)
	seed := uint32(1)
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(seed >> 24)
	}
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if buf.Len() <= 64<<10 {
		t.Fatalf("fixture is %d bytes, inside the header window", buf.Len())
	}
	return buf.Bytes()
}

// libvips reads all of a GIF to count its frames, so for a GIF the size still
// decides, before anything is read. The header walk already has the geometry,
// so the refinement is skipped and its frame count is served as a floor, as it
// was before the fallback read in place.
func TestInfoSkipsRefiningAnOversizedGIF(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.gif"), noiseGIF(t, 400), 0o600); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	newLimitedServer(t, dir, 1024).serveInfo(w, httptest.NewRequest(http.MethodGet, "/big.gif", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ImageWidth":{"value":"400"}`) {
		t.Errorf("status = %d, body: %s; want 200 with the header walk's answer", w.Code, w.Body)
	}
}

func TestAverageHueRefusesOversizedSource(t *testing.T) {
	dir := t.TempDir()
	bmpFile(t, dir, "big.bmp", 4096)

	s := newLimitedServer(t, dir, 1024)

	w := httptest.NewRecorder()
	s.serveAverageHue(w, httptest.NewRequest(http.MethodGet, "/big.bmp", nil))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want %d; body: %s", w.Code, http.StatusRequestEntityTooLarge, w.Body)
	}
}

// The limit belongs to the read, not to the request. A JPEG the header walk can
// answer from its first 64 KiB is served whatever its size — refusing it would
// be a regression dressed up as a safety check.
func TestInfoServesLargeSourceItCanAnswerFromTheHeader(t *testing.T) {
	dir := t.TempDir()

	b := testJPEG(t, 400, 267, 4096) // padded well past the limit below
	if err := os.WriteFile(filepath.Join(dir, "big.jpg"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newLimitedServer(t, dir, 1024)

	w := httptest.NewRecorder()
	s.serveInfo(w, httptest.NewRequest(http.MethodGet, "/big.jpg", nil))

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200; body: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"ImageWidth":{"value":"400"}`) {
		t.Errorf("body = %s, want the real dimensions", w.Body)
	}
}

func TestInfoRejectsNonImageWithoutPanicking(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "not-image.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newLimitedServer(t, dir, 1024)

	w := httptest.NewRecorder()
	s.serveInfo(w, httptest.NewRequest(http.MethodGet, "/not-image.txt", nil))

	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d; body: %s", w.Code, http.StatusUnprocessableEntity, w.Body)
	}
	if !strings.Contains(w.Body.String(), "InvalidImage") {
		t.Errorf("body = %s, want an InvalidImage envelope", w.Body)
	}
}

// jpegOf encodes img at a quality that keeps flat colours.
func jpegOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// testJPEG encodes a JPEG and pads it past minSize with trailing bytes. Padding
// after EOI changes only the file's length, which is the point: the header walk
// still answers, and the size limit still sees a large file.
func testJPEG(t *testing.T, w, h, minSize int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 0x80, A: 0xFF})
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}

	b := buf.Bytes()
	if len(b) < minSize {
		b = append(b, make([]byte, minSize-len(b))...)
	}
	return b
}

func TestAverageHueRefusesOversizedGeometry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "photo.jpg"), testJPEG(t, 20, 10, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newLimitedServer(t, dir, 1<<20)
	cfg := security.NewDefaultConfig()
	cfg.MaxSrcResolution = 100
	checker, err := security.New(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.HeaderChecker = checker
	w := httptest.NewRecorder()
	s.serveAverageHue(w, httptest.NewRequest(http.MethodGet, "/photo.jpg", nil))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, body: %s", w.Code, w.Body)
	}
}
