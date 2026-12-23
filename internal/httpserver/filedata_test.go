package httpserver

import (
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"testing"

	"github.com/vndroid/iXoSS/internal/decode"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/testimage"
)

// countingReaderAt counts the bytes read through it.
type countingReaderAt struct {
	r io.ReaderAt
	n atomic.Int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n.Add(int64(n))
	return n, err
}

func TestFileDataReadersStartAtZero(t *testing.T) {
	testimage.RequireTIFF(t)
	b := testimage.BandsTIFF(t, 5)
	d, err := newFileData(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	if d.Format() != imagetype.TIFF {
		t.Fatalf("format %v, want TIFF", d.Format())
	}
	if n, _ := d.Size(); n != len(b) {
		t.Fatalf("size %d, want %d", n, len(b))
	}

	first := d.Reader()
	if _, err := io.ReadFull(first, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(d.Reader())
	if err != nil || !bytes.Equal(got, b) {
		t.Fatalf("second reader read %d bytes, %v; want the whole object from byte zero", len(got), err)
	}

	cancelled := 0
	d.AddCancel(func() { cancelled++ })
	ref := d.Ref()
	d.Close()
	if cancelled != 0 {
		t.Fatal("cancel ran while a reference was still held")
	}
	ref.Close()
	if cancelled != 1 {
		t.Fatalf("cancel ran %d times after the last Close, want 1", cancelled)
	}
}

// TestHeaderLoadFromFileReadsOnlyTheHeader is the reason fileData exists: the
// geometry of a large object costs a header read, not the object.
func TestHeaderLoadFromFileReadsOnlyTheHeader(t *testing.T) {
	testimage.RequireTIFF(t)
	const padding = 8 << 20
	b := append(testimage.BandsTIFF(t, 5), make([]byte, padding)...)
	r := &countingReaderAt{r: bytes.NewReader(b)}
	d, err := newFileData(r, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	h, err := decode.ReadHeader(context.Background(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	if h.Width != 4 || h.Height != 4 {
		t.Fatalf("got %dx%d, want 4x4", h.Width, h.Height)
	}
	if n := r.n.Load(); n > 1<<20 {
		t.Fatalf("a header load read %d of %d bytes", n, len(b))
	}
}
