package httpserver

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vndroid/iXoSS/internal/security"
)

func writeStrip(t *testing.T, dir, name string, w, h int) {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		img.SetGray(0, y, color.Gray{Y: uint8(y)})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A 65,000-pixel strip passes every source limit, and the bounds on a resize do
// not apply to a rotation alone. Turned by 45 degrees its canvas still comes to
// two billion pixels.
func TestRotatedResultOverPixelBudgetIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "strip.jpg"), testJPEG(t, 1, 65000, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newFullServer(t, dir, nil)

	start := time.Now()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/strip.jpg?x-oss-process=image/rotate,45/format,png", nil))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "exceeds the limit of 250000000 pixels") {
		t.Errorf("body should name the requested size: %s", w.Body)
	}
	// Refused from geometry alone, not after rendering.
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("refusal took %s", elapsed)
	}
}

func TestEnlargedResultOverPixelBudgetIsRefused(t *testing.T) {
	dir := t.TempDir()
	writeStrip(t, dir, "strip.png", 1, 1000)
	s := newFullServerWith(t, dir, func(c *security.Config) { c.MaxSrcResolution = 100_000 }, nil)

	for _, tc := range []struct {
		chain string
		want  int
	}{
		// 10x enlargement: 10 x 10,000 = 100,000 pixels, exactly the budget.
		{"image/resize,p_1000,limit_0/format,png", http.StatusOK},
		// 1000 x 1000 forced: ten times the budget.
		{"image/resize,m_fixed,w_1000,h_1000,limit_0/format,png", http.StatusUnprocessableEntity},
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/strip.png?x-oss-process="+tc.chain, nil))
		if w.Code != tc.want {
			t.Errorf("%s: status = %d, want %d; body: %s", tc.chain, w.Code, tc.want, w.Body)
		}
	}
}
