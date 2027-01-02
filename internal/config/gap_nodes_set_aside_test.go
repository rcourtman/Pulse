package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// When an unreadable nodes.enc cannot be set aside, it is still the only copy
// of the connections. Pulse may start without them, but must not write an
// empty list or an older backup over the file.
func TestGapUnreadableNodesFileIsNotOverwrittenWhenItCannotBeSetAside(t *testing.T) {
	for name, withBackup := range map[string]bool{"no backup": false, "older backup": true} {
		t.Run(name, func(t *testing.T) {
			dir := newGapDir(t)
			nodes := gapNodes()
			require.NoError(t, saveGapNodes(openGapPersistence(t, dir), nodes))
			unreadable := readGapFile(t, dir, "nodes.enc")

			replaceGapKey(t, dir)
			cp := openGapPersistence(t, dir)
			if withBackup {
				// Without its port the address is completed on load, which
				// normally saves the list again.
				older, err := json.Marshal(NodesConfig{PVEInstances: []PVEInstance{{Name: "older", Host: "https://older.lan", MonitorBackups: true}}})
				require.NoError(t, err)
				older, err = cp.crypto.Encrypt(older)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "nodes.enc.backup"), older, 0o600))
			}
			cp.SetFileSystem(gapFailRenameFS{defaultFileSystem{}, func(_, newPath string) bool {
				return strings.Contains(newPath, ".corrupted-")
			}})

			loaded, err := cp.LoadNodesConfig()
			require.NoError(t, err)
			if withBackup {
				require.Len(t, loaded.PVEInstances, 1)
				assert.Equal(t, "older", loaded.PVEInstances[0].Name)
			} else {
				assert.Empty(t, loaded.PVEInstances)
			}
			assert.Equal(t, unreadable, readGapFile(t, dir, "nodes.enc"))
		})
	}
}
