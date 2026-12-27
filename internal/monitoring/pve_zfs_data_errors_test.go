package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

type zfsAPIClient struct {
	*fakeStorageClient
	api *proxmox.Client
}

func (c *zfsAPIClient) GetZFSPoolsWithDetails(ctx context.Context, node string) ([]proxmox.ZFSPoolInfo, error) {
	return c.api.GetZFSPoolsWithDetails(ctx, node)
}

// ZFS keeps a pool with damaged files ONLINE, and the device counters start
// again at 0 after a reboot. Only the "errors:" line still tells.
func TestZFSPoolWithDamagedFilesRaisesAnAlert(t *testing.T) {
	const damaged = `"8 data errors, use '-v' for a list"`
	errorsLine, detailFails := damaged, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/nodes/n1/disks/zfs":
			_, _ = w.Write([]byte(`{"data":[{"name":"tank","size":1000,"alloc":400,"free":600,"frag":1,"dedup":1,"health":"ONLINE"}]}`))
		case "/api2/json/nodes/n1/disks/zfs/tank":
			if detailFails {
				http.Error(w, "timeout", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"name":"tank","state":"ONLINE","status":"One or more devices has experienced an error resulting in data corruption.  Applications may be affected.","action":"Restore the file in question if possible.","scan":"scrub repaired 0B in 00:10:00 with 0 errors on Sun Dec 13 00:34:01 2026","errors":` + errorsLine + `,"leaf":0,"children":[{"name":"tank","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","lvl":1,"leaf":0,"children":[{"name":"/dev/sda1","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","lvl":2,"leaf":1}]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	api, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "secret"})
	require.NoError(t, err)

	m := newPVEStorageClusterMonitor()
	m.alertManager = alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.alertManager.Stop)
	tank := proxmox.Storage{Storage: "tank", Type: "zfspool", Pool: "tank", Total: 1000, Used: 400, Available: 600, Enabled: 1, Active: 1}
	client := &zfsAPIClient{api: api, fakeStorageClient: &fakeStorageClient{
		allStorage: []proxmox.Storage{tank}, storageByNode: map[string][]proxmox.Storage{"n1": {tank}}}}
	poll := func() []alerts.Alert {
		m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})
		return m.alertManager.GetActiveAlerts()
	}

	active := poll()
	require.Len(t, active, 1)
	require.Equal(t, "zfs-pool-errors", active[0].Type)
	require.Equal(t, alerts.AlertLevelCritical, active[0].Level)
	require.Contains(t, active[0].Message, "8 data errors")

	detailFails = true
	require.Len(t, poll(), 1, "an unread pool has not recovered")

	detailFails, errorsLine = false, `"No known data errors"`
	require.Empty(t, poll())
}
