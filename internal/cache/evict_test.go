package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fill(t *testing.T, d *Disk, n, size int) {
	t.Helper()
	blob := make([]byte, size)
	for i := range n {
		k := Key{SourcePath: fmt.Sprintf("/img%d.jpg", i), SourceSize: 1, SourceMod: 1, Chain: "c"}
		if err := d.Put(k, blob); err != nil {
			t.Fatal(err)
		}
		// Space the writes so access times are distinguishable.
		time.Sleep(2 * time.Millisecond)
	}
}

func totalBytes(t *testing.T, d *Disk) int64 {
	t.Helper()
	_, b, err := d.Stats()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEvictBySize(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Ten entries include a digest header; eviction counts physical cache bytes.
	fill(t, d, 10, 1000)

	if got := totalBytes(t, d); got != 10*(1000+headerSize) {
		t.Fatalf("setup: %d bytes, want data plus headers", got)
	}

	removed, freed, err := d.Evict(EvictConfig{MaxBytes: 6000, Interval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	after := totalBytes(t, d)
	if after > 6000 {
		t.Errorf("after eviction: %d bytes, want <= 6000", after)
	}
	// The point of a size bound is to stop at the bound, not to empty the cache.
	if after == 0 {
		t.Errorf("eviction emptied the cache; removed=%d freed=%d", removed, freed)
	}
	if want := int64(6000); after < want-1000-headerSize {
		t.Errorf("evicted too much: %d bytes left, expected close to %d", after, want)
	}
}

func TestEvictUnderLimitDoesNothing(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 3, 1000)

	removed, _, err := d.Evict(EvictConfig{MaxBytes: 100000, Interval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Errorf("removed %d entries while under the limit", removed)
	}
}

func TestEvictByAge(t *testing.T) {
	dir := t.TempDir()
	d, err := NewDisk(dir)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 4, 100)

	// Backdate two entries past the age bound.
	old := time.Now().Add(-2 * time.Hour)
	n := 0
	walkFiles(t, dir, func(p string) {
		if n < 2 {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
			n++
		}
	})

	removed, _, err := d.Evict(EvictConfig{MaxAge: time.Hour, Interval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Errorf("removed %d entries, want 2", removed)
	}
	if entries, _, _ := d.Stats(); entries != 2 {
		t.Errorf("%d entries left, want 2", entries)
	}
}

func TestEvictDisabled(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 3, 1000)

	// No bounds set: nothing should go.
	removed, _, err := d.Evict(EvictConfig{Interval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Errorf("removed %d entries with no bound configured", removed)
	}
}

func walkFiles(t *testing.T, root string, fn func(string)) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		p := root + "/" + e.Name()
		if e.IsDir() {
			walkFiles(t, p, fn)
			continue
		}
		fn(p)
	}
}

func TestWriteLimitIncludesRetiredEntriesAndExistingFiles(t *testing.T) {
	root := t.TempDir()
	d, err := NewBoundedDisk(root, 2*(headerSize+16))
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 5, 16)
	if got := totalBytes(t, d); got != 2*(headerSize+16) {
		t.Fatalf("bytes after admission: %d", got)
	}
	d, err = NewBoundedDisk(root, 2*(headerSize+16))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Purge(); err != nil {
		t.Fatal(err)
	}
	fill(t, d, 1, 16)
	if got := totalBytes(t, d); got != 0 {
		t.Fatalf("write admitted before retired files were reclaimed: %d", got)
	}
	clean := false
	if err := d.reclaimRetired(make(chan struct{}), &clean); err != nil {
		t.Fatal(err)
	}
	fill(t, d, 1, 16)
	if got := totalBytes(t, d); got != headerSize+16 {
		t.Fatalf("write after reclaim: %d", got)
	}
}

