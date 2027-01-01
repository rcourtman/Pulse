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
	if f.setAsideErr != nil && strings.Contains(newpath, ".corrupt") {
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

// The server keeps running when a settings file cannot be loaded, showing none
// of what it holds. Entering one thing again must not destroy the rest.
func TestSavingOverSettingsThatCouldNotBeRead(t *testing.T) {
	t.Parallel()
	for _, store := range savedStores() {
		if store.keepsGoing || store.name == "api token" || store.name == "organization" || store.name == "AI" {
			continue // these load what is saved before they write
		}
		t.Run(store.name, func(t *testing.T) {
			t.Parallel()
			saved := func(t *testing.T) (dir, path string, content []byte) {
				dir = t.TempDir()
				require.NoError(t, store.save(NewConfigPersistence(dir), store.base()))
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				for _, entry := range entries {
					if !entry.IsDir() && entry.Name() != ".encryption.key" {
						path = filepath.Join(dir, entry.Name())
					}
				}
				content, err = os.ReadFile(path)
				require.NoError(t, err)
				return dir, path, content
			}

			t.Run("no access", func(t *testing.T) {
				dir, path, content := saved(t)
				c := NewConfigPersistence(dir)
				c.SetFileSystem(storageFaultFS{readErr: os.ErrPermission})
				require.ErrorIs(t, store.save(c, store.base()), os.ErrPermission)
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, content, after)
			})

			t.Run("damaged", func(t *testing.T) {
				dir, path, content := saved(t)
				damaged := content[:len(content)/2]
				require.NoError(t, os.WriteFile(path, damaged, 0o600))
				require.NoError(t, store.save(NewConfigPersistence(dir), store.base()))
				_, err := store.load(NewConfigPersistence(dir))
				require.NoError(t, err)
				kept, err := filepath.Glob(path + ".corrupt-*")
				require.NoError(t, err)
				require.Len(t, kept, 1)
				after, err := os.ReadFile(kept[0])
				require.NoError(t, err)
				assert.Equal(t, damaged, after)
			})
		})
	}
}

// Nodes that neither the key nor a backup can read are set aside and Pulse
// starts empty. If they cannot be set aside, nothing may be written over them.
func TestUnreadableNodesAreNotReplacedWhenTheyCannotBeSetAside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.enc")
	sealed := []byte("sealed with a key that is gone")
	c := NewConfigPersistence(dir)
	require.NoError(t, os.WriteFile(path, sealed, 0o600))
	c.SetFileSystem(storageFaultFS{setAsideErr: errors.New("read-only file system")})

	_, err := c.LoadNodesConfig()
	require.Error(t, err)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, sealed, after)
}

// Each save of the connections keeps the previous file. Only the oldest of
// those copies may go, and nothing the operator named similarly.
func TestNodesBackupsKeepTheNewest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c := NewConfigPersistence(dir)
	nodes := func(name string) []PVEInstance {
		return []PVEInstance{{Name: name, Host: "https://" + name + ".test:8006"}}
	}
	require.NoError(t, c.SaveNodesConfig(nodes("first"), nil, nil))
	first, err := os.ReadFile(filepath.Join(dir, "nodes.enc"))
	require.NoError(t, err)

	start := time.Now().Add(-24 * time.Hour)
	for day := 1; day <= 12; day++ {
		// Names run against the dates, so order comes from the time of the copy.
		path := filepath.Join(dir, "nodes.enc.backup-200001"+[]string{"", "12", "11", "10", "09", "08", "07", "06", "05", "04", "03", "02", "01"}[day]+"-000000")
		require.NoError(t, os.WriteFile(path, []byte{byte(day)}, 0o600))
		at := start.Add(time.Duration(day) * time.Minute)
		require.NoError(t, os.Chtimes(path, at, at))
	}
	own := filepath.Join(dir, "nodes.enc.before-upgrade")
	require.NoError(t, os.WriteFile(own, []byte("mine"), 0o600))

	require.NoError(t, c.SaveNodesConfig(nodes("second"), nil, nil))

	latest, err := os.ReadFile(filepath.Join(dir, "nodes.enc.backup"))
	require.NoError(t, err)
	assert.Equal(t, first, latest)
	assert.FileExists(t, own)
	copies, err := filepath.Glob(filepath.Join(dir, "nodes.enc.backup-*"))
	require.NoError(t, err)
	require.Len(t, copies, 10)
	kept := map[string]bool{}
	for _, path := range copies {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		kept[string(data)] = true
	}
	assert.True(t, kept[string(first)], "the copy made by this save is gone")
	for day := 4; day <= 12; day++ {
		assert.True(t, kept[string([]byte{byte(day)})], "copy %d is gone while older ones remain", day)
	}
}

// Saving settings rewrites .env, which may hold the login. Its other lines stay
// and it must not stay readable to other users.
func TestSavingSettingsKeepsEnvSecretsPrivate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(path, []byte("PULSE_AUTH_PASS='hash'\nAUTO_UPDATE_ENABLED=false\n"), 0o600))
	require.NoError(t, os.Chmod(path, 0o644))

	settings := DefaultSystemSettings()
	settings.AutoUpdateEnabled = true
	require.NoError(t, NewConfigPersistence(dir).SaveSystemSettings(*settings))

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "PULSE_AUTH_PASS='hash'\nAUTO_UPDATE_ENABLED=true\n", string(content))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
