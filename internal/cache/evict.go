package cache

import (
	"log/slog"
	"os"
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

// entry is one cached file, as seen by the sweeper.
type entry struct {
	path string
	size int64
	used time.Time
	info os.FileInfo
}

// StartEvictor runs a sweep every cfg.Interval until stop is closed.
//
// When admission pressure occurs, the next sweep frees space for new entries.
func (d *Disk) StartEvictor(cfg EvictConfig, stop <-chan struct{}) {
	if cfg.Interval <= 0 || (cfg.MaxBytes <= 0 && cfg.MaxAge <= 0) {
		return
	}

	go func() {
		t := time.NewTicker(cfg.Interval)
		defer t.Stop()
		for {
			removed, freed, err := d.Evict(cfg)
			if err != nil {
				slog.Warn("cache eviction failed", "error", err)
			} else if removed > 0 {
				slog.Info("cache evicted", "entries", removed, "bytes", freed)
			}
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	}()
}

// Evict performs one sweep and reports what it removed.
func (d *Disk) Evict(cfg EvictConfig) (removed int, freed int64, err error) {
	gen := d.Snapshot()
	var entries []entry
	var total int64

	err = walkEntries(d.generationRoot(gen.id), func(p string, info os.FileInfo) error {
		entries = append(entries, entry{path: p, size: info.Size(), used: atime(info), info: info})
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}

	// Scan and sort without locking admission. Remove in short locked batches
	// so lookups and writes are not stalled for a whole sweep, and stop as
	// soon as a purge retires the generation being swept.
	slices.SortFunc(entries, func(a, b entry) int { return a.used.Compare(b.used) })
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
		current, err := os.Lstat(e.path)
		if err != nil || !os.SameFile(e.info, current) {
			return true
		}
		if err := os.Remove(e.path); err != nil {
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
		cutoff := time.Now().Add(-cfg.MaxAge)
		kept := entries[:0]
		for _, e := range entries {
			if e.used.Before(cutoff) {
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
