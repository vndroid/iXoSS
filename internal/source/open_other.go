//go:build !unix

package source

import "os"

const openReadFlags = os.O_RDONLY

func fileKey(path string, _ os.FileInfo) string { return path }
