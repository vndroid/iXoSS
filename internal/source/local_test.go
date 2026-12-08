package source

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// newRoot builds a temporary tree:
//
//	root/ok.txt
//	root/sub/nested.txt
//	root/escape       -> ../outside/secret.txt   (symlink out of the root)
//	outside/secret.txt
func newRoot(t *testing.T) (root string, secret string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")

	for _, d := range []string{root, filepath.Join(root, "sub"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "ok.txt"), "ok")
	write(filepath.Join(root, "sub", "nested.txt"), "nested")
	secret = filepath.Join(outside, "secret.txt")
	write(secret, "secret")

	if runtime.GOOS != "windows" {
		if err := os.Symlink(secret, filepath.Join(root, "escape")); err != nil {
			t.Fatal(err)
		}
	}
	return root, secret
}

func TestOpenAllowsPathsInsideRoot(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"/ok.txt", "ok.txt", "/sub/nested.txt", "/sub/./nested.txt"} {
		f, err := l.Open(context.Background(), p)
		if err != nil {
			t.Errorf("Open(%q): %v", p, err)
			continue
		}
		f.Close()
	}
}

func TestOpenRejectsEscapes(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}

	cases := []string{
		"/../outside/secret.txt",
		"/sub/../../outside/secret.txt",
		"/../../etc/passwd",
		"////../outside/secret.txt",
		"/sub/./../../outside/secret.txt",
	}
	for _, p := range cases {
		f, err := l.Open(context.Background(), p)
		if err == nil {
			f.Close()
			t.Errorf("Open(%q): expected refusal, got success", p)
			continue
		}
		if !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("Open(%q): got %v, want ErrOutsideRoot", p, err)
		}
	}
}

// Dot-only segments are refused even when they would stay under the root
// (imgproxy 47634b8f). urlPath is what net/http hands over, already decoded.
func TestDotOnlySegmentsRejected(t *testing.T) {
	root, _ := newRoot(t)
	if err := os.WriteFile(filepath.Join(root, "sub", "..b.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{
		"/sub/../ok.txt",
		"sub/../ok.txt",
		"/sub/..",
		"/sub/.../nested.txt",
	} {
		if _, err := l.Stat(context.Background(), p); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("Stat(%q): got %v, want ErrOutsideRoot", p, err)
		}
		if f, err := l.Open(context.Background(), p); !errors.Is(err, ErrOutsideRoot) {
			if err == nil {
				f.Close()
			}
			t.Errorf("Open(%q): got %v, want ErrOutsideRoot", p, err)
		}
	}

	// Dots inside a name are not a segment of their own.
	for _, p := range []string{"/sub/..b.txt", "/./ok.txt"} {
		if _, err := l.Stat(context.Background(), p); err != nil {
			t.Errorf("Stat(%q): %v", p, err)
		}
	}
}

func TestOpenRejectsSymlinkOutOfRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}

	f, err := l.Open(context.Background(), "/escape")
	if err == nil {
		f.Close()
		t.Fatal("Open(/escape): a symlink out of the root was served")
	}
	if !errors.Is(err, ErrOutsideRoot) {
		t.Errorf("Open(/escape): got %v, want ErrOutsideRoot", err)
	}
}

func TestOpenRejectsDirectory(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.Open(context.Background(), "/sub")
	if err == nil {
		f.Close()
		t.Fatal("Open(/sub): a directory was opened as a file")
	}
	if !errors.Is(err, ErrNotRegular) {
		t.Errorf("got %v, want ErrNotRegular", err)
	}
}

func TestOpenMissing(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Open(context.Background(), "/nope.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestNewLocalRejectsFile(t *testing.T) {
	root, _ := newRoot(t)
	if _, err := NewLocal(filepath.Join(root, "ok.txt")); err == nil {
		t.Fatal("NewLocal accepted a regular file as the root")
	}
}

// urlPath arrives decoded. A percent sequence left in it is part of the name.
func TestPercentInFileNameIsLiteral(t *testing.T) {
	root, _ := newRoot(t)
	if err := os.WriteFile(filepath.Join(root, "a%20b.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Stat(context.Background(), "/a%20b.txt"); err != nil {
		t.Errorf("literal percent name: %v", err)
	}
	for _, p := range []string{"/a b.txt", "/sub/%2e%2e/ok.txt", "/sub%2Fnested.txt"} {
		if _, err := l.Stat(context.Background(), p); !errors.Is(err, ErrNotFound) {
			t.Errorf("Stat(%q): got %v, want ErrNotFound", p, err)
		}
	}
}

func TestLocalKeepsTheOpenedRootAcrossDirectoryRename(t *testing.T) {
	root, _ := newRoot(t)
	l, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if err := os.Rename(root, root+"-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := l.Ready(); err == nil {
		t.Fatal("replacement directory was reported ready")
	}
	obj, err := l.Open(context.Background(), "/ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Close()
	b, err := obj.ReadAll(16)
	if err != nil || string(b) != "ok" {
		t.Fatalf("pinned object: %q, %v", b, err)
	}
}