func TestConcurrentWritesRespectCapacity(t *testing.T) {
	const capacity = 3 * (headerSize + 32)
	d, err := NewBoundedDisk(t.TempDir(), capacity)
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 20)
	for i := range cap(errs) {
		go func() {
			errs <- d.Put(Key{SourcePath: fmt.Sprintf("image-%d", i)}, make([]byte, 32))
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := totalBytes(t, d); got != capacity {
		t.Fatalf("cache contains %d bytes, want %d", got, capacity)
	}
}

func TestEvictReleasesLockBetweenBatchesAndStopsAfterPurge(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 6, 100)

	oldBatch, oldHook := evictBatch, evictBatchReleased
	t.Cleanup(func() { evictBatch, evictBatchReleased = oldBatch, oldHook })
	evictBatch = 2
	batches := 0
	evictBatchReleased = func() {
		batches++
		if batches != 1 {
			return
		}
		// Taking the lock here would deadlock if the sweep still held it.
		if _, err := d.Get(Key{SourcePath: "/missing.jpg"}); err != ErrMiss {
			t.Errorf("lookup during sweep: %v", err)
		}
		if err := d.Purge(); err != nil {
			t.Error(err)
		}
	}

	removed, _, err := d.Evict(EvictConfig{MaxBytes: 1, Interval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if removed != evictBatch {
		t.Fatalf("removed %d entries, want only the batch before the purge (%d)", removed, evictBatch)
	}
}

func TestRefusedWriteStartsAnEarlySweep(t *testing.T) {
	const entry = headerSize + 100
	d, err := NewBoundedDisk(t.TempDir(), 4*entry)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 4, 100)

	stop := make(chan struct{})
	defer close(stop)
	swept := make(chan struct{}, 4)
	d.startEvictor(EvictConfig{MaxBytes: 4 * entry, Interval: time.Hour}, stop, 0,
		func() { swept <- struct{}{} })
	<-swept // the first sweep, which finds the cache at its bound

	k := Key{SourcePath: "/new.jpg", SourceSize: 1, SourceMod: 1, Chain: "c"}
	if err := d.Put(k, make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(k); err != ErrMiss {
		t.Fatalf("setup: a write past the bound was admitted (%v)", err)
	}

	select {
	case <-swept:
	case <-time.After(10 * time.Second):
		t.Fatal("a refused write did not start a sweep before the interval")
	}
	if err := d.Put(k, make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	e, err := d.Get(k)
	if err != nil {
		t.Fatalf("write after the early sweep: %v", err)
	}
	e.Close()
}

func TestEarlySweepsAreSpacedByTheGap(t *testing.T) {
	const entry = headerSize + 100
	d, err := NewBoundedDisk(t.TempDir(), 4*entry)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 4, 100)

	stop := make(chan struct{})
	defer close(stop)
	swept := make(chan struct{}, 4)
	d.startEvictor(EvictConfig{MaxBytes: 4 * entry, Interval: time.Hour}, stop, time.Hour,
		func() { swept <- struct{}{} })
	<-swept

	if err := d.Put(Key{SourcePath: "/new.jpg"}, make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-swept:
		t.Fatal("swept again inside the gap")
	case <-time.After(300 * time.Millisecond):
	}
}

// A sweep removes a file only if its name still holds the file it listed:
// a result written over the name since then is newer than the sweep knows.
func TestEvictSkipsAnEntryReplacedSinceTheWalk(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, d, 4, 100)
	replaced := d.path(Key{SourcePath: "/img1.jpg", SourceSize: 1, SourceMod: 1, Chain: "c"})

	oldBatch, oldHook := evictBatch, evictBatchReleased
	t.Cleanup(func() { evictBatch, evictBatchReleased = oldBatch, oldHook })
	evictBatch = 1
	done := false
	evictBatchReleased = func() {
		if done {
			return
		}
		done = true
		// After the oldest entry goes, and before the next is looked at.
		if err := os.WriteFile(replaced+".new", []byte("replacement"), 0o600); err != nil {
			t.Error(err)
		}
		if err := os.Rename(replaced+".new", replaced); err != nil {
			t.Error(err)
		}
	}

	const entry = headerSize + 100
	if _, _, err := d.Evict(EvictConfig{MaxBytes: 2 * entry, Interval: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(replaced); err != nil || string(b) != "replacement" {
		t.Errorf("the file written over an entry during the sweep: %q, %v; want it kept", b, err)
	}
}

func TestEntryPathRoundTrip(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := d.generationRoot(d.Snapshot().id)
	path := d.path(Key{SourcePath: "/x.jpg"})
	h, ok := entryHash(path)
	if !ok || entryPath(root, h) != path {
		t.Fatalf("entryHash(%q) = %x, %v; entryPath gives %q", path, h, ok, entryPath(root, h))
	}
	if _, ok := entryHash(filepath.Join(root, "ab", "cd", "short")); ok {
		t.Error("a name that is not a digest was accepted")
	}
}
