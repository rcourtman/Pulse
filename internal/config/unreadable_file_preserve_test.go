package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// storageFaultFS fails chosen operations, standing in for a bad disk.
type storageFaultFS struct {
	defaultFileSystem
	readErr     error // returned by every ReadFile
	setAsideErr error // returned when a file is moved to *.corrupt-*
}

func (f storageFaultFS) ReadFile(name string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.defaultFileSystem.ReadFile(name)
}

func (f storageFaultFS) Rename(oldpath, newpath string) error {
	if f.setAsideErr != nil && strings.Contains(newpath, ".corrupt-") {
		return f.setAsideErr
	}
	return f.defaultFileSystem.Rename(oldpath, newpath)
}

// Monitoring saves guest names on its own, seconds after startup. A metadata
// file that could not be read must survive that first save: it may still hold
// every note, link and tag the operator typed in.
func TestMetadataStoresKeepFileTheyCouldNotRead(t *testing.T) {
	t.Parallel()

	stores := []struct {
		name     string
		fileName string
		// open loads the store and write makes the change that saves it.
		write func(t *testing.T, dir string, fs FileSystem) error
		saved func(dir string) bool
	}{
		{
			name:     "guest names from monitoring",
			fileName: "guest_metadata.json",
			write: func(t *testing.T, dir string, fs FileSystem) error {
				store := NewGuestMetadataStore(dir, fs)
				require.NoError(t, store.RememberIdentity("pve1:node1:100", "web", "qemu"))
				return store.Close(5 * time.Second)
			},
			saved: func(dir string) bool {
				return NewGuestMetadataStore(dir, nil).Get("pve1:node1:100") != nil
			},
		},
		{
			name:     "guest edit",
			fileName: "guest_metadata.json",
			write: func(_ *testing.T, dir string, fs FileSystem) error {
				return NewGuestMetadataStore(dir, fs).Set("pve1:node1:100", &GuestMetadata{CustomURL: "https://web"})
			},
			saved: func(dir string) bool {
				return NewGuestMetadataStore(dir, nil).Get("pve1:node1:100") != nil
			},
		},
		{
			name:     "docker edit",
			fileName: "docker_metadata.json",
			write: func(_ *testing.T, dir string, fs FileSystem) error {
				return NewDockerMetadataStore(dir, fs).Set("host1:container:abc", &DockerMetadata{CustomURL: "https://web"})
			},
			saved: func(dir string) bool {
				return NewDockerMetadataStore(dir, nil).Get("host1:container:abc") != nil
			},
		},
	}
	faults := []struct {
		name     string
		original string
		fs       FileSystem
		refused  bool
	}{
		{name: "cut short", original: `{"pve1:node1:200":{"notes":["do not reboot"]},"pve1:no`, fs: defaultFileSystem{}},
		{name: "read error", original: `{"pve1:node1:200":{"notes":["do not reboot"]}}`, fs: storageFaultFS{readErr: errors.New("input/output error")}},
		{name: "cannot be set aside", original: `{"pve1:node1:200":{"notes":["do not reboot"]},"pve1:no`, fs: storageFaultFS{setAsideErr: errors.New("read-only file system")}, refused: true},
	}

	for _, store := range stores {
		for _, fault := range faults {
			t.Run(store.name+"/"+fault.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				path := filepath.Join(dir, store.fileName)
				require.NoError(t, os.WriteFile(path, []byte(fault.original), 0o600))

				err := store.write(t, dir, fault.fs)
				if fault.refused {
					require.Error(t, err)
					kept, readErr := os.ReadFile(path)
					require.NoError(t, readErr)
					require.Equal(t, fault.original, string(kept))
					return
				}
				require.NoError(t, err)
				copies := readPreservedCopies(t, path)
				require.Len(t, copies, 1)
				require.Equal(t, fault.original, string(copies[0]))
				require.True(t, store.saved(dir), "the change that triggered the save must be stored")
			})
		}
	}
}

// Importing a backup replaces guest notes, so a backup written while the notes
// were unreadable would erase them on the machine it is restored to.
func TestExportRefusesWhenGuestMetadataIsUnreadable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "guest_metadata.json"), []byte(`{"cut`), 0o600))

	_, err := NewConfigPersistence(dir).ExportConfig("passphrase-for-test")
	require.ErrorContains(t, err, "guest metadata")
}

// With the wrong key every encrypted history looks like garbage. Saving new
// entries must leave the old history for the original key to read.
func TestHistoryUnderAnotherKeySurvivesTheNextSave(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		path func(*ConfigPersistence) string
		save func(*ConfigPersistence) error
	}{
		{
			name: "patrol runs",
			path: func(c *ConfigPersistence) string { return c.aiPatrolRunsFile },
			save: func(c *ConfigPersistence) error {
				return c.SavePatrolRunHistory([]PatrolRunRecord{{ID: "new-run"}})
			},
		},
		{
			name: "AI usage",
			path: func(c *ConfigPersistence) string { return c.aiUsageHistoryFile },
			save: func(c *ConfigPersistence) error {
				if _, err := c.LoadAIUsageHistory(); err != nil {
					return err
				}
				return c.SaveAIUsageHistory([]AIUsageEventRecord{{Provider: "new"}})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, ".encryption.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="), 0o600))
			other := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(other, ".encryption.key"), []byte("AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="), 0o600))
			otherKey, err := crypto.NewCryptoManagerAt(other)
			require.NoError(t, err)
			original, err := otherKey.Encrypt([]byte(`{"version":1,"runs":[{"id":"old-run"}],"events":[{"provider":"old"}]}`))
			require.NoError(t, err)

			cp := NewConfigPersistence(dir)
			require.NoError(t, os.WriteFile(tc.path(cp), original, 0o600))

			// A preview must not move the operator's file.
			_, err = cp.LoadPatrolRunHistoryReadOnly()
			require.NoError(t, err)
			_, err = cp.LoadAIUsageHistoryReadOnly()
			require.NoError(t, err)
			assert.Empty(t, readPreservedCopies(t, tc.path(cp)))

			require.NoError(t, tc.save(cp))
			copies := readPreservedCopies(t, tc.path(cp))
			require.Len(t, copies, 1)
			require.Equal(t, original, copies[0])
		})
	}
}
