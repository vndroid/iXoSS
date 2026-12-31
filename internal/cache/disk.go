// Package cache stores transcoded images on disk.
//
// The measured cost of one AVIF encode on 2 vCPU is ~150 ms for a 2400x1350
// frame. A page of twelve thumbnails is therefore ~1.8 CPU-seconds if nothing is
// cached — which is why this package is not optional, and why the HTTP layer
// wires it in before it wires in anything else.
//
// The key covers the source's identity and the exact process chain, so editing a
// source file or changing the chain misses naturally without any invalidation
// step. Identity is the source path, size and modification time.
//
// Writes go to a temporary file in the same directory and are renamed into
// place, so a reader never sees a half-written entry and two concurrent writers
// of the same key cannot corrupt each other.
package cache

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// ErrMiss reports that the key is not cached.
var ErrMiss = errors.New("cache: miss")

// DefaultMaxBytes bounds the cache unless an operator selects another limit.
const DefaultMaxBytes int64 = 1 << 30

// Disk is a content-addressed cache rooted at a directory.
type Disk struct {
	root            string
	mu              sync.RWMutex // protects the active generation and cache writes
	active          string
	purging         sync.Mutex
	switching       sync.Mutex
	reclaim         chan struct{}
	full            chan struct{} // a write was refused for want of room
	pressure        int64
	maxBytes        int64
	usedBytes       int64
	reservedBytes   int64
	generationBytes map[string]int64
}

// NewDisk creates the cache directory if needed.
func NewDisk(root string) (*Disk, error) { return NewBoundedDisk(root, 0) }

// NewBoundedDisk counts existing entries and limits new writes to maxBytes.
func NewBoundedDisk(root string, maxBytes int64) (*Disk, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	d := &Disk{
		root: root, maxBytes: maxBytes,
		reclaim: make(chan struct{}, 1), full: make(chan struct{}, 1),
	}
	if err := d.loadGeneration(); err != nil {
		return nil, err
	}
	if err := d.loadUsage(); err != nil {
		return nil, err
	}
	return d, nil
}

// Writable reports whether a new entry could be written now, which a full or
// read-only disk would prevent while reads kept working.
func (d *Disk) Writable() error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	f, err := os.CreateTemp(d.generationRoot(d.active), ".ready-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write([]byte{0})
	return errors.Join(err, f.Close())
}

// Key identifies one cache entry.
//
// SourcePath, SourceSize and SourceMod identify a local file.
type Key struct {
	SourcePath string
	SourceSize int64
	SourceMod  int64

	Chain string // the raw x-oss-process value
}

// Hash renders the key as a hex digest. It is exported because the HTTP layer
// uses the same string to key its singleflight group, so a cache miss and the
// in-flight call that fills it agree on identity.
//
// Lengths are written between the fields so that two different keys cannot
// serialise to the same bytes (path "a/b" + chain "c" vs path "a" + chain "b/c").
func (k Key) Hash() string {
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{0})
		h.Write([]byte(s))
	}
	write(k.SourcePath)
	write(strconv.FormatInt(k.SourceSize, 10))
	write(strconv.FormatInt(k.SourceMod, 10))
	write(k.Chain)
	return hex.EncodeToString(h.Sum(nil))
}

// path is the on-disk location, fanned out two levels so no single directory
// holds every entry.
func (d *Disk) path(k Key) string {
	return d.Snapshot().path(k)
}

func (g Generation) path(k Key) string {
	s := k.Hash()
	return filepath.Join(g.disk.generationRoot(g.id), s[:2], s[2:4], s[4:])
}

// A single atomic cache file contains a magic value, the length of the image,
// its digest and its bytes. Legacy files are misses, so hits never hash image
// contents. The length finds a file cut short, which a crash of the host can
// leave behind because entries are not synced.
const headerSize = 48

var cacheMagic = [8]byte{'I', 'X', 'O', 'S', 'S', 'C', '3', 0}

// lengthlessMagic starts the entries written up to 0.8.1, which had no length.
// They are misses, but still recognized as ours when a purge deletes files.
var lengthlessMagic = [8]byte{'I', 'X', 'O', 'S', 'S', 'C', '2', 0}

// Entry exposes only image bytes; the digest header is hidden from readers.
type Entry struct {
	*os.File
	reader *io.SectionReader
	Size   int64
	ETag   string
}

func (e *Entry) Read(b []byte) (int, error)                   { return e.reader.Read(b) }
func (e *Entry) Seek(offset int64, whence int) (int64, error) { return e.reader.Seek(offset, whence) }

