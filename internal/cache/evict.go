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

	// Scan and sort without locking admission. Only remove entries still
	// present in the same generation and unchanged since the scan.
	slices.SortFunc(entries, func(a, b entry) int { return a.used.Compare(b.used) })
	d.mu.Lock()
	defer d.mu.Unlock()
	if gen.id != d.active {
		return 0, 0, nil
	}
	drop := func(e entry) {
		current, err := os.Lstat(e.path)
		if err != nil || !os.SameFile(e.info, current) {
			return
		}
		if err := os.Remove(e.path); err != nil {
			return
		}
		d.addUsage(gen.id, -current.Size())
		removed++
		freed += current.Size()
		total -= e.size
	}

	// Age bound first: it is absolute, and dropping stale entries may already
	// bring the total under the size bound.
	if cfg.MaxAge > 0 {
		cutoff := time.Now().Add(-cfg.MaxAge)
		kept := entries[:0]
		for _, e := range entries {
			if e.used.Before(cutoff) {
				drop(e)
				continue
			}
			kept = append(kept, e)
		}
		entries = kept
	}

	// Size bound: oldest-used first.
	target := cfg.MaxBytes
	if target > 0 && d.pressure > 0 {
		// Retired entries are reclaimed separately. Leave room for both them
		// and the largest recent rejected entry when sweeping the active set.
		target = max(target-max(d.pressure, target/10), 0)
		target = max(target-max(d.usedBytes-total, 0), 0)
		d.pressure = 0
	}
	if cfg.MaxBytes > 0 && total > target {
		for _, e := range entries {
			if total <= target {
				break
			}
			drop(e)
		}
	}

	return removed, freed, nil
}
