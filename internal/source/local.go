package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Local serves objects from one directory pinned for the life of the server.
type Local struct {
	root       *os.Root
	configured string
}

var _ Source = (*Local)(nil)

// NewLocal opens root, which must be an existing directory.
func NewLocal(root string) (*Local, error) {
	if root == "" {
		return nil, fmt.Errorf("source: root directory is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("source: root %q: %w", root, err)
	}
	dir, err := os.OpenRoot(real)
	if err != nil {
		return nil, fmt.Errorf("source: root %q: %w", root, err)
	}
	return &Local{root: dir, configured: abs}, nil
}

func (l *Local) Root() string { return l.root.Name() }

func (l *Local) Close() error { return l.root.Close() }

// Ready checks that the configured name still points to the directory we serve.
func (l *Local) Ready() error {
	current, err := os.Stat(l.configured)
	if err != nil {
		return err
	}
	d, err := l.root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	pinned, err := d.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(current, pinned) {
		return errors.New("source: root directory changed since startup")
	}
	if _, err := d.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (l *Local) Describe() string { return l.Root() }

func (l *Local) Stat(_ context.Context, urlPath string) (*Info, error) {
	name, err := relativeName(urlPath)
	if err != nil {
		return nil, err
	}
	st, err := l.root.Stat(name)
	if err != nil {
		return nil, lookupError(err)
	}
	info, err := l.fileInfo(name, st)
	if err != nil {
		return nil, err
	}
	return &info, nil
}

func (l *Local) Open(_ context.Context, urlPath string) (*Object, error) {
	name, err := relativeName(urlPath)
	if err != nil {
		return nil, err
	}
	f, err := l.root.OpenFile(name, openReadFlags, 0)
	if err != nil {
		return nil, lookupError(err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	info, err := l.fileInfo(name, st)
	if err != nil {
		f.Close()
		return nil, err
	}
	return newObject(info, f, f), nil
}

func (l *Local) fileInfo(name string, st os.FileInfo) (Info, error) {
	if !st.Mode().IsRegular() {
		return Info{}, ErrNotRegular
	}
	return Info{Key: fileKey(filepath.Join(l.Root(), name), st), Size: st.Size(), ModTime: st.ModTime().UnixNano()}, nil
}

// net/http already decoded the URL path. Preserve any remaining percent bytes.
func relativeName(urlPath string) (string, error) {
	if strings.ContainsRune(urlPath, 0) || hasDotOnlySegment(urlPath) {
		return "", ErrOutsideRoot
	}
	name := filepath.Clean(strings.TrimLeft(urlPath, "/"))
	if !filepath.IsLocal(name) {
		return "", ErrOutsideRoot
	}
	return name, nil
}

func lookupError(err error) error {
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	// os.Root does not expose its path escape error as a sentinel.
	var pathErr *os.PathError
	if errors.As(err, &pathErr) && pathErr.Err.Error() == "path escapes from parent" {
		return ErrOutsideRoot
	}
	return err
}

// A single dot names the same directory. Two or more dots alone are refused.
func hasDotOnlySegment(path string) bool {
	for seg := range strings.SplitSeq(path, "/") {
		if len(seg) > 1 && strings.Trim(seg, ".") == "" {
			return true
		}
	}
	return false
}
