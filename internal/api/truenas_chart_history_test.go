package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// What the real poller stores for each thing TrueNAS 25.10 lists, read back
// through the History API under the target the page is given. The drawer must
// offer these series and no others: see
// resourceDetailDrawerMetricsHistoryModel.recorded-charts.test.ts.
func TestTrueNASChartsHaveHistory(t *testing.T) {
	setMockModeForTest(t, false)
	previous := truenas.IsFeatureEnabled()
	truenas.SetFeatureEnabled(true)
	t.Cleanup(func() { truenas.SetFeatureEnabled(previous) })

	blockRead := int64(1000)
	upgrader := websocket.Upgrader{}
	nas := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var req struct {
				ID     any
				Method string
				Params []json.RawMessage
			}
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			var result any = []any{}
			var collection string
			switch req.Method {
			case "auth.login_with_api_key":
				result = true
			case "system.info":
				result = json.RawMessage(`{"hostname":"nas","version":"25.10.5","cores":4,"physical_cores":4,"physmem":8589934592}`)
			case "pool.query":
				result = json.RawMessage(`[{"id":1,"name":"tank","status":"ONLINE","healthy":true,"size":1000,"allocated":400,"free":600}]`)
			case "pool.dataset.query":
				result = json.RawMessage(`[{"id":"tank/data","name":"tank/data","pool":"tank","type":"FILESYSTEM","mountpoint":"/mnt/tank/data","used":{"parsed":300},"available":{"parsed":700}}]`)
			case "disk.query":
				result = json.RawMessage(`[{"identifier":"{serial}SERIAL1","name":"sda","serial":"SERIAL1","size":1000,"type":"HDD","bus":"ATA","model":"M","pool":"tank"}]`)
			case "reporting.get_data":
				if strings.Contains(string(req.Params[0]), "disktemp") {
					now := time.Now().Unix()
					result = []any{map[string]any{"name": "disktemp", "identifier": "sda", "start": now - 60, "end": now,
						"legend": []string{"time", "sda"}, "data": [][]any{{now - 2, 35}, {now - 1, 35}}}}
				}
			case "app.query":
				result = json.RawMessage(`[{"id":"plex","name":"plex","state":"RUNNING","active_workloads":{"containers":1}}]`)
			case "vm.query":
				result = json.RawMessage(`[{"id":1,"name":"router","uuid":"0b8c5f0e-0000-4000-8000-000000000001","vcpus":1,"cores":2,"threads":1,"memory":2048,"status":{"state":"RUNNING","pid":1,"domain_state":"RUNNING"}}]`)
			case "core.subscribe":
				_ = json.Unmarshal(req.Params[0], &collection)
				result = "subscription"
			}
			if err := conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
				return
			}
			var fields any
			switch {
			case strings.HasPrefix(collection, "reporting.realtime"):
				fields = json.RawMessage(`{"cpu":{"cpu":{"usage":12}},"memory":{"physical_memory_total":8589934592,"physical_memory_available":4294967296,"arc_size":0},"interfaces":{"eth0":{"received_bytes_rate":4000,"sent_bytes_rate":1500,"link_state":"LINK_STATE_UP"}},"disks":{"read_bytes":8194,"write_bytes":1601,"busy":1}}`)
			case strings.HasPrefix(collection, "app.stats"):
				fields = []any{map[string]any{"app_name": "plex", "cpu_usage": 5, "memory": 1 << 30,
					"networks": []any{map[string]any{"interface_name": "eth0", "rx_bytes": 10, "tx_bytes": 20}},
					"blkio":    map[string]any{"read": blockRead, "write": blockRead}}}
			default:
				continue
			}
			if err := conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "collection_update",
				"params": map[string]any{"msg": "added", "collection": collection, "fields": fields}}); err != nil {
				return
			}
		}
	}))
	t.Cleanup(nas.Close)
	client, err := truenas.NewClient(truenas.ClientConfig{Host: nas.URL, APIKey: "synthetic", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	provider := truenas.NewLiveProviderForConnection(&truenas.APIFetcher{Client: client}, "nas-1")
	poller := monitoring.NewTrueNASPoller(nil, time.Minute, nil)
	setUnexportedField(t, poller, "providersByOrg", map[string]map[string]*truenas.Provider{"default": {"nas-1": provider}})
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", models.NewState())
	setUnexportedField(t, monitor, "metricsHistory", monitoring.NewMetricsHistory(64, time.Hour))
	setUnexportedField(t, monitor, "metricsStore", store)

	// Apps report totals since they started. A rate needs two polls, and after
	// a restart the smaller total must not become a rate or a zero.
	poll := func() *unifiedresources.MonitorAdapter {
		t.Helper()
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		setUnexportedField(t, poller, "cachedRecordsByOrg", map[string]map[string][]unifiedresources.IngestRecord{"default": {"nas-1": provider.Records()}})
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
		monitor.SetResourceStoreAndProviders(adapter,
			map[unifiedresources.DataSource]monitoring.MonitorSupplementalRecordsProvider{unifiedresources.SourceTrueNAS: poller})
		return adapter
	}
	poll()
	time.Sleep(1100 * time.Millisecond)
	blockRead = 5_000_000
	poll()
	time.Sleep(1100 * time.Millisecond)
	blockRead = 10
	adapter := poll()
	store.Flush()

	router := &Router{monitor: monitor}
	want := map[string][]string{
		"agent nas":          {"cpu", "disk", "diskread", "diskwrite", "memory", "netin", "netout"},
		"storage tank":       {"avail", "total", "usage", "used"},
		"storage tank/data":  {"avail", "total", "usage", "used"},
		"disk sda":           {"smart_temp"},
		"app-container plex": {"cpu", "diskread", "diskwrite", "memory", "netin", "netout"},
		"vm router":          {},
	}
	for _, resource := range adapter.GetAll() {
		target := adapter.MetricsTargetForResource(resource.ID)
		if target == nil {
			continue
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/metrics-store/history", nil)
		query := req.URL.Query()
		query.Set("resourceType", target.ResourceType)
		query.Set("resourceId", target.ResourceID)
		query.Set("range", "1h")
		req.URL.RawQuery = query.Encode()
		router.handleMetricsHistory(rec, req)
		var got metricsHistoryAllResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%v: %s", err, rec.Body.String())
		}
		key := target.ResourceType + " " + resource.Name
		series, ok := want[key]
		if !ok {
			t.Errorf("unexpected resource %s", key)
			continue
		}
		delete(want, key)
		if stored := slices.Sorted(maps.Keys(got.Metrics)); !slices.Equal(stored, series) {
			t.Errorf("%s stores %v, want %v", key, stored, series)
		}
		for metric, value := range map[string]float64{
			"agent nas cpu": 12, "agent nas memory": 50, "agent nas disk": 40, "agent nas netin": 4000, "agent nas netout": 1500,
			"agent nas diskread": 8194, "agent nas diskwrite": 1601, "storage tank usage": 40, "storage tank/data usage": 30,
			"disk sda smart_temp": 35, "app-container plex cpu": 5, "app-container plex memory": 12.5,
			"app-container plex netin": 10, "app-container plex netout": 20,
		} {
			if name, ok := strings.CutPrefix(metric, key+" "); ok && (len(got.Metrics[name]) == 0 || got.Metrics[name][0].Value != value) {
				t.Errorf("%s = %+v, want %v", metric, got.Metrics[name], value)
			}
		}
		if key == "app-container plex" {
			for _, metric := range []string{"diskread", "diskwrite"} {
				if points := got.Metrics[metric]; len(points) != 1 || points[0].Value < 1_000_000 {
					t.Errorf("%s %s = %+v, want the one measured rate", key, metric, points)
				}
			}
		}
	}
	for key := range want {
		t.Errorf("%s was not listed", key)
	}
}
