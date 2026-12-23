package source

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPeekLeavesTheBytesForReadAll(t *testing.T) {
	const body = "0123456789abcdef"
	obj := newObject(Info{Size: int64(len(body))}, strings.NewReader(body), nil)
	head, err := obj.Peek(4)
	if err != nil || string(head) != body[:4] {
		t.Fatalf("Peek = %q, %v; want %q", head, err, body[:4])
	}
	b, err := obj.ReadAll(int64(len(body)))
	if err != nil || string(b) != body {
		t.Fatalf("ReadAll after Peek = %q, %v; want the whole file", b, err)
	}
}

func TestReadAllRefusesPastTheLimit(t *testing.T) {
	obj := newObject(Info{Size: 16}, strings.NewReader("0123456789abcdef"), nil)
	if _, err := obj.ReadAll(8); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
}

func TestReadAllBoundsAFileThatGrowsAfterStat(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "growing.bin")
	if err := os.WriteFile(name, []byte("small"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := l.Open(context.Background(), "/growing.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Close()
	if obj.Size != 5 {
		t.Fatalf("stat size = %d, want 5", obj.Size)
	}
	if err := os.WriteFile(name, []byte(strings.Repeat("x", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := obj.ReadAll(10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a stale stat bypassed the read bound: %v", err)
	}
}

func TestLocalStatAndOpenUseFileIdentity(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := l.Stat(context.Background(), "/ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := l.Open(context.Background(), "/ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Close()
	file, err := os.Stat(filepath.Join(root, "ok.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if obj.Info != *stat || stat.ModTime != file.ModTime().UnixNano() || stat.Size != file.Size() {
		t.Fatalf("inconsistent local file identity: stat=%+v, open=%+v", stat, obj.Info)
	}
}

func TestReadAllAllocatesTheStatSizeOnce(t *testing.T) {
	body := strings.Repeat("x", 100_000)
	obj := newObject(Info{Size: int64(len(body))}, strings.NewReader(body), nil)
	b, err := obj.ReadAll(1 << 20)
	if err != nil || len(b) != len(body) {
		t.Fatalf("ReadAll = %d bytes, %v; want %d", len(b), err, len(body))
	}
	if cap(b) != len(body)+1 {
		t.Errorf("capacity %d for a %d-byte object: the buffer grew", cap(b), len(body))
	}
}

func TestReadAllReadsMoreThanTheStatSize(t *testing.T) {
	// A file that grew after stat is read whole, within the limit.
	const body = "0123456789abcdef"
	obj := newObject(Info{Size: 4}, strings.NewReader(body), nil)
	b, err := obj.ReadAll(int64(len(body)))
	if err != nil || string(b) != body {
		t.Fatalf("ReadAll = %q, %v; want %q", b, err, body)
	}
	if b, err := newObject(Info{}, strings.NewReader(body), nil).ReadAll(0); err != nil || string(b) != body {
		t.Fatalf("unbounded ReadAll with no size = %q, %v; want %q", b, err, body)
	}
}

func TestChangedSeesAnInPlaceRewriteOnly(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "a.bin")
	if err := os.WriteFile(name, []byte("first version"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	open := func() *Object {
		t.Helper()
		obj, err := l.Open(context.Background(), "/a.bin")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { obj.Close() })
		return obj
	}

	obj := open()
	if changed, err := obj.Changed(); changed || err != nil {
		t.Fatalf("untouched file: changed = %v, %v", changed, err)
	}

	// A rename leaves the open file as it was.
	if err := os.WriteFile(name+".new", []byte("second, longer version"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+".new", name); err != nil {
		t.Fatal(err)
	}
	if changed, err := obj.Changed(); changed || err != nil {
		t.Errorf("file replaced by a rename: changed = %v, %v; want the open one unchanged", changed, err)
	}

	// Writing the same file in place changes what the open file reads.
	obj = open()
	if err := os.WriteFile(name, []byte("third"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := obj.Changed(); !changed || err != nil {
		t.Errorf("file rewritten in place: changed = %v, %v; want true", changed, err)
	}

	if changed, err := newObject(Info{Size: 3}, strings.NewReader("abc"), nil).Changed(); changed || err != nil {
		t.Errorf("reader without Stat: changed = %v, %v; want false", changed, err)
	}
}
