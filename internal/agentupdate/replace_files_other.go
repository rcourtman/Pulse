//go:build !windows

package agentupdate

import "os"

func renameExecutable(from, to string) error {
	return os.Rename(from, to)
}
