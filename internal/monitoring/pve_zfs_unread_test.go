package monitoring

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

type zfsReadClient struct {
	*fakeStorageClient
	pools []proxmox.ZFSPoolInfo
	err   error
}

func (c *zfsReadClient) GetZFSPoolsWithDetails(context.Context, string) ([]proxmox.ZFSPoolInfo, error) {
	return c.pools, c.err
}

func TestUnreadZFSPoolsKeepTheirAlerts(t *testing.T) {
	m := newPVEStorageClusterMonitor()
	m.alertManager = alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.alertManager.Stop)
	tank := proxmox.Storage{Storage: "tank", Type: "zfspool", Pool: "tank", Total: 100, Used: 40, Available: 60, Enabled: 1, Active: 1}
	client := &zfsReadClient{fakeStorageClient: &fakeStorageClient{
		allStorage: []proxmox.Storage{tank}, storageByNode: map[string][]proxmox.Storage{"n1": {tank}}}}
	poll := func(pools []proxmox.ZFSPoolInfo, err error) []string {
		client.pools, client.err = pools, err
		m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})
		var types []string
		for _, alert := range m.alertManager.GetActiveAlerts() {
			types = append(types, alert.Type)
		}
		slices.Sort(types)
		return types
	}

	degraded := []proxmox.ZFSPoolInfo{{Name: "tank", Health: "DEGRADED", State: "DEGRADED", Scan: "none requested",
		Devices: []proxmox.ZFSPoolDevice{{Name: "sda", State: "FAULTED", Leaf: 1, Read: 3}}}}
	all := []string{"zfs-device", "zfs-pool-errors", "zfs-pool-state"}
	require.Equal(t, all, poll(degraded, nil))
	require.Equal(t, all, poll(nil, errors.New("500 timeout")), "the pools could not be listed")
	require.Equal(t, all, poll([]proxmox.ZFSPoolInfo{{Name: "tank", Health: "DEGRADED"}}, nil), "the pool's details could not be read")
	require.Empty(t, poll([]proxmox.ZFSPoolInfo{{Name: "tank", Health: "ONLINE", State: "ONLINE", Scan: "none requested"}}, nil))

	require.Equal(t, all, poll(degraded, nil))
	require.Empty(t, poll(nil, nil), "the pool is gone")

	damaged := []proxmox.ZFSPoolInfo{{Name: "tank", Health: "ONLINE", State: "ONLINE", Errors: "1 data error"}}
	require.Equal(t, []string{"zfs-pool-errors"}, poll(damaged, nil))
	require.Equal(t, all, poll(degraded, nil))
	require.Equal(t, []string{"zfs-pool-errors"}, poll([]proxmox.ZFSPoolInfo{{Name: "tank", Health: "ONLINE", State: "ONLINE"}}, nil))
	require.Empty(t, poll(nil, nil), "removing the pool retires damage too")
}
