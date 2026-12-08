//go:build unix

package source

import (
	"os"
	"syscall"
)

// Check the descriptor's type after opening without waiting on a FIFO.
const openReadFlags = os.O_RDONLY | syscall.O_NONBLOCK
