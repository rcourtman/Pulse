package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveStorageHTTPClient reads storage and ZFS pools through the real client.
type pveStorageHTTPClient struct {
	*fakeStorageClient
	api *proxmox.Client
}

func (c *pveStorageHTTPClient) GetStorage(ctx context.Context, node string) ([]proxmox.Storage, error) {
	return c.api.GetStorage(ctx, node)
}

func (c *pveStorageHTTPClient) GetAllStorage(ctx context.Context) ([]proxmox.Storage, error) {
	return c.api.GetAllStorage(ctx)
}

func (c *pveStorageHTTPClient) GetZFSPoolsWithDetails(ctx context.Context, node string) ([]proxmox.ZFSPoolInfo, error) {
	return c.api.GetZFSPoolsWithDetails(ctx, node)
}

func newPVEStorageHTTPClient(t *testing.T, bodies map[string]string) *pveStorageHTTPClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":%s}`, body)
	}))
	t.Cleanup(server.Close)
	api, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return &pveStorageHTTPClient{fakeStorageClient: &fakeStorageClient{}, api: api}
}

// PVE's "zfs" type is ZFS over iSCSI: its pool is on the iSCSI server. "esxi"
// reads an ESXi host. Neither is on a pool of the Proxmox node.
func TestPVERemoteStorageDoesNotTakeTheNodesZFSPool(t *testing.T) {
	client := newPVEStorageHTTPClient(t, map[string]string{
		"/api2/json/storage": `[
			{"storage":"local-zfs","type":"zfspool","pool":"rpool/data","content":"images,rootdir","sparse":1,"digest":"d"},
			{"storage":"san","type":"zfs","pool":"rpool","portal":"192.0.2.10","target":"iqn.2010-01.org.example:san","iscsiprovider":"LIO","blocksize":"4k","content":"images","shared":1,"digest":"d"},
			{"storage":"vmware","type":"esxi","server":"192.0.2.20","username":"root","content":"import","digest":"d"}]`,
		"/api2/json/nodes/n1/storage": `[
			{"storage":"local-zfs","type":"zfspool","content":"images,rootdir","total":1000,"used":400,"avail":600,"used_fraction":0.4,"shared":0,"active":1,"enabled":1},
			{"storage":"san","type":"zfs","content":"images","total":5000,"used":1000,"avail":4000,"used_fraction":0.2,"shared":1,"active":1,"enabled":1},
			{"storage":"vmware","type":"esxi","content":"import","total":0,"used":0,"avail":0,"shared":0,"active":1,"enabled":1}]`,
		"/api2/json/nodes/n1/disks/zfs":       `[{"name":"rpool","size":1000,"alloc":400,"free":600,"frag":1,"dedup":1,"health":"DEGRADED"}]`,
		"/api2/json/nodes/n1/disks/zfs/rpool": `{"name":"rpool","state":"DEGRADED","errors":"No known data errors","children":[{"name":"rpool","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","leaf":0,"children":[]}]}`,
	})
	m := &Monitor{state: models.NewState(), config: &config.Config{PVEInstances: []config.PVEInstance{{Name: "conn"}}}}
	m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})

	rows := pveStorageByID(m)
	if pool := rows["conn-n1-local-zfs"].ZFSPool; pool == nil || pool.State != "DEGRADED" {
		t.Fatalf("control: local-zfs lost its own pool: %+v", rows)
	}
	for _, id := range []string{"conn-cluster-san", "conn-n1-vmware"} {
		row, ok := rows[id]
		if !ok || row.Status != "available" {
			t.Fatalf("%s not read: %+v", id, rows)
		}
		if row.ZFSPool != nil {
			t.Errorf("%s (type %s) shows the node's pool %s as %s", id, row.Type, row.ZFSPool.Name, row.ZFSPool.State)
		}
	}
}

// A node lists every storage of the datacenter, also those assigned to other
// nodes: enabled 0, active 0 and no capacity.
func TestPVENodeDiskFallbackSkipsStorageOfOtherNodes(t *testing.T) {
	client := newPVEStorageHTTPClient(t, map[string]string{
		"/api2/json/storage": `[
			{"storage":"local","type":"dir","path":"/var/lib/vz","content":"iso,vztmpl,backup","digest":"d"},
			{"storage":"local-zfs","type":"zfspool","pool":"rpool/data","content":"images,rootdir","nodes":"n1","digest":"d"}]`,
		"/api2/json/nodes/n2/storage": `[
			{"storage":"local","type":"dir","content":"iso,vztmpl,backup","total":1000,"used":400,"avail":600,"used_fraction":0.4,"shared":0,"active":1,"enabled":1},
			{"storage":"local-zfs","type":"zfspool","content":"images,rootdir","total":0,"used":0,"avail":0,"shared":0,"active":0,"enabled":0}]`,
	})
	m := &Monitor{state: models.NewState()}
	fallback := m.startStorageFallback(t.Context(), "conn", &config.PVEInstance{Name: "conn", MonitorStorage: true},
		client, []proxmox.Node{{Node: "n2", Status: "online"}}, map[string]string{"n2": "online"})
	disk := m.awaitStorageFallback("conn", fallback, 5*time.Second)["n2"]
	if disk.Total != 1000 || disk.Used != 400 || disk.Free != 600 {
		t.Fatalf("node disk = %+v, want the reading of local", disk)
	}
}

// PVE's "avail" leaves out the blocks ext4 holds back for root, 5% by default,
// so it is less than total minus used on a standard install.
func TestPVEStorageFreeSpaceIsWhatProxmoxCallsAvailable(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	client := newPVEStorageHTTPClient(t, map[string]string{
		"/api2/json/storage":          `[{"storage":"local","type":"dir","path":"/var/lib/vz","content":"iso,vztmpl,backup","digest":"d"}]`,
		"/api2/json/nodes/n1/storage": `[{"storage":"local","type":"dir","content":"iso,vztmpl,backup","total":1000,"used":900,"avail":50,"used_fraction":0.9,"shared":0,"active":1,"enabled":1}]`,
	})
	m := &Monitor{state: models.NewState(), config: &config.Config{PVEInstances: []config.PVEInstance{{Name: "conn"}}}}
	m.pollStorageWithNodes(t.Context(), "conn", client, []proxmox.Node{{Node: "n1", Status: "online"}})

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(m.state.GetSnapshot())
	for _, resource := range registry.List() {
		if resource.Type != unifiedresources.ResourceTypeStorage {
			continue
		}
		disk := monitorMetricInput(resource.Metrics.Disk)
		if disk == nil || disk.Free == nil || *disk.Free != 50 {
			t.Fatalf("free space = %+v, want the 50 bytes Proxmox reports", disk)
		}
		return
	}
	t.Fatal("storage was not published")
}
