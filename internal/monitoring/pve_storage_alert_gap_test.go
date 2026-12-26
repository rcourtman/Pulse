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
