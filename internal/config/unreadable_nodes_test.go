package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Pulse starts with an empty list when nodes.enc belongs to another user. Adding
// one connection then replaced the file, and every saved connection was lost.
func TestUnreadableConnectionsAreNotReplaced(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, NewConfigPersistence(dir).SaveNodesConfig([]PVEInstance{{Name: "lab", Host: "https://lab.invalid:8006"}}, nil, nil))

	persistence := NewConfigPersistence(dir)
	fs := &unreadableFS{broken: true}
	persistence.SetFileSystem(fs)
	added := []PVEInstance{{Name: "new", Host: "https://new.invalid:8006"}}
	require.Error(t, persistence.SaveNodesConfig(added, nil, nil))
	require.Error(t, persistence.SaveNodesConfigAllowEmpty(nil, nil, nil))

	fs.broken = false
	saved, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, saved.PVEInstances, 1)
	require.Equal(t, "lab", saved.PVEInstances[0].Name)
	require.NoError(t, persistence.SaveNodesConfig(added, nil, nil))
}
