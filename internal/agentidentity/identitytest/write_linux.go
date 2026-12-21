package identitytest

import (
	"os"
	"syscall"
)

func writeExecutable(path string, content []byte) error {
	// A concurrent fork can retain the writable descriptor until its exec,
	// even with O_CLOEXEC. If another child tries to execute this new file
	// first, Linux then returns ETXTBSY. Exclude forks until WriteFile closes
	// the descriptor, without serializing or retrying any fixture execution.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, content, 0700)
}
