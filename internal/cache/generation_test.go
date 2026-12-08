package cache

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeRetiresEntriesAndSurvivesRestart(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := Key{SourcePath: "/image"}
	if err := d.Put(k, []byte("before")); err != nil {
		t.Fatal(err)
	}
	old := d.Snapshot()
	legacyPath := old.path(k)
	foreign := filepath.Join(filepath.Dir(legacyPath), "note.txt")
	if err := os.WriteFile(foreign, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Even a cache-shaped name may be owned by somebody other than iXoSS.
	raw := old.path(Key{SourcePath: "/raw"})
	if err := os.MkdirAll(filepath.Dir(raw), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raw, []byte("keep too"), 0o600); err != nil {
		t.Fatal(err)
	}
	open, err := old.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	if err := d.Purge(); err != nil {
		t.Fatal(err)
	}
	if err := old.Put(k, []byte("late")); err != nil {
		t.Fatal(err)
	}
	if old.FlightKey(k.Hash()) == d.Snapshot().FlightKey(k.Hash()) {
		t.Fatal("pre-purge and post-purge work shared a flight key")
	}
	for _, disk := range []*Disk{d, reopenDisk(t, d.root)} {
		if _, err := disk.Get(k); !errors.Is(err, ErrMiss) {
			t.Fatalf("retired data still readable: %v", err)
		}
	}
	if err := d.Put(k, []byte("after")); err != nil {
		t.Fatal(err)
	}
	if err := d.reclaimRetired(make(chan struct{}), new(bool)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy entry not reclaimed: %v", err)
	}
	for _, path := range []string{foreign, raw} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := io.ReadAll(open); err != nil || string(b) != "before" {
		t.Fatalf("open reader was interrupted: %q %v", b, err)
	}
	reopened := reopenDisk(t, d.root)
	current, err := reopened.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	current.Close()
	if err := reopened.Purge(); err != nil {
		t.Fatal(err)
	}
	if err := reopened.reclaimRetired(make(chan struct{}), new(bool)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(filepath.Dir(d.path(k))))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired generation still exists: %v", err)
	}
}

func TestPurgeFailureKeepsActiveGeneration(t *testing.T) {
	d := reopenDisk(t, t.TempDir())
	key := Key{SourcePath: "/image"}
	if err := d.Put(key, []byte("before")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(d.root, generationDir, generationFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.Purge(); err == nil {
		t.Fatal("publishing over a directory should fail")
	}
	if d.Snapshot().id != "" {
		t.Fatal("failed purge changed active generation")
	}
	e, err := d.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	e.Close()

	d.purging.Lock()
	defer d.purging.Unlock()
	if err := d.Purge(); !errors.Is(err, ErrPurgeInProgress) {
		t.Fatalf("unexpected parallel purge result: %v", err)
	}
}

func TestInterruptedReclaimIsRetried(t *testing.T) {
	d := reopenDisk(t, t.TempDir())
	key := Key{SourcePath: "/image"}
	path := d.path(key)
	if err := d.Put(key, []byte("resident")); err != nil {
		t.Fatal(err)
	}
	if err := d.Purge(); err != nil {
		t.Fatal(err)
	}
	interrupted := make(chan struct{})
	close(interrupted)
	cleaned := false
	if err := d.reclaimRetired(interrupted, &cleaned); err != nil || cleaned {
		t.Fatalf("interrupted sweep marked complete: %v", err)
	}
	if err := d.reclaimRetired(make(chan struct{}), &cleaned); err != nil || !cleaned {
		t.Fatalf("retry did not complete: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry left the retired entry: %v", err)
	}
}

func reopenDisk(t *testing.T, root string) *Disk {
	t.Helper()
	d, err := NewDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPurgeReleasesUnrecognizedFilesFromBudget(t *testing.T) {
	const limit = headerSize + 8
	root := t.TempDir()
	open := func() *Disk {
		d, err := NewBoundedDisk(root, limit)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := open()
	raw := d.path(Key{SourcePath: "/raw"})
	if err := os.MkdirAll(filepath.Dir(raw), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raw, make([]byte, limit), 0600); err != nil {
		t.Fatal(err)
	}
	d = open()
	for i := range 2 {
		if err := d.Purge(); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			d = open()
		}
		for range 2 {
			if err := d.reclaimRetired(make(chan struct{}), new(bool)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := os.Stat(raw); err != nil {
			t.Fatal(err)
		}
		fill(t, d, 2, 8)
		if got := totalBytes(t, d); got != limit {
			t.Fatalf("round %d: got %d bytes, want %d", i, got, limit)
		}
	}
}
