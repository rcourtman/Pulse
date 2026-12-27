package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClient_GetZFSPoolsWithDetails_MergesDetailWhenAvailable(t *testing.T) {
	t.Parallel()
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Fatalf("expected Authorization header to be set")
		}

		switch r.URL.Path {
		case "/api2/json/nodes/pve1/disks/zfs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []ZFSPoolStatus{
					{Name: "rpool", Health: "ONLINE", Size: 100, Alloc: 60, Free: 40, Frag: 1, Dedup: 1.0},
					{Name: "data", Health: "DEGRADED", Size: 200, Alloc: 150, Free: 50, Frag: 10, Dedup: 1.2},
				},
			})
			return
		case "/api2/json/nodes/pve1/disks/zfs/rpool":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": ZFSPoolDetail{
					Name:   "rpool",
					State:  "ONLINE",
					Status: "ok",
					Scan:   "none requested",
					Errors: "No known data errors",
					Children: []ZFSPoolDevice{
						{
							Name:  "mirror-0",
							State: "DEGRADED",
							Leaf:  0,
							Children: []ZFSPoolDevice{
								{Name: "sda", State: "ONLINE", Leaf: 1, Read: 1},
								{Name: "sdb", State: "ONLINE", Leaf: 1},
							},
						},
					},
				},
			})
			return
		case "/api2/json/nodes/pve1/disks/zfs/data":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
			return
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!pulse-token",
		TokenValue: "secret",
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	pools, err := client.GetZFSPoolsWithDetails(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetZFSPoolsWithDetails: %v", err)
	}
	if len(pools) != 2 {
		t.Fatalf("expected 2 pools, got %d", len(pools))
	}

	var rpool ZFSPoolInfo
	var dataPool ZFSPoolInfo
	for _, p := range pools {
		switch p.Name {
		case "rpool":
			rpool = p
		case "data":
			dataPool = p
		}
	}

	if rpool.State != "ONLINE" || rpool.Status != "ok" || rpool.Errors == "" || len(rpool.Devices) == 0 {
		t.Fatalf("expected details to be applied to rpool, got: %+v", rpool)
	}
	if dataPool.State != "" || dataPool.Status != "" || dataPool.Errors != "" || len(dataPool.Devices) != 0 {
		t.Fatalf("expected data pool to fall back to list-only info, got: %+v", dataPool)
	}
}

// zfsPoolFromAPI reads one pool whose detail response is the given JSON, which
// the tests below take from Proxmox's own parser (PVE/API2/Disks/ZFS.pm).
func zfsPoolFromAPI(t *testing.T, detail string) *ZFSPool {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/nodes/pve1/disks/zfs" {
			_, _ = w.Write([]byte(`{"data":[{"name":"tank","health":"ONLINE","size":100,"alloc":60,"free":40,"frag":1,"dedup":1}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":` + detail + `}`))
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "root@pam!pulse-token", TokenValue: "secret", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	pools, err := client.GetZFSPoolsWithDetails(context.Background(), "pve1")
	if err != nil || len(pools) != 1 {
		t.Fatalf("GetZFSPoolsWithDetails = %+v, %v", pools, err)
	}
	return pools[0].ConvertToModelZFSPool()
}

// "zpool status" prints 1229 errors as "1.20K", which Proxmox sends as 1.2.
func TestZFSPoolDetailsSurviveShortenedErrorCounts(t *testing.T) {
	t.Parallel()
	pool := zfsPoolFromAPI(t, `{"name":"tank","state":"ONLINE","leaf":0,"scan":"none requested","errors":"No known data errors","children":[
		{"name":"tank","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","leaf":0,"children":[
			{"name":"/dev/sda1","state":"ONLINE","read":12,"write":0,"cksum":1.2,"msg":"","leaf":1}]}]}`)
	if len(pool.Devices) != 1 || pool.Devices[0].Name != "/dev/sda1" {
		t.Fatalf("devices = %+v, want the disk with errors", pool.Devices)
	}
	if pool.ReadErrors != 12 || pool.ChecksumErrors != 1228 {
		t.Fatalf("errors = %d read, %d checksum, want 12 and 1228", pool.ReadErrors, pool.ChecksumErrors)
	}
}

// Proxmox lists each kind of extra disk under a heading that has no state.
func TestZFSPoolSectionHeadingsAreNotFailedDevices(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"dedup", "special", "logs", "cache", "spares"} {
		pool := zfsPoolFromAPI(t, `{"name":"tank","state":"ONLINE","leaf":0,"errors":"No known data errors","children":[
			{"name":"tank","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","leaf":0,"children":[
				{"name":"/dev/sda1","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","leaf":1}]},
			{"name":"`+section+`","msg":"","leaf":0,"children":[
				{"name":"/dev/sde1","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":"","leaf":1}]}]}`)
		if len(pool.Devices) != 0 {
			t.Errorf("healthy pool with a %s section lists %+v as a problem", section, pool.Devices)
		}
	}
}
