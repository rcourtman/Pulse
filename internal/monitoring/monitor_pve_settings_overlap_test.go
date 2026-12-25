package monitoring

import (
	"context"
	"fmt"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

// A settings edit is on disk before the poll's configuration has it, and the
// reload that follows reads the file. These tests put a poll's save in that gap.
func pollBesideSettingsEdit(t *testing.T, before []config.PVEInstance, edit func(*config.NodesConfig)) (*Monitor, *config.ConfigPersistence) {
	t.Helper()
	persistence := config.NewConfigPersistence(t.TempDir())
	require.NoError(t, persistence.SaveNodesConfig(before, nil, nil))
	loaded, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	m := &Monitor{
		config:      &config.Config{PVEInstances: loaded.PVEInstances},
		state:       models.NewState(),
		pveClients:  map[string]PVEClientInterface{},
		persistence: persistence,
	}
	edited, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	edit(edited)
	require.NoError(t, persistence.SaveNodesConfig(edited.PVEInstances, edited.PBSInstances, edited.PMGInstances))
	return m, persistence
}

func clusterForSettingsOverlap() []config.PVEInstance {
	return []config.PVEInstance{
		{
			Name: "a", Host: "https://127.0.0.1:1", IsCluster: true, ClusterName: "A", MonitorBackups: true, TokenValue: "old",
			ClusterEndpoints: []config.ClusterEndpoint{
				{NodeID: "node/a1", NodeName: "a1", Host: "https://127.0.0.1:1", IP: "127.0.0.9", GuestURL: "https://old.example"},
				{NodeID: "node/a2", NodeName: "a2", Host: "https://127.0.0.1:1", IP: "127.0.0.9"},
			},
		},
		{Name: "removed", Host: "https://127.0.0.1:2", MonitorBackups: true},
	}
}

func movedClusterEndpoints(m *Monitor) []config.ClusterEndpoint {
	moved := append([]config.ClusterEndpoint(nil), m.getInstanceConfig("a").ClusterEndpoints...)
	for i := range moved {
		moved[i].IP = "127.0.0.2"
	}
	return moved
}

func TestClusterRefreshKeepsSettingsSavedDuringThePoll(t *testing.T) {
	m, persistence := pollBesideSettingsEdit(t, clusterForSettingsOverlap(), func(c *config.NodesConfig) {
		c.PVEInstances = c.PVEInstances[:1]
		c.PVEInstances[0].TokenValue = "new"
		c.PVEInstances[0].MonitorBackups = false
		c.PVEInstances[0].ClusterEndpoints[0].GuestURL = ""
		c.PVEInstances[0].ClusterEndpoints[1].IPOverride = "127.0.0.7"
		c.PBSInstances = append(c.PBSInstances, config.PBSInstance{Name: "added", Host: "https://127.0.0.1:8007"})
	})

	m.refreshClusterEndpoints("a", m.getInstanceConfig("a"), "A", movedClusterEndpoints(m))

	saved, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, saved.PVEInstances, 1, "a removed connection came back")
	require.Len(t, saved.PBSInstances, 1, "an added connection was dropped")
	require.Equal(t, "new", saved.PVEInstances[0].TokenValue)
	require.False(t, saved.PVEInstances[0].MonitorBackups)
	require.Empty(t, saved.PVEInstances[0].ClusterEndpoints[0].GuestURL)
	require.Equal(t, "127.0.0.7", saved.PVEInstances[0].ClusterEndpoints[1].IPOverride)
	require.Equal(t, "127.0.0.2", saved.PVEInstances[0].ClusterEndpoints[0].IP, "the poll's own finding was not saved")
}

func TestClusterRefreshLeavesAConnectionMovedToAnotherAddress(t *testing.T) {
	m, persistence := pollBesideSettingsEdit(t, clusterForSettingsOverlap(), func(c *config.NodesConfig) {
		c.PVEInstances[0].Host = "https://127.0.0.3:8006"
		c.PVEInstances[0].IsCluster = false
		c.PVEInstances[0].ClusterName = ""
		c.PVEInstances[0].ClusterEndpoints = nil
	})

	m.refreshClusterEndpoints("a", m.getInstanceConfig("a"), "A", movedClusterEndpoints(m))

	saved, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	require.Equal(t, "https://127.0.0.3:8006", saved.PVEInstances[0].Host)
	require.False(t, saved.PVEInstances[0].IsCluster)
	require.Empty(t, saved.PVEInstances[0].ClusterEndpoints)
}

func TestPortFallbackKeepsSettingsSavedDuringThePoll(t *testing.T) {
	for _, tc := range []struct{ name, savedHost, wantHost string }{
		{"other settings edited", "https://pve.example:8006", "https://pve.example:443"},
		{"address edited", "https://pve-new.example:8006", "https://pve-new.example:8006"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, persistence := pollBesideSettingsEdit(t,
				[]config.PVEInstance{{Name: "pve1", Host: "https://pve.example:8006", TokenValue: "old", MonitorBackups: true}},
				func(c *config.NodesConfig) {
					c.PVEInstances[0].Host = tc.savedHost
					c.PVEInstances[0].TokenValue = "new"
				})
			original := newProxmoxClientFunc
			t.Cleanup(func() { newProxmoxClientFunc = original })
			newProxmoxClientFunc = func(context.Context, proxmox.ClientConfig) (PVEClientInterface, error) {
				return &mockPVEClientExtra{}, nil
			}

			_, _, err := m.retryPVEPortFallback(context.Background(), "pve1", m.getInstanceConfig("pve1"), nil,
				fmt.Errorf("dial tcp 192.0.2.1:8006: connect: connection refused"))
			require.NoError(t, err)

			saved, err := persistence.LoadNodesConfig()
			require.NoError(t, err)
			require.Equal(t, "new", saved.PVEInstances[0].TokenValue)
			require.Equal(t, tc.wantHost, saved.PVEInstances[0].Host)
		})
	}
}
