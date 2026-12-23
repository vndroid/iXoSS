package httpserver

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imagetype"
)

// fileData is an ImageData that reads an open source object in place, for a
// libvips load that needs only part of it. A header load of a TIFF, HEIC or
// AVIF reads its first few kilobytes; reading the object into memory first
// cost all of it, up to IXOSS_MAX_SOURCE_BYTES, to learn a width and a height.
//
// Every Reader is a view of the same object from byte zero, bounded by the
// size given here, so a file that grows after it was opened is read at the
// size it was opened at.
//
// It does not own the object: the caller keeps it open until the last
// reference is closed.
type fileData struct {
	r      io.ReaderAt
	size   int64
	format imagetype.Type

	mu     sync.Mutex
	cancel []func()
	refs   atomic.Int32
}

var _ imagedata.ImageData = (*fileData)(nil)

// readBudget delivers at most limit bytes of r in all, however they are split
// between reads and readers, and remembers when it refused. It bounds a load
// whose cost the file's size does not predict: a header load reads a few
// kilobytes of a TIFF whatever its size, and the budget is for the loader that
// reads further than that.
type readBudget struct {
	r     io.ReaderAt
	limit int64
	used  atomic.Int64
	over  atomic.Bool
}

var errReadBudget = errors.New("read budget exhausted")

func (b *readBudget) ReadAt(p []byte, off int64) (int, error) {
	n, err := b.r.ReadAt(p, off)
	if b.used.Add(int64(n)) > b.limit {
		b.over.Store(true)
		return 0, errReadBudget
	}
	return n, err
}

// exceeded reports whether a read was refused.
func (b *readBudget) exceeded() bool { return b.over.Load() }

// readsWholeFile names the formats whose libvips loader reads the entire file
// even for a header load, because the header includes a frame count: WebP and
// GIF are mapped into memory whole, and a JPEG XL decoder is run through every
// frame. Every other loader reads what its header needs.
// TestHeaderLoadReadsByFormat measures both claims.
func readsWholeFile(t imagetype.Type) bool {
	return t == imagetype.WEBP || t == imagetype.GIF || t == imagetype.JXL
}

// newFileData detects r's format from its leading bytes.
func newFileData(r io.ReaderAt, size int64) (imagedata.ImageData, error) {
	t, err := imagetype.Detect(io.NewSectionReader(r, 0, size), "", "")
	if err != nil {
		return nil, err
	}
	d := &fileData{r: r, size: size, format: t}
	d.refs.Store(1)
	return d, nil
}

func (d *fileData) Reader() io.ReadSeeker  { return io.NewSectionReader(d.r, 0, d.size) }
func (d *fileData) Size() (int, error)     { return int(d.size), nil }
func (d *fileData) Format() imagetype.Type { return d.format }

func (d *fileData) Ref() imagedata.ImageData {
	for {
		old := d.refs.Load()
		if old <= 0 {
			panic("httpserver: Ref() on a closed fileData")
		}
		if d.refs.CompareAndSwap(old, old+1) {
			return d
		}
	}
}

func (d *fileData) AddCancel(cancel func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancel = append(d.cancel, cancel)
}

func (d *fileData) Close() error {
	n := d.refs.Add(-1)
	if n < 0 {
		panic("httpserver: Close() on an already closed fileData")
	}
	if n > 0 {
		return nil
	}
	d.mu.Lock()
	cancels := d.cancel
	d.cancel = nil
	d.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	return nil
}