// touchAfter is how stale an entry's access time may be before a hit renews
// it. Eviction goes by access time, least recently used first, and Linux's
// default relatime mount updates it at most once a day, noatime never, which
// turns the order into roughly first in, first out. Renewing it here keeps the
// order right to within this, whatever the mount says, for one utimensat per
// entry per hour of use.
const touchAfter = time.Hour

// Get opens the cached result for k, or returns ErrMiss.
func (d *Disk) Get(k Key) (*Entry, error) {
	return d.Snapshot().Get(k)
}

func (g Generation) Get(k Key) (*Entry, error) {
	f, err := os.Open(g.path(k))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrMiss
		}
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	var header [headerSize]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:8]) != string(cacheMagic[:]) {
		f.Close()
		return nil, ErrMiss
	}
	size := st.Size() - headerSize
	if binary.BigEndian.Uint64(header[8:]) != uint64(size) {
		f.Close()
		return nil, ErrMiss
	}
	if used := atime(st); time.Since(used) > touchAfter {
		// Best effort: an entry evicted meanwhile has nothing to renew.
		_ = os.Chtimes(f.Name(), time.Now(), st.ModTime())
	}
	return &Entry{File: f, reader: io.NewSectionReader(f, headerSize, size), Size: size,
		ETag: fmt.Sprintf(`"%x"`, header[16:])}, nil
}

// Put stores b under k.
//
// A failure to cache is not a failure to serve: callers log and carry on.
func (d *Disk) Put(k Key, b []byte) error {
	return d.Snapshot().Put(k, b)
}

func (g Generation) Put(k Key, b []byte) error {
	size := int64(len(b)) + headerSize
	name := g.path(k)
	tmp, err := g.reserve(filepath.Dir(name), size)
	if err != nil || tmp == nil {
		return err
	}
	err = writeEntry(tmp, b)
	return g.finish(name, tmp.Name(), size, err)
}

func writeEntry(tmp *os.File, b []byte) error {
	digest := sha256.Sum256(b)
	header := make([]byte, 0, headerSize)
	header = append(header, cacheMagic[:]...)
	header = binary.BigEndian.AppendUint64(header, uint64(len(b)))
	header = append(header, digest[:]...)
	if _, err := tmp.Write(header); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	return tmp.Close()
}

func (g Generation) finish(name, temp string, size int64, writeErr error) error {
	d := g.disk
	// Serialize publication with purge, eviction and same-key replacements.
	d.mu.Lock()
	defer d.mu.Unlock()
	// Remove abandoned temporary bytes before making their quota available.
	defer func() {
		if temp != "" {
			os.Remove(temp)
		}
	}()
	d.reservedBytes -= size
	if writeErr != nil || g.id != d.active {
		return writeErr
	}
	var oldSize int64
	if old, err := os.Lstat(name); err == nil {
		if !old.Mode().IsRegular() {
			return fmt.Errorf("cache entry is not a regular file")
		}
		oldSize = old.Size()
	} else if !os.IsNotExist(err) {
		return err
	}

	// Entries lost or cut short by a crash are recomputed, so avoid fsync on
	// every write.
	if err := os.Rename(temp, name); err != nil {
		return err
	}
	temp = "" // Rename consumed the temporary file.
	d.addUsage(g.id, size-oldSize)
	return nil
}

// reserve creates the temporary file before allowing a purge to retire its
// directory. Hashing and payload I/O run without the generation lock.
func (g Generation) reserve(dir string, size int64) (*os.File, error) {
	d := g.disk
	d.mu.Lock()
	defer d.mu.Unlock()
	if g.id != d.active {
		return nil, nil
	}
	if d.maxBytes > 0 {
		if size > d.maxBytes {
			return nil, nil
		}
		if size > d.maxBytes-d.usedBytes-d.reservedBytes {
			d.pressure = max(d.pressure, size)
			select {
			case d.full <- struct{}{}:
			default:
			}
			return nil, nil
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return nil, err
	}
	d.reservedBytes += size
	return tmp, nil
}

// WriteTo copies a cached entry to w.
func (e *Entry) WriteTo(w io.Writer) (int64, error) { return io.Copy(w, e.reader) }

// Stats walks the cache and reports entry count and total bytes. It is O(n) in
// entries and is meant for an admin endpoint, not a request path.
func (d *Disk) Stats() (entries int, bytes int64, err error) {
	err = walkEntries(d.generationRoot(d.Snapshot().id), func(_ string, info os.FileInfo) error {
		entries++
		bytes += info.Size()
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("cache: stats: %w", err)
	}
	return entries, bytes, nil
}
