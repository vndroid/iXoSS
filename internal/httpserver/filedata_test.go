package httpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/vndroid/iXoSS/internal/decode"
	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/testimage"
	"github.com/vndroid/iXoSS/internal/vips"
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

func TestReadBudgetRefusesPastItsLimit(t *testing.T) {
	b := &readBudget{r: bytes.NewReader(make([]byte, 100)), limit: 60}
	buf := make([]byte, 40)
	if n, err := b.ReadAt(buf, 0); n != 40 || err != nil || b.exceeded() {
		t.Fatalf("first read: %d, %v, exceeded %v; want 40 bytes within the budget", n, err, b.exceeded())
	}
	if n, err := b.ReadAt(buf, 40); n != 0 || !errors.Is(err, errReadBudget) || !b.exceeded() {
		t.Fatalf("second read: %d, %v, exceeded %v; want a refusal past 60 bytes", n, err, b.exceeded())
	}
}

// TestHeaderLoadReadsByFormat measures how much of a file a libvips header
// load reads, which is what readsWholeFile claims and what the info fallback
// relies on: a format it does not name is answered from its header whatever its
// size, and one it names is refused by size before anything is read.
func TestHeaderLoadReadsByFormat(t *testing.T) {
	png := testimage.NoisePNG(t, 800*800*3)
	// The loader reads sequentially, so each format starts from its own load.
	encode := func(typ imagetype.Type) []byte {
		t.Helper()
		src, err := imagedata.NewFromBytes(png)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		img := new(vips.Image)
		defer img.Clear()
		if err := img.Load(src, 1, 0, 1); err != nil {
			t.Fatal(err)
		}
		out, err := img.Save(typ, 90, vips.SaveOverrides{})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		defer out.Close()
		return append([]byte(nil), imagedata.Bytes(out)...)
	}

	for _, typ := range []imagetype.Type{
		imagetype.JPEG, imagetype.PNG, imagetype.WEBP, imagetype.GIF, imagetype.AVIF,
		imagetype.HEIC, imagetype.JXL, imagetype.TIFF, imagetype.BMP,
	} {
		if !vips.SupportsSave(typ) {
			t.Fatalf("this build cannot write %s", typ)
		}
		b := encode(typ)

		r := &countingReaderAt{r: bytes.NewReader(b)}
		d, err := newFileData(r, int64(len(b)))
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		_, err = decode.ReadHeader(context.Background(), d, true)
		d.Close()
		if err != nil {
			t.Fatalf("%s: header load: %v", typ, err)
		}
		read, size := r.n.Load(), int64(len(b))
		t.Logf("%-4s read %8d of %8d bytes (%5.1f%%)", typ, read, size, 100*float64(read)/float64(size))
		if readsWholeFile(typ) {
			if read < size {
				t.Errorf("%s: a header load read %d of %d bytes; readsWholeFile says all of them", typ, read, size)
			}
		} else if read > size/2 {
			t.Errorf("%s: a header load read %d of %d bytes; it belongs in readsWholeFile", typ, read, size)
		}
	}
}
