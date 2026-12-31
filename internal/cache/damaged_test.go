package cache

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"testing"
)

// A crash of the host can leave an entry shorter, or longer, than was written.
// Such an entry is a miss, and the next write replaces it.
func TestDamagedEntryIsAMiss(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := Key{SourcePath: "/image"}
	data := []byte("encoded image bytes")
	for _, size := range []int{0, 8, headerSize - 1, headerSize, headerSize + 5, headerSize + len(data) - 1, headerSize + len(data) + 1} {
		if err := d.Put(k, data); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(d.path(k), int64(size)); err != nil {
			t.Fatal(err)
		}
		if e, err := d.Get(k); !errors.Is(err, ErrMiss) {
			if e != nil {
				e.Close()
			}
			t.Errorf("%d bytes: %v, want a miss", size, err)
		}
	}
	if err := d.Put(k, data); err != nil {
		t.Fatal(err)
	}
	e, err := d.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if b, err := io.ReadAll(e); err != nil || !bytes.Equal(b, data) {
		t.Errorf("rewritten entry: %q %v", b, err)
	}
}

// Entries of the format before are not served, and a purge still deletes them.
func TestLengthlessEntryIsAMissAndPurged(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := Key{SourcePath: "/image"}
	data := []byte("encoded image bytes")
	if err := d.Put(k, data); err != nil {
		t.Fatal(err)
	}
	name := d.path(k)
	digest := sha256.Sum256(data)
	old := append(append(lengthlessMagic[:], digest[:]...), data...)
	if err := os.WriteFile(name, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err := d.Get(k); !errors.Is(err, ErrMiss) {
		if e != nil {
			e.Close()
		}
		t.Errorf("%v, want a miss", err)
	}
	if err := d.Purge(); err != nil {
		t.Fatal(err)
	}
	cleaned := false
	if err := d.reclaimRetired(nil, &cleaned); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Errorf("left behind by a purge: %v", err)
	}
}
