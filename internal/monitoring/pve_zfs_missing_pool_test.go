package monitoring

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

// Proxmox still lists a storage whose pool is not imported, as inactive, and
// leaves that pool out of the node's pool list.
func TestZFSStorageWithMissingPoolDoesNotTakeAnotherPool(t *testing.T) {
	replies := map[string]string{
		"/api2/json/storage":                  `[{"storage":"vmdata","type":"zfspool","pool":"tank/vmdata","content":"images,rootdir","digest":"d"}]`,
		"/api2/json/nodes/n1/storage":         `[{"storage":"vmdata","type":"zfspool","content":"images,rootdir","total":0,"used":0,"avail":0,"shared":0,"active":0,"enabled":1}]`,
		"/api2/json/nodes/n1/disks/zfs":       `[{"name":"rpool","size":1000,"alloc":400,"free":600,"frag":1,"dedup":1,"health":"DEGRADED"}]`,
		"/api2/json/nodes/n1/disks/zfs/rpool": `{"name":"rpool","state":"DEGRADED","errors":"No known data errors","leaf":0,"children":[{"name":"rpool","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","leaf":0,"children":[{"name":"mirror-0","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","leaf":0,"children":[{"name":"/dev/sda3","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","leaf":1},{"name":"/dev/sdb3","state":"FAULTED","read":3,"write":0,"cksum":0,"msg":"too many errors","leaf":1}]}]}]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply, ok := replies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":` + reply + `}`))
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "secret"})
	require.NoError(t, err)

	m := newPVEStorageClusterMonitor()
	m.alertManager = alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.alertManager.Stop)
	m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})

	storages := m.state.GetSnapshot().Storage
	require.Len(t, storages, 1)
	require.Equal(t, "tank/vmdata", storages[0].Pool)
	require.Nil(t, storages[0].ZFSPool, "rpool is not this storage's pool")
	require.Empty(t, m.alertManager.GetActiveAlerts())
}
