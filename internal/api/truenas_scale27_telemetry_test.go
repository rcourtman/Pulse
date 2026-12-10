package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// Emulate #6434's two wire shapes, then serve the real resource and History
// APIs. The appliance/identity, temperatures and non-affected metrics are synthetic.
func TestTrueNASSCALE27TelemetryDrawerRoundTrip(t *testing.T) {
	previous, multi := truenas.IsFeatureEnabled(), IsMultiTenantEnabled()
	truenas.SetFeatureEnabled(true)
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { truenas.SetFeatureEnabled(previous); SetMultiTenantEnabled(multi) })
	t.Setenv("PULSE_DEV", "true")
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "absent-legacy.key"))
	const id, org = "scale27-fixture", "org-scale27"
	upgrader := websocket.Upgrader{}
	nas := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/current" {
			t.Errorf("unexpected appliance path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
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
			var result any
			var collection string
			switch req.Method {
			case "auth.login_with_api_key":
				result = true
			case "system.info":
				result = map[string]any{"hostname": "scale27-fixture", "version": "TrueNAS-SCALE-27.0.0", "system_serial": "synthetic-6434", "cores": 28, "physical_cores": 14, "physmem": int64(8) << 30}
			case "reporting.get_data":
				result = []any{}
				var graphs []struct{ Name string }
				var query struct{ Start, End int64 }
				if len(req.Params) != 2 || json.Unmarshal(req.Params[0], &graphs) != nil || json.Unmarshal(req.Params[1], &query) != nil || len(graphs) == 0 {
					t.Error("invalid reporting request")
					return
				}
				if graphs[0].Name == "cputemp" {
					result = []any{map[string]any{"name": "cputemp", "identifier": "cputemp", "start": query.Start, "end": query.End,
						"legend": []string{"time", "cpu0", "cpu14", "cpu27", "cpu"},
						"data":   [][]any{{query.Start - 1, 80, 80, 80, 80}, {query.End - 2, 31, 32, 33, 35}, {query.End - 1, 32, 33, 34, 36}, {query.End + 1, 90, 90, 90, 90}},
					}}
				}
			case "core.subscribe":
				if len(req.Params) != 1 || json.Unmarshal(req.Params[0], &collection) != nil || !strings.HasPrefix(collection, "reporting.realtime:") {
					t.Error("unexpected fixture subscription")
					return
				}
				result = "scale27-realtime"
			case "core.unsubscribe":
			case "disk.query", "alert.list", "service.query", "app.query", "vm.query", "sharing.smb.query", "sharing.nfs.query":
				result = []any{}
			default:
				t.Errorf("unexpected SCALE method %q", req.Method)
				return
			}
			if err := conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
				return
			}
			if collection != "" {
				fields := json.RawMessage(`{"cpu":{"cpu":{"usage":12}},"memory":{"physical_memory_total":8589934592,"physical_memory_available":4294967296},"interfaces":{"eth0":{"rx_bytes":40000,"tx_bytes":15000}},"disks":{"read_ops":1.0001912,"read_bytes":8194,"write_ops":209,"write_bytes":1601824,"busy":1.0143112916666668}}`)
				if err := conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "collection_update", "params": map[string]any{"collection": collection, "fields": fields}}); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(nas.Close)
	client, err := truenas.NewClient(truenas.ClientConfig{
		Host: nas.URL, APIKey: "synthetic-scale27-key", InsecureSkipVerify: true,
		Fingerprint: fmt.Sprintf("%x", sha256.Sum256(nas.Certificate().Raw)), SkipPools: true, SkipDatasets: true, SkipReplication: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	provider := truenas.NewLiveProviderForConnection(&truenas.APIFetcher{Client: client}, id)
	poller := monitoring.NewTrueNASPoller(nil, time.Minute, nil)
	setUnexportedField(t, poller, "providersByOrg", map[string]map[string]*truenas.Provider{org: {id: provider}})
	monitor := &monitoring.Monitor{}
	monitor.SetOrgID(org)
	setUnexportedField(t, monitor, "state", models.NewState())
	setUnexportedField(t, monitor, "metricsHistory", monitoring.NewMetricsHistory(1024, 24*time.Hour))
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	setUnexportedField(t, monitor, "metricsStore", store)
	if err := provider.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	setUnexportedField(t, poller, "cachedRecordsByOrg", map[string]map[string][]unifiedresources.IngestRecord{org: {id: provider.Records()}})
	monitor.SetResourceStoreAndProviders(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)),
		map[unifiedresources.DataSource]monitoring.MonitorSupplementalRecordsProvider{unifiedresources.SourceTrueNAS: poller})
	store.Flush()

	const token = "synthetic-scale27-reader.01234567890123"
	record := newTokenRecord(t, token, []string{config.ScopeMonitoringRead}, nil)
	record.OrgID = org
	cfg := newTestConfigWithTokens(t, record)
	cfg.AuthUser, cfg.AuthPass = "fixture-admin", "synthetic-unused-password-hash"
	if err := os.MkdirAll(filepath.Join(cfg.DataPath, "orgs", org), 0700); err != nil {
		t.Fatal(err)
	}
	router := newTestRouter(t, cfg, monitor, nil, nil, nil, "test")
	t.Cleanup(router.ShutdownBackgroundWorkers)
	t.Cleanup(router.ShutdownResourceStores)
	t.Cleanup(router.ShutdownRBAC)
	mtm := monitoring.NewMultiTenantMonitor(cfg, nil, nil)
	setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{org: monitor})
	router.mtMonitor = mtm
	router.resourceHandlers.SetTenantStateProvider(NewMultiTenantStateProvider(mtm, monitor))
	router.setMonitorSupplementalRecordsProvider(unifiedresources.SourceTrueNAS, poller)
	request := func(path string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-API-Token", token)
		req.Header.Set("X-Pulse-Org-ID", org)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	resources := request("/api/resources")
	history := request("/api/metrics-store/history?resourceType=agent&resourceId=" + id + "&range=1h&maxPoints=240")
	t.Logf("SCALE27_RESOURCES %s", resources)
	t.Logf("SCALE27_HISTORY %s", history)

	var listing struct{ Data []unifiedresources.Resource }
	if err := json.Unmarshal(resources, &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Data) != 1 || listing.Data[0].Agent == nil || listing.Data[0].Agent.CPUCount != 14 {
		t.Fatalf("fixture lost independent host identity/count: %+v", listing.Data)
	}
	host := listing.Data[0]
	if host.Metrics == nil || host.Metrics.DiskRead == nil || host.Metrics.DiskRead.Value != 8194 ||
		host.Metrics.DiskWrite == nil || host.Metrics.DiskWrite.Value != 1601824 {
		t.Errorf("live disk readings = %+v, want reported rates", host.Metrics)
	}
	sensors := host.Agent.Sensors
	if sensors == nil || len(sensors.TemperatureCelsius) != 4 || sensors.TemperatureCelsius["cpu_package"] != 36 ||
		sensors.TemperatureCelsius["cpu0"] != 32 || sensors.TemperatureCelsius["cpu14"] != 33 || sensors.TemperatureCelsius["cpu27"] != 34 {
		t.Errorf("live sensor readings = %+v, want fresh package and each core", sensors)
	}
	var stored struct {
		Metrics map[string][]struct{ Value float64 }
	}
	if err := json.Unmarshal(history, &stored); err != nil {
		t.Fatal(err)
	}
	for metric, want := range map[string]float64{"diskread": 8194, "diskwrite": 1601824, "temperature": 36, "cpu": 12, "memory": 50, "netin": 40000} {
		points := stored.Metrics[metric]
		if len(points) == 0 || points[len(points)-1].Value != want {
			t.Errorf("History %s = %v, want %v", metric, points, want)
		}
	}
}
