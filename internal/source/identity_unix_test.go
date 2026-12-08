//go:build unix

package source

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetargetedSymlinkChangesFileKey(t *testing.T) {
	root := t.TempDir()
	local, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	stamp := time.Unix(1700000000, 0)
	link := filepath.Join(root, "current")
	var previous *Info
	for _, name := range []string{"a", "b"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(name, link); err != nil {
			t.Fatal(err)
		}
		info, err := local.Stat(t.Context(), "/current")
		if err != nil {
			t.Fatal(err)
		}
		obj, err := local.Open(t.Context(), "/current")
		if err != nil {
			t.Fatal(err)
		}
		obj.Close()
		if obj.Info != *info {
			t.Fatal("Stat and Open disagree")
		}
		if previous != nil && info.Key == previous.Key {
			t.Fatal("different targets have the same key")
		}
		previous = info
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
}
