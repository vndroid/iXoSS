//go:build unix

package source

import (
	"fmt"
	"os"
	"syscall"
)

// Check the descriptor's type after opening without waiting on a FIFO.
const openReadFlags = os.O_RDONLY | syscall.O_NONBLOCK

// A relative link can switch between targets with identical size and mtime.
func fileKey(path string, info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%s\x00%d:%d", path, st.Dev, st.Ino)
}
