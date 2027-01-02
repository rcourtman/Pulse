package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/require"
)

// A failed poll writes the previous nodes back to state. What was known about
// a node must survive that, both within the offline grace and after it.
func TestUnreachableNodeKeepsItsLastKnownDetails(t *testing.T) {
	t.Parallel()
	for name, sightedAgo := range map[string]time.Duration{"within grace": 0, "offline": time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now := time.Now().UTC()
			enabled := true
			node := models.Node{
				ID: "pve-node1", Name: "node1", Instance: "pve", Status: "online", LastSeen: now.Add(-sightedAgo),
				Host: "https://192.0.2.10:8006", GuestURL: "https://pve.example.test",
				CPU: 0.25, CPUInfo: models.CPUInfo{Model: "Fixture CPU", Cores: 8, Sockets: 1},
				Disk:           models.Disk{Used: 250, Total: 1000, Free: 750, Usage: 25},
				PendingUpdates: 7, PendingUpdatesCheckedAt: now, PendingUpdatesStatus: "available", PendingUpdatesReason: "checked",
				TemperatureMonitoringEnabled: &enabled,
			}
			state := models.NewState()
			state.UpdateNodesForInstance("pve", []models.Node{node})
			adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
			adapter.PopulateFromSnapshot(state.GetSnapshot())
			m := &Monitor{
				config: &config.Config{PVEInstances: []config.PVEInstance{{Name: "pve", Host: node.Host}}},
				state:  state, resourceStore: adapter,
				nodeLastOnline: map[string]time.Time{node.ID: now.Add(-sightedAgo)},
			}

			m.markPVEInstanceNodesUnreachable("pve")

			nodes := state.GetSnapshot().Nodes
			require.Len(t, nodes, 1)
			got := nodes[0]
			wantStatus, wantCPU := "online", 0.25
			if sightedAgo > 0 {
				wantStatus, wantCPU = "offline", 0
			}
			require.Equal(t, wantStatus, got.Status)
			require.InDelta(t, wantCPU, got.CPU, 1e-9)
			require.Equal(t, node.Disk, got.Disk)
			require.Equal(t, node.CPUInfo, got.CPUInfo)
			require.Equal(t, node.GuestURL, got.GuestURL)
			require.Equal(t, node.PendingUpdates, got.PendingUpdates)
			require.True(t, node.PendingUpdatesCheckedAt.Equal(got.PendingUpdatesCheckedAt))
			require.Equal(t, node.PendingUpdatesStatus, got.PendingUpdatesStatus)
			require.Equal(t, node.PendingUpdatesReason, got.PendingUpdatesReason)
			require.Equal(t, node.TemperatureMonitoringEnabled, got.TemperatureMonitoringEnabled)
		})
	}
}
