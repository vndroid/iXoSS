package httpserver

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The frame count of a long GIF needs a processing slot. Without one the count
// is only a floor, which must not go out as an answer caches may keep.
func TestInfoWithoutASlotIsNotAFloor(t *testing.T) {
	dir := t.TempDir()
	const frames = 5000 // past the header window
	writeGIF(t, dir, "long.gif", frames, 4, 4)
	writePNG(t, dir, "still.png", scene(8, 8, 0, false))
	s := newFullServer(t, dir, nil)
	s.cfg.CacheControl = "public, max-age=300"
	const url = "/long.gif?x-oss-process=image/info"

	done := occupy(t, s, cap(s.sem))
	s.cfg.ProcessTimeout = 20 * time.Millisecond
	w := get(s, url)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("busy: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w := get(s, "/still.png?x-oss-process=image/info"); w.Code != http.StatusOK {
		t.Errorf("a header that needs no slot: %d %s", w.Code, w.Body)
	}
	done()

	s.cfg.ProcessTimeout = time.Minute
	if w := get(s, url); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"FrameCount":{"value":"5000"}`) {
		t.Errorf("free: %d %s", w.Code, w.Body)
	}
}
