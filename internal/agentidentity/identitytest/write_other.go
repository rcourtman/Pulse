//go:build !linux

package identitytest

import "os"

func writeExecutable(path string, content []byte) error {
	return os.WriteFile(path, content, 0700)
}
