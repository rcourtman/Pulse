package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

// ErrOrganizationChanged means another write (or deletion) superseded the
// loaded snapshot. Callers must read and authorize a new intentional operation,
// not automatically retry or merge old grants into the current organization.
var ErrOrganizationChanged = errors.New("organization changed since it was read")

func organizationVersion(path string, data []byte) string {
	h := sha256.New()
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

type organizationFileLock struct {
	mu   sync.Mutex
	refs int
}

var organizationFileLocks = struct {
	sync.Mutex
	files map[string]*organizationFileLock
}{files: make(map[string]*organizationFileLock)}

// lockOrganizationFile serializes comparison/publication and deletion across
// persistence instances in this process. Entries include waiters and retire
// when unused, so removed tenants do not leave an unbounded lock registry.
// Locks never cover request-body reads, provider work or response transmission.
func lockOrganizationFile(path string) func() {
	organizationFileLocks.Lock()
	entry := organizationFileLocks.files[path]
	if entry == nil {
		entry = &organizationFileLock{}
		organizationFileLocks.files[path] = entry
	}
	entry.refs++
	organizationFileLocks.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		organizationFileLocks.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(organizationFileLocks.files, path)
		}
		organizationFileLocks.Unlock()
	}
}

// organizationWriteLockWait bounds the wait for a control plane command that holds
// an organization's directory. It holds it for one small write. After the wait the
// save goes ahead, still guarded by the version check.
const organizationWriteLockWait = 5 * time.Second

// lockOrganizationFileForWrite also takes a lock that other processes honor. The
// control plane's suspension command changes org.json while the workspace runs, and
// the version check alone leaves a gap before the rename.
func lockOrganizationFileForWrite(path string) func() {
	unlock := lockOrganizationFile(path)
	release := lockOrganizationDirectory(filepath.Dir(path), organizationWriteLockWait)
	return func() {
		release()
		unlock()
	}
}
