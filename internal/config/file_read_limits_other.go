//go:build !unix

package config

import "os"

func openRegularFileNonBlocking(path string) (*os.File, error) {
	return os.Open(path)
}
