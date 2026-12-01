//go:build unix

package config

import (
	"os"
	"syscall"
)

// openRegularFileNonBlocking opens path with O_NONBLOCK so opening a FIFO with
// no writer never blocks before f.Stat() validates that it is a regular file.
func openRegularFileNonBlocking(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
