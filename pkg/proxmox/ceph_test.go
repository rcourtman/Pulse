package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestGetCephStatus(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cluster/ceph/status" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]interface{}{
			"data": map[string]interface{}{
				"fsid": "fsid-1",
				"health": map[string]interface{}{
					"status": "HEALTH_OK",
					"summary": []map[string]interface{}{
						{"severity": "info", "summary": "ok"},
					},
					"checks": map[string]interface{}{},
				},
				"servicemap": map[string]interface{}{
					"services": map[string]interface{}{},
				},
				"monmap": map[string]interface{}{
					"num_mons": 3,
				},
				"mgrmap": map[string]interface{}{
					"available":   true,
					"num_mgrs":    2,
					"active_name": "mgr-a",
					"standbys":    []string{"mgr-b"},
				},
				"osdmap": map[string]interface{}{
					"num_osds":    1,
					"num_up_osds": 1,
					"num_in_osds": 1,
				},
				"pgmap": map[string]interface{}{
					"num_pgs": 5,
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	status, err := client.GetCephStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status.FSID != "fsid-1" || status.Health.Status != "HEALTH_OK" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.MonMap.NumMons != 3 || status.MgrMap.NumMgrs != 2 || status.MgrMap.ActiveName != "mgr-a" {
		t.Fatalf("expected monmap/mgrmap to decode, got %+v", status)
	}
}

func TestGetCephStatusCountsMonitorArrayFallback(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cluster/ceph/status" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]interface{}{
			"data": map[string]interface{}{
				"fsid": "fsid-1",
				"health": map[string]interface{}{
					"status":  "HEALTH_OK",
					"summary": []map[string]interface{}{},
					"checks":  map[string]interface{}{},
				},
				"servicemap": map[string]interface{}{
					"services": map[string]interface{}{},
				},
				"monmap": map[string]interface{}{
					"mons": []map[string]interface{}{
						{"name": "mon-a", "rank": 0},
						{"name": "mon-b", "rank": 1},
						{"name": "mon-c", "rank": 2},
					},
				},
				"mgrmap": map[string]interface{}{
					"available":   true,
					"num_mgrs":    3,
					"active_name": "mgr-a",
					"standbys":    []string{"mgr-b", "mgr-c"},
				},
				"osdmap": map[string]interface{}{
					"num_osds":    9,
					"num_up_osds": 9,
					"num_in_osds": 9,
				},
				"pgmap": map[string]interface{}{
					"num_pgs": 129,
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	status, err := client.GetCephStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if status.MonMap.NumMons != 3 {
		t.Fatalf("expected monmap.mons fallback to count 3 monitors, got %+v", status.MonMap)
	}
}

func TestGetCephStatusCountsQuorumMonMapFallbacks(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cluster/ceph/status" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]interface{}{
			"data": map[string]interface{}{
				"fsid": "fsid-1",
				"health": map[string]interface{}{
					"status":  "HEALTH_OK",
					"summary": []map[string]interface{}{},
					"checks":  map[string]interface{}{},
				},
				"servicemap": map[string]interface{}{
					"services": map[string]interface{}{},
				},
				"monmap": map[string]interface{}{
					"monitors": []string{"mon-a", "mon-b"},
					"quorum_names": []string{
						"mon-a",
						"mon-b",
						"mon-c",
					},
					"quorum": []interface{}{0, 1, 2},
				},
				"mgrmap": map[string]interface{}{
					"available":   true,
					"num_mgrs":    1,
					"active_name": "mgr-a",
					"standbys":    []string{},
				},
				"osdmap": map[string]interface{}{},
				"pgmap":  map[string]interface{}{},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	status, err := client.GetCephStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if status.MonMap.NumMons != 3 {
		t.Fatalf("expected quorum fallback to count 3 monitors, got %+v", status.MonMap)
	}
	if len(status.MonMap.Monitors) != 2 || status.MonMap.Monitors[0].Name != "mon-a" {
		t.Fatalf("expected monitor aliases to be preserved, got %+v", status.MonMap.Monitors)
	}
	if len(status.MonMap.QuorumNames) != 3 || len(status.MonMap.Quorum) != 3 {
		t.Fatalf("expected quorum metadata to be preserved, got %+v", status.MonMap)
	}
}

func TestGetCephStatusAcceptsStructuredManagerStandbys(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cluster/ceph/status" {
			http.NotFound(w, r)
			return
		}
		resp := map[string]interface{}{
			"data": map[string]interface{}{
				"fsid": "fsid-1",
				"health": map[string]interface{}{
					"status":  "HEALTH_OK",
					"summary": []map[string]interface{}{},
					"checks":  map[string]interface{}{},
				},
				"servicemap": map[string]interface{}{
					"services": map[string]interface{}{},
				},
				"monmap": map[string]interface{}{
					"num_mons": 3,
				},
				"mgrmap": map[string]interface{}{
					"available":   true,
					"num_mgrs":    3,
					"active_name": "mgr-a",
					"standbys": []map[string]interface{}{
						{"name": "mgr-b"},
						{"name": "mgr-c"},
					},
				},
				"osdmap": map[string]interface{}{
					"num_osds":    1,
					"num_up_osds": 1,
					"num_in_osds": 1,
				},
				"pgmap": map[string]interface{}{
					"num_pgs": 5,
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	status, err := client.GetCephStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(status.MgrMap.Standbys) != 2 {
		t.Fatalf("expected 2 standbys, got %+v", status.MgrMap.Standbys)
	}
	if status.MgrMap.Standbys[0] != "mgr-b" || status.MgrMap.Standbys[1] != "mgr-c" {
		t.Fatalf("expected structured standbys to decode into names, got %+v", status.MgrMap.Standbys)
	}
}

// The pool list is written by PVE/API2/Ceph/Pool.pm. Every release passes on
// percent_used as Ceph's 0-1 ratio and leaves max_avail out. There is no
// /cluster/ceph/df in any release.
const pveCephPoolList = `{"data":[
	{"pool":%[1]s,"pool_name":"vm","type":"replicated","size":3,"min_size":2,"crush_rule":%[2]s,"crush_rule_name":"replicated_rule","bytes_used":3000,"percent_used":0.25,
	 "autoscale_status":{"pool_name":"vm","logical_used":1000,"raw_used_rate":3.0,"capacity_ratio":0.25},"pg_num_min":null},
	{"pool":3,"pool_name":"empty","type":"replicated","size":2,"min_size":1,"crush_rule":%[2]s,"bytes_used":0,"percent_used":0,"autoscale_status":null},
	{"pool":4,"pool_name":"ec","type":"erasure","size":6,"min_size":5,"crush_rule":1,"bytes_used":1500,"percent_used":0.5,
	 "autoscale_status":{"pool_name":"ec","logical_used":1000,"raw_used_rate":1.5}},
	{"pool":5,"pool_name":"full","type":"replicated","size":3,"min_size":2,"crush_rule":2,"bytes_used":900,"percent_used":1}
]}`

func TestGetCephDFReadsProxmoxPoolList(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ path, id, rule string }{
		"version 9":       {"/nodes/localhost/ceph/pool", "2", "0"},
		"string IDs":      {"/nodes/localhost/ceph/pool", `"2"`, `"0"`},
		"older pool path": {"/nodes/localhost/ceph/pools", "2", "0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					w.WriteHeader(http.StatusNotImplemented)
					_, _ = w.Write([]byte(`{"data":null}`))
					return
				}
				_, _ = fmt.Fprintf(w, pveCephPoolList, tc.id, tc.rule)
			}))
			defer server.Close()

			client := &Client{baseURL: server.URL, httpClient: server.Client()}
			df, err := client.GetCephDF(context.Background())
			if err != nil {
				t.Fatalf("GetCephDF failed: %v", err)
			}
			want := []CephDFPool{
				{ID: 2, Name: "vm", Stats: CephDFPoolStat{Stored: 1000, BytesUsed: 3000, MaxAvail: 3000, PercentUsed: 25}},
				{ID: 3, Name: "empty", Stats: CephDFPoolStat{MaxAvail: 4500}},
				{ID: 4, Name: "ec", Stats: CephDFPoolStat{Stored: 1000, BytesUsed: 1500, MaxAvail: 1000, PercentUsed: 50}},
				{ID: 5, Name: "full", Stats: CephDFPoolStat{Stored: 300, BytesUsed: 900, PercentUsed: 100}},
			}
			if !reflect.DeepEqual(df.Data.Pools, want) {
				t.Fatalf("pools = %+v\nwant    %+v", df.Data.Pools, want)
			}
		})
	}
}

// Ceph writes a "summary" string beside the daemons of every service in the
// service map, and its daemon records carry no status (ServiceMap.cc).
func TestGetCephStatusServiceMapSummary(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"fsid":"fsid-rgw","health":{"status":"HEALTH_ERR"},"servicemap":{"epoch":7,"services":{"rgw":{"daemons":{"summary":"","4123":{"start_epoch":7,"gid":4123,"addr":"192.0.2.1:0/1","metadata":{"hostname":"pve1","id":"pve1"},"task_status":{}}}}}}}}`))
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	status, err := client.GetCephStatus(context.Background())
	if err != nil {
		t.Fatalf("GetCephStatus failed: %v", err)
	}
	daemons := status.ServiceMap.Services["rgw"].Daemons
	if status.Health.Status != "HEALTH_ERR" || len(daemons) != 1 ||
		daemons["4123"] != (CephServiceDaemon{Host: "pve1", Status: "running"}) {
		t.Fatalf("health = %q, daemons = %+v", status.Health.Status, daemons)
	}
}
