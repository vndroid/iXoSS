// Package source resolves a request path to the bytes of a source object.
//
// Files are read from a directory, with bounded header peeking and whole-file reads.
package source

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// HeaderWindow is the largest prefix Object.Peek can return.
//
// It matches imageinfo.HeaderBytes, which is the only caller that asks for a
// large one. The package does not import imageinfo — the dependency would point
// the wrong way — so httpserver asserts the two agree at compile time.
const HeaderWindow = 64 << 10

var (
	// ErrNotFound means the object does not exist.
	ErrNotFound = errors.New("source: not found")
	// ErrOutsideRoot means the resolved path escaped the root directory.
	ErrOutsideRoot = errors.New("source: path escapes the root directory")
	// ErrNotRegular means the path exists but is a directory, device, socket...
	ErrNotRegular = errors.New("source: not a regular file")
	// ErrTooLarge means the object outran the limit given to ReadAll.
	ErrTooLarge = errors.New("source: object exceeds the read limit")
)

// Source is where source objects come from.
type Source interface {
	// Stat returns an object's identity without reading its body.
	Stat(ctx context.Context, urlPath string) (*Info, error)

	// Open returns the object with its whole body readable.
	Open(ctx context.Context, urlPath string) (*Object, error)

	// Describe names the root directory, for startup logs and nothing else.
	Describe() string

	// Close releases the root. Only the owner calls it: the server, not
	// the watermark provider that shares the source.
	Close() error
}

// Info identifies an object well enough to build a cache key from it, without
// reading a byte of the body.
type Info struct {
	// Key identifies the path and, on Unix, the underlying file, never shown to clients.
	Key string
	// Size is the file length in bytes.
	Size int64
	// ModTime is the modification time in nanoseconds.
	ModTime int64
}

// Object is an open source object: its identity plus a readable body.
//
// Sequential reads use a buffer so Peek can inspect the header without
// consuming it. Section provides a separate seekable view for serving files.
type Object struct {
	Info

	br     *bufio.Reader
	reader io.ReaderAt
	closer io.Closer
}

func newObject(info Info, r interface {
	io.Reader
	io.ReaderAt
}, closer io.Closer) *Object {
	return &Object{
		Info:   info,
		br:     bufio.NewReaderSize(r, HeaderWindow),
		reader: r,
		closer: closer,
	}
}

// Peek returns up to n leading bytes without consuming them, so a later Read or
// ReadAll still starts at byte zero. n must not exceed HeaderWindow.
//
// A short object yields a short slice and a nil error: every caller here treats
// "that is the whole file" as an ordinary case, not a failure.
func (o *Object) Peek(n int) ([]byte, error) {
	if n > HeaderWindow {
		return nil, fmt.Errorf("source: peek of %d exceeds the %d-byte window", n, HeaderWindow)
	}
	b, err := o.br.Peek(n)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return b, err
	}
	return b, nil
}

func (o *Object) Read(p []byte) (int, error) { return o.br.Read(p) }

// Section starts at byte zero and is bounded by the size recorded at open.
func (o *Object) Section() *io.SectionReader { return io.NewSectionReader(o.reader, 0, o.Size) }

// ReadAll reads the whole body into memory, refusing at limit bytes.
//
// The limit reads one byte past the bound and fails if that byte exists,
// including when a file grows after stat. A nonpositive limit means no bound.
func (o *Object) ReadAll(limit int64) ([]byte, error) {
	return readAll(o.br, o.Size, limit)
}

// ReadAllContext checks cancellation between reads.
func (o *Object) ReadAllContext(ctx context.Context, limit int64) ([]byte, error) {
	return readAll(contextReader{ctx: ctx, Reader: o.br}, o.Size, limit)
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

// readAll reads r to EOF, refusing more than limit bytes.
//
// size is the length stat reported at open, and becomes the buffer's capacity.
// An object is almost always read at the size it was opened at, so one
// allocation holds it, where growing from empty, as io.ReadAll does, allocates
// and copies several times the object's length on the way. The extra byte lets
// the read that finds EOF land without growing the buffer. A file that has
// grown since is still read whole; it only costs the growth again.
func readAll(r io.Reader, size, limit int64) ([]byte, error) {
	bounded := limit > 0 && limit != math.MaxInt64
	if bounded {
		r = io.LimitReader(r, limit+1)
	}

	capacity := int64(512)
	if size >= 0 && size < math.MaxInt64 {
		capacity = size + 1
	}
	if bounded {
		capacity = min(capacity, limit+1)
	}
	if capacity > math.MaxInt {
		capacity = 512
	}

	b := make([]byte, 0, int(capacity))
	for {
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if bounded && int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Changed reports whether the open file no longer has the size and
// modification time recorded when it was opened. That is a file rewritten in
// place while it was read, which can leave a load holding parts of both
// versions; a file replaced by a rename is not, because the open file is still
// the old one. An object whose reader cannot be asked reports false.
func (o *Object) Changed() (bool, error) {
	f, ok := o.reader.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return false, nil
	}
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	return st.Size() != o.Size || st.ModTime().UnixNano() != o.ModTime, nil
}

func (o *Object) Close() error {
	if o.closer == nil {
		return nil
	}
	return o.closer.Close()
}
