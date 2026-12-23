//go:build !linux && !darwin

package cache

import (
	"os"
	"time"
)

// atime falls back to the modification time where access times are not
// available through os.FileInfo, making eviction FIFO rather than LRU.
//
// This covers Windows and the BSDs. FreeBSD and NetBSD spell the field
// Atimespec like Darwin does, and OpenBSD and Dragonfly spell it Atim like
// Linux; rather than carry four variants for platforms nobody has tested the
// service on, they all land here and lose LRU. Only Linux is supported.
func atime(info os.FileInfo) time.Time { return info.ModTime() }

// identity stands in for device and inode, which os.FileInfo does not carry
// here, with the modification time and size: a replacement written since the
// sweep listed the file almost always differs in one of them.
func identity(info os.FileInfo) fileID {
	return fileID{dev: uint64(info.ModTime().UnixNano()), ino: uint64(info.Size())}
}
