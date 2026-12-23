package cache

import (
	"cmp"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// EvictConfig bounds how large the cache may grow.
type EvictConfig struct {
	// MaxBytes is the total size the cache may occupy. Zero disables the size
	// bound.
	MaxBytes int64
	// MaxAge removes entries untouched for longer than this. Zero disables the
	// age bound.
	MaxAge time.Duration
	// Interval is how often to sweep. Zero disables eviction entirely.
	Interval time.Duration
}

// evictBatch is how many removals a sweep makes per hold of the cache lock.
var evictBatch = 256

// evictBatchReleased runs after each batch; tests use it to interleave work.
var evictBatchReleased = func() {}

// evictGap is the shortest time between two sweeps when a refused write, rather
// than the interval, asks for one.
const evictGap = 30 * time.Second

// entry is what the sweeper keeps of one cached file: enough to order it, to
// account for it, and to tell when it comes to remove it whether its name
// still holds the same file. A sweep holds one per file until it finishes, so
// it keeps the key's digest rather than the path, and the file's identity
// rather than its whole stat result.
type entry struct {
	hash [32]byte // the path is rebuilt from it
	size int64
	used int64 // access time, Unix nanoseconds
	id   fileID
}

// fileID tells two files apart where os.SameFile would: by device and inode,
// where the platform has them.
type fileID struct{ dev, ino uint64 }

// entryHash recovers the digest from a cache file's path, which walkEntries
// has already checked ends in the fan-out's shape: ab/cd/ and a sixty-digit
// name. It allocates nothing, since a sweep calls it once per file.
func entryHash(path string) ([32]byte, bool) {
	var h [32]byte
	const tail = len("ab/cd/") + 60
	if len(path) < tail {
		return h, false
	}
	t := path[len(path)-tail:]
	var hexed [64]byte
	copy(hexed[:2], t[:2])
	copy(hexed[2:4], t[3:5])
	copy(hexed[4:], t[6:])
	_, err := hex.Decode(h[:], hexed[:])
	return h, err == nil
}

// entryPath is the inverse of entryHash.
func entryPath(root string, h [32]byte) string {
	s := hex.EncodeToString(h[:])
	return filepath.Join(root, s[:2], s[2:4], s[4:])
}

// StartEvictor runs a sweep every cfg.Interval until stop is closed.
//
// A write refused for want of room starts a sweep early, which frees space for
// new entries. Waiting for the interval instead left a full cache refusing
// every result for up to that long, each one encoded again on the next request
// and refused again.
func (d *Disk) StartEvictor(cfg EvictConfig, stop <-chan struct{}) {
	d.startEvictor(cfg, stop, evictGap, func() {})
}

// startEvictor is StartEvictor with the early-sweep gap given, and a hook run
// after each sweep, for tests.
func (d *Disk) startEvictor(cfg EvictConfig, stop <-chan struct{}, gap time.Duration, swept func()) {
	if cfg.Interval <= 0 || (cfg.MaxBytes <= 0 && cfg.MaxAge <= 0) {
		return
	}
	// A refused write never waits longer than the interval would have.
	gap = min(gap, cfg.Interval)

	go func() {
		t := time.NewTicker(cfg.Interval)
		defer t.Stop()
		for {
			began := time.Now()
			removed, freed, err := d.Evict(cfg)
			if err != nil {
				slog.Warn("cache eviction failed", "error", err)
			} else if removed > 0 {
				slog.Info("cache evicted", "entries", removed, "bytes", freed)
			}
			swept()
			t.Reset(cfg.Interval)
			select {
			case <-stop:
				return
			case <-t.C:
			case <-d.full:
				// Not more often than gap: a cache that cannot make room, because
				// its bytes belong to a purge still being reclaimed, would
				// otherwise walk itself continuously.
				if wait := gap - time.Since(began); wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-stop:
						timer.Stop()
						return
					case <-timer.C:
					}
				}
			}
		}
	}()
}

// Evict performs one sweep and reports what it removed.
func (d *Disk) Evict(cfg EvictConfig) (removed int, freed int64, err error) {
	gen := d.Snapshot()
	root := d.generationRoot(gen.id)
	var entries []entry
	var total int64

	err = walkEntries(root, func(p string, info os.FileInfo) error {
		h, ok := entryHash(p)
		if !ok {
			return nil
		}
		entries = append(entries, entry{hash: h, size: info.Size(), used: atime(info).UnixNano(), id: identity(info)})
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}

	// Scan and sort without locking admission. Remove in short locked batches
	// so lookups and writes are not stalled for a whole sweep, and stop as
	// soon as a purge retires the generation being swept.
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.used, b.used) })
	locked, batch := false, 0
	release := func() {
		if locked {
			d.mu.Unlock()
			locked, batch = false, 0
			evictBatchReleased()
		}
	}
	defer release()
	acquire := func() bool {
		if !locked {
			d.mu.Lock()
			locked = true
		}
		if gen.id != d.active {
			release()
			return false
		}
		return true
	}
	drop := func(e entry) bool {
		if !acquire() {
			return false
		}
		defer func() {
			if batch++; batch >= evictBatch {
				release()
			}
		}()
		path := entryPath(root, e.hash)
		current, err := os.Lstat(path)
		if err != nil || identity(current) != e.id {
			return true
		}
		if err := os.Remove(path); err != nil {
			return true
		}
		d.addUsage(gen.id, -current.Size())
		removed++
		freed += current.Size()
		total -= e.size
		return true
	}

	// Age bound first: it is absolute, and dropping stale entries may already
	// bring the total under the size bound.
	if cfg.MaxAge > 0 {
		cutoff := time.Now().Add(-cfg.MaxAge).UnixNano()
		kept := entries[:0]
		for _, e := range entries {
			if e.used < cutoff {
				if !drop(e) {
					return removed, freed, nil
				}
				continue
			}
			kept = append(kept, e)
		}
		entries = kept
	}

	// Size bound: oldest-used first.
	target := cfg.MaxBytes
	if target <= 0 {
		return removed, freed, nil
	}
	if !acquire() {
		return removed, freed, nil
	}
	if d.pressure > 0 {
		// Retired entries are reclaimed separately. Leave room for both them
		// and the largest recent rejected entry when sweeping the active set.
		target = max(target-max(d.pressure, target/10), 0)
		target = max(target-max(d.usedBytes-total, 0), 0)
		d.pressure = 0
	}
	for _, e := range entries {
		if total <= target || !drop(e) {
			break
		}
	}

	return removed, freed, nil
}
