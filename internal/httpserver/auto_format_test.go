package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vndroid/iXoSS/internal/cache"
)

// What format,auto comes to, by what the client accepts and what the image is.
func TestAutoFormat(t *testing.T) {
	const (
		avif = "image/avif"
		webp = "image/webp"
		jpeg = "image/jpeg"
		png  = "image/png"
		gif  = "image/gif"
	)
	dir := t.TempDir()
	writeFile(t, dir, "photo.jpg", testJPEG(t, 64, 48, 0))
	writeGIF(t, dir, "moving.gif", 5, 16, 16)
	writeGIF(t, dir, "still.gif", 1, 16, 16)
	s := newFullServer(t, dir, nil)
	writeFile(t, dir, "photo.webp", get(s, "/photo.jpg?x-oss-process=image/format,webp").Body.Bytes())
	disk, err := cache.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// One cache for all of it, so that two answers under one key show up.
	s.cache = disk

	both := []string{"image/avif,image/webp,*/*;q=0.8"}
	for _, tc := range []struct {
		name, chain string
		accept      []string
		want        string
	}{
		{"photo.jpg", "format,auto", both, avif},
		{"photo.jpg", "format,auto", []string{"image/webp"}, webp},
		{"photo.jpg", "format,auto", []string{"*/*"}, jpeg},
		{"photo.jpg", "format,auto", nil, jpeg},

		// A list sent as several header lines is one list.
		{"photo.jpg", "format,auto", []string{"image/avif;q=0.2", "image/webp"}, webp},
		{"photo.jpg", "format,auto", []string{"text/html", "image/webp"}, webp},

		// An AVIF is a still, so an animation takes the next best that is not.
		{"moving.gif", "format,auto", both, webp},
		{"moving.gif", "format,auto", []string{"image/avif;q=1,image/webp;q=0.1"}, webp},
		{"moving.gif", "format,auto", []string{"image/avif"}, gif},
		{"moving.gif", "format,auto", []string{"image/avif,image/webp;q=0"}, gif},
		{"moving.gif", "format,auto", both, webp},
		{"moving.gif", "format,auto", []string{"image/webp"}, webp},
		{"moving.gif", "format,auto", []string{"*/*"}, gif},
		{"still.gif", "format,auto", both, avif},
		{"still.gif", "format,auto", []string{"image/avif"}, avif},

		// Of several formats the last one counts, whatever the client accepts.
		{"photo.jpg", "format,png/format,auto", both, avif},
		{"photo.jpg", "format,png/format,auto", []string{"*/*"}, jpeg},
		{"photo.jpg", "format,auto/format,png", both, png},
		{"photo.jpg", "format,auto/format,png", []string{"*/*"}, png},

		// Transparent corners need a format that can hold them.
		{"photo.jpg", "circle,r_10/format,auto", both, avif},
		{"photo.jpg", "circle,r_10/format,auto", []string{"*/*"}, png},
		{"photo.jpg", "rounded-corners,r_10/format,auto", []string{"*/*"}, png},
		{"photo.jpg", "rotate,45/format,auto", []string{"*/*"}, png},
		{"photo.jpg", "circle,r_10/resize,m_pad,w_40,h_40,limit_0/format,auto", []string{"*/*"}, jpeg},
		// The margin goes by the 41x41 the circle leaves, not by the source: a
		// larger one is not added, so nothing fills the corners in.
		{"photo.jpg", "circle,r_20/resize,m_pad,w_50,h_50/format,auto", []string{"*/*"}, png},
		{"photo.jpg", "circle,r_20/resize,m_pad,w_50,h_50,limit_0/format,auto", []string{"*/*"}, jpeg},
		{"photo.jpg", "circle,r_20/resize,m_pad,w_30,h_40/format,auto", []string{"*/*"}, jpeg},
		{"photo.jpg", "circle,r_20/resize,m_pad,w_50,h_50/format,auto", both, avif},
		{"photo.jpg", "circle,r_20/resize,m_pad,w_30,h_40/rotate,45/format,auto", []string{"*/*"}, png},
		// And the other way round: turned, the image is larger than the source.
		{"photo.jpg", "rotate,45/resize,m_pad,w_70,h_70/format,auto", []string{"*/*"}, jpeg},
		// So it is where the source format is not written back.
		{"photo.webp", "circle,r_20", nil, png},
		{"photo.webp", "circle,r_20/resize,m_pad,w_50,h_50", nil, png},
		{"photo.webp", "circle,r_20/resize,m_pad,w_50,h_50,limit_0", nil, jpeg},
		{"photo.webp", "resize,m_pad,w_40,h_40", nil, jpeg},
		{"photo.jpg", "resize,m_pad,w_40,h_40/format,auto", []string{"*/*"}, jpeg},
		{"photo.jpg", "rotate,90/format,auto", []string{"*/*"}, jpeg},
		{"moving.gif", "circle,r_5/format,auto", []string{"*/*"}, gif},
		{"photo.jpg", "circle,r_10", []string{"*/*"}, jpeg},
	} {
		r := httptest.NewRequest(http.MethodGet, "/"+tc.name+"?x-oss-process=image/"+tc.chain, nil)
		for _, line := range tc.accept {
			r.Header.Add("Accept", line)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if got := w.Header().Get("Content-Type"); w.Code != http.StatusOK || got != tc.want {
			t.Errorf("%s %s, Accept %q: %d %s (%s), want %s",
				tc.name, tc.chain, tc.accept, w.Code, got, w.Header().Get("X-IXoSS-Cache"), tc.want)
		}
	}
}
