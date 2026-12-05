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

// Local serves objects from a single directory tree.
//
// The only job here that matters is refusing to serve anything outside the
// configured root, or under a different directory from the one the request
// names. `..` and other dot-only segments are refused outright, and symlinks
// inside the root pointing outside it are caught by evaluating them and
// re-checking.
type Local struct {
	root string // absolute, symlinks already evaluated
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
	// Evaluate the root's own symlinks once, so later comparisons are made
	// between two fully-resolved paths.
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("source: root %q: %w", root, err)
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("source: root %q is not a directory", root)
	}
	return &Local{root: real}, nil
}

// Root is the resolved root directory.
func (l *Local) Root() string { return l.root }

// Ready reports whether the root can still be listed: an unmounted or removed
// directory otherwise shows up only as every object being missing.
func (l *Local) Ready() error {
	d, err := os.Open(l.root)
	if err != nil {
		return err
	}
	defer d.Close()
	if _, err := d.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Describe implements Source.
func (l *Local) Describe() string { return l.root }

// Stat resolves and stats without opening.
func (l *Local) Stat(_ context.Context, urlPath string) (*Info, error) {
	name, err := l.resolve(urlPath)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	return &Info{
		Key:     name,
		Size:    st.Size(),
		ModTime: st.ModTime().UnixNano(),
	}, nil
}

// Open resolves urlPath (the request's URL path, already decoded by net/http)
// and opens the file.
func (l *Local) Open(_ context.Context, urlPath string) (*Object, error) {
	name, err := l.resolve(urlPath)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotRegular
	}

	return newObject(Info{
		Key:     name,
		Size:    st.Size(),
		ModTime: st.ModTime().UnixNano(),
	}, f, f), nil
}

// resolve maps a decoded URL path to an absolute path guaranteed to sit under
// the root. net/http has already decoded it; decoding again would make a file
// named "a%20b.png" unreachable.
func (l *Local) resolve(urlPath string) (string, error) {
	// A NUL byte truncates the name in the syscall layer of some systems.
	if strings.ContainsRune(urlPath, 0) {
		return "", ErrOutsideRoot
	}

	// The path is already in the form that would reach the filesystem, so every
	// spelling of ".." in the URL is covered. Collapsing them instead would stay under the root
	// but let "/public/../private/x" slip past a proxy or CDN that only allows
	// the "/public/" prefix (imgproxy 47634b8f).
	if hasDotOnlySegment(urlPath) {
		return "", ErrOutsideRoot
	}

	// Rooting the path before cleaning it is a second line of defence: nothing
	// can climb past the top.
	clean := filepath.Clean("/" + strings.TrimPrefix(urlPath, "/"))
	name := filepath.Join(l.root, clean)

	// Join+Clean keeps the name under the root. The remaining hole is a symlink
	// inside the root pointing out of it, so resolve and re-check. A path that
	// does not exist yet cannot be a symlink escape, so a missing file is
	// reported as such rather than as an escape.
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	if real != l.root && !strings.HasPrefix(real, l.root+string(filepath.Separator)) {
		return "", ErrOutsideRoot
	}

	return real, nil
}

// hasDotOnlySegment reports a segment of two or more dots and nothing else,
// such as ".." or "...". A single "." names the same directory and is allowed,
// as are names that merely contain dots, such as "..photo.jpg".
func hasDotOnlySegment(path string) bool {
	for seg := range strings.SplitSeq(path, "/") {
		if len(seg) > 1 && strings.Trim(seg, ".") == "" {
			return true
		}
	}
	return false
}
