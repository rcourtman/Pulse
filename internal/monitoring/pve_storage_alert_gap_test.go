package monitoring

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

type partialStorageClient struct{ *fakeStorageClient }

func (partialStorageClient) GetStorage(context.Context, string) ([]proxmox.Storage, error) {
	return nil, context.DeadlineExceeded
}

func (c partialStorageClient) GetStorageStatus(_ context.Context, node, name string) (proxmox.Storage, error) {
	if name == "local" {
		return c.storageByNode[node][0], nil
	}
	return proxmox.Storage{}, context.DeadlineExceeded
}

func TestPVEStorageTimeoutInterruptsOnlyUnreadAlertConfirmation(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	synctest.Test(t, func(t *testing.T) {
		m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
		m.config.PVEInstances[0].DisableCeph = true
		m.alertManager = alerts.NewManagerWithDataDir(t.TempDir())
		defer m.alertManager.Stop()
		m.alertManager.UpdateConfig(alerts.AlertConfig{
			Enabled: true, ActivationState: alerts.ActivationActive,
			StorageDefault:       alerts.HysteresisThreshold{Trigger: 80, Clear: 70},
			MetricTimeThresholds: map[string]map[string]int{"all": {"usage": 60}},
		})
		nodes := []proxmox.Node{{Node: "n1", Status: "online"}}
		for i := range client.storageByNode["n1"] {
			s := &client.storageByNode["n1"][i]
			s.Total, s.Used, s.Available = 1000, 950, 50
		}
		poll := func(c PVEClientInterface, want ...string) {
			t.Helper()
			m.pollStorageWithNodes(t.Context(), "conn", c, nodes)
			var got []string
			for _, a := range m.alertManager.GetActiveAlerts() {
				got = append(got, a.ResourceID)
			}
			t.Log(time.Now(), got)
			require.ElementsMatch(t, want, got)
			time.Sleep(61 * time.Second)
		}
		const local, nas = "conn-n1-local", "homelab-cluster-nas"
		poll(client)
		first := pveStorageByID(m)[nas]
		poll(partialStorageClient{client}, local)
		require.Equal(t, first, pveStorageByID(m)[nas])
		poll(client, local) // First real reading after the gap starts a new run.
		poll(client, local, nas)
		poll(partialStorageClient{client}, local, nas) // Not a recovery either.
		client.storageByNode["n1"][1].Used, client.storageByNode["n1"][1].Available = 200, 800
		poll(client, local)
	})
}

// The datacenter still lists the NAS. A successful list of other storage
// must neither arm a cold outage nor count towards recovery of a real one.
func TestPVESharedStorageNeedsItsOwnConnectivityReading(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	synctest.Test(t, func(t *testing.T) {
		m, client := newPVEStorageClusterMonitor(), pveStorageClusterClient()
		m.config.PVEInstances[0].DisableCeph = true
		m.alertManager = alerts.NewManagerWithDataDir(t.TempDir())
		defer m.alertManager.Stop()
		m.alertManager.UpdateConfig(alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationActive})
		nodes := []proxmox.Node{{Node: "n1", Status: "online"}, {Node: "n2", Status: "online"}}
		const id = "homelab-cluster-nas"
		local, up := client.storageByNode["n1"][0], client.storageByNode["n1"][1]
		down := proxmox.Storage{Storage: "nas", Type: "nfs", Enabled: 1}
		client.allStorage[1].Content = "backup"
		poll := func(n1, n2 []proxmox.Storage, outage bool) {
			t.Helper()
			client.storageByNode["n1"], client.storageByNode["n2"] = n1, n2
			m.pollStorageWithNodes(t.Context(), "conn", client, nodes)
			active := m.alertManager.GetActiveAlerts()
			if outage {
				require.Len(t, active, 1)
				require.Equal(t, id, active[0].ResourceID)
				require.Equal(t, "offline", active[0].Type)
			} else {
				require.Empty(t, active)
			}
			time.Sleep(61 * time.Second)
		}
		missing, inactive, live := []proxmox.Storage{local}, []proxmox.Storage{local, down}, []proxmox.Storage{local, up}
		poll(missing, missing, false)
		row := pveStorageByID(m)[id]
		require.Equal(t, "backup", row.Content)
		require.Equal(t, "unknown", row.Status)
		require.False(t, row.Active)
		require.True(t, row.LastSeen.IsZero())
		poll(inactive, inactive, false)
		poll(inactive, inactive, false) // Never observed active.
		poll(live, inactive, false)
		poll(inactive, inactive, false)
		poll(inactive, inactive, true)
		poll(missing, missing, true)
		poll(missing, missing, true)
		poll(live, missing, true)
		poll(missing, missing, true) // Break the recovery run.
		poll(missing, live, true)
		poll(live, missing, false) // Consecutive successes can come from different nodes.
	})
}
