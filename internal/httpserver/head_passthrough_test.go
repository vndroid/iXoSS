package httpserver

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/singleflight"
	"github.com/vndroid/iXoSS/internal/source"
)

func TestRecoveredFlightPanicIsHTTP500(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).failProcess(w, httptest.NewRequest(http.MethodGet, "/x.jpg", nil),
		singleflight.PanicError{Value: "boom"})
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "boom") {
		t.Fatalf("status = %d, body = %q", w.Code, w.Body.String())
	}
}

func TestOriginalNonImagePolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "page.txt"), []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		s := &Server{cfg: Config{Root: dir}}
		var err error
		s.src, err = source.NewLocal(s.cfg.Root)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.serveOriginal(w, httptest.NewRequest(method, "/page.txt", nil))
		if w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("strict %s: status = %d", method, w.Code)
		}

		s.cfg.PassthroughNonImages = true
		w = httptest.NewRecorder()
		s.serveOriginal(w, httptest.NewRequest(method, "/page.txt", nil))
		if w.Code != http.StatusOK {
			t.Errorf("passthrough %s: status = %d", method, w.Code)
		}
		if method == http.MethodGet && !strings.Contains(w.Body.String(), "not an image") {
			t.Errorf("passthrough GET lost the original bytes")
		}
	}
}

// A cold processed HEAD used to answer from a separate, cheap header check
// that repeated some of GET's limits. Each new limit had to be copied there,
// and copies drifted: HEAD said 200 for requests GET refused. HEAD now does
// the same work as GET, so it also reports the real ETag and length, and the
// result it computed serves the next GET from the cache.
func TestProcessedHeadMatchesGetAndWarmsCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), testJPEG(t, 20, 20, 0), 0600); err != nil {
		t.Fatal(err)
	}
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}
	pc := processing.NewDefaultConfig()
	s, err := New(Config{Root: dir, CacheDir: t.TempDir(), MaxSourceBytes: 1 << 20, HeaderChecker: checker},
		func(p auximageprovider.Provider) (*processing.Processor, error) {
			return processing.New(&pc, checker, p)
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	url := "/a.jpg?x-oss-process=image/resize,w_10/format,png"
	head := httptest.NewRecorder()
	s.ServeHTTP(head, httptest.NewRequest(http.MethodHead, url, nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD: status %d, body %d bytes", head.Code, head.Body.Len())
	}
	if got := head.Header().Get("X-IXoSS-Cache"); got != "MISS" {
		t.Errorf("HEAD cache status = %q, want MISS", got)
	}

	get := httptest.NewRecorder()
	s.ServeHTTP(get, httptest.NewRequest(http.MethodGet, url, nil))
	if get.Code != http.StatusOK || get.Body.Len() == 0 {
		t.Fatalf("GET: status %d, body %d bytes", get.Code, get.Body.Len())
	}
	if got := get.Header().Get("X-IXoSS-Cache"); got != "HIT" {
		t.Errorf("GET after HEAD: cache status = %q, want HIT", got)
	}
	for _, h := range []string{"Content-Type", "Content-Length", "ETag"} {
		if head.Header().Get(h) == "" || head.Header().Get(h) != get.Header().Get(h) {
			t.Errorf("%s: HEAD %q, GET %q", h, head.Header().Get(h), get.Header().Get(h))
		}
	}
}

// Cases the old HEAD check judged from the header window alone. HEAD and GET
// must now give the same answer for each.
func TestProcessedHeadAgreesWithGetOnSourceLimits(t *testing.T) {
	dir := t.TempDir()

	// A PNG with only a header, claiming 252 MP.
	png := make([]byte, 33)
	copy(png, "\x89PNG\r\n\x1a\n")
	copy(png[12:], "IHDR")
	binary.BigEndian.PutUint32(png[16:], 20_000)
	binary.BigEndian.PutUint32(png[20:], 12_600)
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("huge.png", png)
	write("broken.jpg", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10})

	// A valid JPEG whose SOF sits past a long APP segment.
	base := testJPEG(t, 20, 20, 0)
	app := make([]byte, 32760)
	app[0], app[1] = 0xff, 0xe2
	binary.BigEndian.PutUint16(app[2:], uint16(len(app)-2))
	write("long.jpg", append(append(append([]byte{}, base[:2]...), app...), base[2:]...))

	// More frames than the default cap of 300.
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for range 400 {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 1, 1), pal))
		g.Delay = append(g.Delay, 1)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	write("many.gif", buf.Bytes())

	// A strip that passes every source limit but pads to four billion pixels.
	writeStrip(t, dir, "strip.png", 1, 65536)

	s := newFullServer(t, dir, nil)
	for _, tc := range []struct {
		path, chain string
		want        int // 0: any error status, as long as HEAD and GET agree
	}{
		// libvips fails this truncated header with an empty error message,
		// which GET reports as 500; the old HEAD check said 422 instead.
		{"/huge.png", "image/resize,w_1", 0},
		{"/broken.jpg", "image/resize,w_1", 0},
		{"/long.jpg", "image/resize,w_10", http.StatusOK},
		{"/many.gif", "image/resize,w_1/format,webp", http.StatusUnprocessableEntity},
		{"/strip.png", "image/resize,m_pad,w_65536,h_65536/format,png", http.StatusUnprocessableEntity},
	} {
		url := tc.path + "?x-oss-process=" + tc.chain
		head := status(s, http.MethodHead, url, "")
		get := status(s, http.MethodGet, url, "")
		switch {
		case head != get:
			t.Errorf("%s %s: HEAD %d, GET %d", tc.path, tc.chain, head, get)
		case tc.want != 0 && head != tc.want:
			t.Errorf("%s %s: status %d, want %d", tc.path, tc.chain, head, tc.want)
		case tc.want == 0 && head < 400:
			t.Errorf("%s %s: status %d, want an error", tc.path, tc.chain, head)
		}
	}
}
