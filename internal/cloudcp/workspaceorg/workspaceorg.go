// Package workspaceorg reads and changes the organization files inside a hosted workspace's
// directory from the control plane.
//
// The workspace may be running and saving the same file. So every file is opened,
// replaced and removed through a handle on its organization's directory, only plain
// files and directories are used, and opening one never blocks.
package workspaceorg

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
	"golang.org/x/sys/unix"
)

const (
	updateAttempts   = 20
	maxMetadataBytes = 16 << 20

	metadataFile       = "org.json"
	openDirectoryFlags = os.O_RDONLY | unix.O_DIRECTORY | unix.O_NONBLOCK
)

var (
	// LockWait bounds the wait for another change to finish.
	LockWait = 5 * time.Second

	// ErrChanged means the workspace saved the organization at the same moment.
	ErrChanged = errors.New("the workspace keeps saving this organization, try again")

	validOrgID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// Workspace is one hosted workspace's data directory.
type Workspace struct{ root *os.Root }

// Open opens the workspace's directory, which must not itself be a link.
func Open(dataDir string) (*Workspace, error) {
	info, err := os.Lstat(dataDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dataDir)
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	return &Workspace{root: root}, nil
}

// Close releases the directory.
func (w *Workspace) Close() error { return w.root.Close() }

// Names lists every entry where organizations are kept, including ones that Read
// refuses, so that a caller can report them.
func (w *Workspace) Names() ([]string, error) {
	info, err := w.root.Lstat("orgs")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("orgs is not a directory")
	}
	dir, err := w.root.OpenFile("orgs", openDirectoryFlags, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Readdirnames(-1)
}

// Read loads one organization. The error matches os.ErrNotExist if there is none.
func (w *Workspace) Read(orgID string) (*models.Organization, error) {
	dir, err := w.openOrg(orgID)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	stored, err := load(dir, orgID)
	if err != nil {
		return nil, err
	}
	return &stored.Organization, nil
}

// Update saves what change does to an organization, unless it returns false. It
// may run change again, on a fresh copy, if the workspace saves at the same moment.
func (w *Workspace) Update(ctx context.Context, orgID string, change func(*models.Organization) (bool, error)) error {
	// One wait covers every attempt.
	lockBy := time.Now().Add(LockWait)
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := w.updateOnce(ctx, orgID, lockBy, change)
		if !errors.Is(err, ErrChanged) || attempt == updateAttempts {
			return err
		}
	}
}

func (w *Workspace) updateOnce(ctx context.Context, orgID string, lockBy time.Time, change func(*models.Organization) (bool, error)) error {
	dir, err := w.openOrg(orgID)
	if err != nil {
		return err
	}
	// Closing the directory also releases the lock.
	defer dir.Close()
	if err := lock(ctx, dir, lockBy); err != nil {
		return err
	}
	stored, err := load(dir, orgID)
	if err != nil {
		return err
	}
	if changed, err := change(&stored.Organization); err != nil || !changed {
		return err
	}
	data, err := stored.encode()
	if err != nil {
		return err
	}
	err = replace(dir, data, stored.info)
	if errors.Is(err, os.ErrNotExist) {
		// The organization was there a moment ago. Callers take a missing one to
		// mean there was nothing to change, and nothing has been changed.
		return ErrChanged
	}
	return err
}

type storedOrg struct {
	models.Organization
	fields map[string]json.RawMessage
	info   os.FileInfo
}

// encode keeps the stored fields that this release doesn't know, because the
// workspace can run a newer one.
func (o *storedOrg) encode() ([]byte, error) {
	data, err := json.Marshal(o.Organization)
	if err != nil {
		return nil, err
	}
	known := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &known); err != nil {
		return nil, err
	}
	// Workspaces read names in any case, so drop every spelling of a known one.
	for name := range o.fields {
		if knownField(name) {
			delete(o.fields, name)
		}
	}
	for name, value := range known {
		o.fields[name] = value
	}
	return json.MarshalIndent(o.fields, "", "  ")
}

func knownField(name string) bool {
	org := reflect.TypeFor[models.Organization]()
	for i := range org.NumField() {
		tag, _, _ := strings.Cut(org.Field(i).Tag.Get("json"), ",")
		if tag != "-" && strings.EqualFold(tag, name) {
			return true
		}
	}
	return false
}

func (w *Workspace) openOrg(orgID string) (*os.File, error) {
	if !validOrgID.MatchString(orgID) || orgID == "." || orgID == ".." {
		return nil, errors.New("invalid organization ID")
	}
	path := filepath.Join("orgs", orgID)
	for _, dir := range []string{"orgs", path} {
		info, err := w.root.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("organization not found: %w", os.ErrNotExist)
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
	}
	return w.root.OpenFile(path, openDirectoryFlags, 0)
}

// openInDirectory opens a file directly inside dir, never through a link.
func openInDirectory(dir *os.File, name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, mode)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}

func load(dir *os.File, orgID string) (*storedOrg, error) {
	const name = metadataFile
	f, err := openInDirectory(dir, name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxMetadataBytes {
		return nil, fmt.Errorf("%s is not a regular file of a sensible size", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMetadataBytes))
	if err != nil {
		return nil, err
	}
	org := &storedOrg{info: info}
	if err := json.Unmarshal(data, &org.Organization); err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if err := json.Unmarshal(data, &org.fields); err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if org.fields == nil {
		return nil, fmt.Errorf("%s is empty", name)
	}
	if org.ID != "" && org.ID != orgID {
		return nil, fmt.Errorf("%s belongs to organization %q", name, org.ID)
	}
	// Older records have no ID. The directory is what names an organization.
	org.ID = orgID
	return org, nil
}

// lock keeps two changes from the control plane apart. After a wait the change goes
// ahead without it, and unchangedSince still notices a save in between.
func lock(ctx context.Context, dir *os.File, deadline time.Time) error {
	for {
		err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("lock the organization: %w", err)
		}
		if time.Now().After(deadline) {
			log.Warn().Msg("The organization stays locked, changing it without the lock")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// replace gives the new file its owner and mode before it takes the old one's place,
// so the running workspace never meets one it cannot read.
func replace(dir *os.File, data []byte, old os.FileInfo) (err error) {
	// The directory's owner is the workspace's user, so a file that a mistake once
	// left to root goes back to that user. Root's own directory says nothing.
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if ok && owner.Uid == 0 {
		owner, ok = old.Sys().(*syscall.Stat_t)
	}
	if !ok {
		return errors.New("could not tell who owns the organization's file")
	}
	temp := metadataFile + ".tmp-" + rand.Text()
	f, err := openInDirectory(dir, temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		if err != nil {
			_ = unix.Unlinkat(int(dir.Fd()), temp, 0)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
		return err
	}
	if err = f.Chmod(old.Mode().Perm()); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	// The workspace may have saved since the read. Look last.
	if err = unchangedSince(dir, old); err != nil {
		return err
	}
	return unix.Renameat(int(dir.Fd()), temp, int(dir.Fd()), metadataFile)
}

func unchangedSince(dir *os.File, old os.FileInfo) error {
	f, err := openInDirectory(dir, metadataFile, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(old, now) || !now.ModTime().Equal(old.ModTime()) || now.Size() != old.Size() {
		return ErrChanged
	}
	return nil
}
