package cache

import (
	"fmt"
	"strconv"
	"testing"
	"time"
)

// filledCache writes n small entries, spread over the fan-out as real keys
// are, and returns the directory.
func filledCache(b *testing.B, n int) string {
	b.Helper()
	dir := b.TempDir()
	d, err := NewDisk(dir)
	if err != nil {
		b.Fatal(err)
	}
	blob := make([]byte, 64)
	for i := range n {
		k := Key{SourcePath: "/img" + strconv.Itoa(i) + ".jpg", SourceSize: 1, SourceMod: 1, Chain: "c"}
		if err := d.Put(k, blob); err != nil {
			b.Fatal(err)
		}
	}
	return dir
}

var benchSizes = []int{20_000, 100_000}

// BenchmarkSweep measures one eviction sweep of a cache within its bounds:
// the walk and the bookkeeping, with nothing to remove. B/op is everything a
// sweep allocates, most of it the walk's short-lived file information; what it
// holds at its peak is lower, and is best seen in a process's peak memory.
func BenchmarkSweep(b *testing.B) {
	for _, n := range benchSizes {
		dir := filledCache(b, n)
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			d, err := NewDisk(dir)
			if err != nil {
				b.Fatal(err)
			}
			cfg := EvictConfig{MaxBytes: 1 << 40, Interval: time.Minute}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, _, err := d.Evict(cfg); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkOpen measures counting an existing cache, which a start does before
// it serves anything.
func BenchmarkOpen(b *testing.B) {
	for _, n := range benchSizes {
		dir := filledCache(b, n)
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := NewBoundedDisk(dir, 1<<40); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
