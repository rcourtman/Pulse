package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

func TestPollPBSInstanceDoesNotQueryExcludedDatastoreDetails(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var requestedPaths []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths = append(requestedPaths, r.URL.Path)
		mu.Unlock()

		switch r.URL.Path {
		case "/api2/json/version":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"version": "3.4"},
			})
		case "/api2/json/nodes/localhost/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{}})
		case "/api2/json/admin/datastore":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"store": "internal"},
					{"store": "exthdd1500gb"},
				},
			})
		case "/api2/json/admin/datastore/internal/rrd":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		case "/api2/json/admin/datastore/internal/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"total": 100.0,
					"used":  25.0,
					"avail": 75.0,
				},
			})
		case "/api2/json/admin/datastore/internal/gc":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{}})
		case "/api2/json/admin/datastore/internal/namespace":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		default:
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!pulse-token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	monitor := &Monitor{
		config: &config.Config{
			PBSInstances: []config.PBSInstance{{
				Name:              "pbs-excludes",
				Host:              server.URL,
				MonitorDatastores: true,
				ExcludeDatastores: []string{"ext*"},
			}},
		},
		state:           models.NewState(),
		authFailures:    make(map[string]int),
		lastAuthAttempt: make(map[string]time.Time),
		pollStatusMap:   make(map[string]*pollStatus),
		circuitBreakers: make(map[string]*circuitBreaker),
	}

	monitor.pollPBSInstance(context.Background(), "pbs-excludes", client)

	snapshot := monitor.state.GetSnapshot()
	if len(snapshot.PBSInstances) != 1 {
		t.Fatalf("PBS instances = %+v, want one", snapshot.PBSInstances)
	}
	if snapshot.PBSInstances[0].ID != PBSMonitorResourceID("pbs-excludes") {
		t.Fatalf("PBS runtime identity = %q, want canonical monitor identity", snapshot.PBSInstances[0].ID)
	}
	datastores := snapshot.PBSInstances[0].Datastores
	if len(datastores) != 1 || datastores[0].Name != "internal" {
		t.Fatalf("datastores = %+v, want only internal", datastores)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, path := range requestedPaths {
		if path == "/api2/json/nodes" {
			t.Fatalf("API-token poll queried the superuser-only node-name endpoint: %s", path)
		}
		if strings.Contains(path, "exthdd1500gb") {
			t.Fatalf("excluded datastore received a detail request: %s", path)
		}
	}
}

// The PBS service's advertised target is agent:<PBS source ID>, not the
// unrelated Pulse Agent UUID. An API-only PBS or an uncorrelated API+Agent PBS
// must not offer a permanently empty CPU/memory history when node status is
// available. Keep failed node-status polls from writing fabricated zeroes.
func TestPollPBSNodeStatusRecordsServiceHistory(t *testing.T) {
	t.Parallel()
	fixture := newPBSHealthTestServer(t)
	instance := config.PBSInstance{Name: "pbs-history", Host: fixture.server.URL, MonitorDatastores: true}
	monitor := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	monitor.metricsHistory = NewMetricsHistory(128, 24*time.Hour)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	monitor.metricsStore = store
	client := newPBSHealthTestClient(t, instance.Host)
	serviceID := PBSMonitorResourceID(instance.Name)
	query := func() map[string][]MetricPoint {
		return monitor.GetGuestMetricsForChart("agent:"+serviceID, "agent", serviceID, time.Hour)
	}

	monitor.pollPBSInstance(context.Background(), instance.Name, client)
	store.Flush()
	inMemory := query()
	if got := inMemory["cpu"]; len(got) != 1 || got[0].Value != 15 {
		t.Fatalf("PBS CPU history = %v, want one 15%% sample", got)
	}
	if got := inMemory["memory"]; len(got) != 1 || got[0].Value != 50 {
		t.Fatalf("PBS memory history = %v, want one 50%% sample", got)
	}
	if got := inMemory["disk"]; len(got) != 0 {
		t.Fatalf("PBS API node status invented disk samples: %v", got)
	}

	// Drop the volatile ring and prove the same API history query can read the
	// service samples from the persistent store.
	monitor.metricsHistory = nil
	persisted := query()
	if len(persisted["cpu"]) != 1 || persisted["cpu"][0].Value != 15 ||
		len(persisted["memory"]) != 1 || persisted["memory"][0].Value != 50 {
		t.Fatalf("persisted PBS service history = %v, want CPU/memory samples", persisted)
	}
	now := time.Now()
	alertMemory, err := monitor.metricWindowPoints(alerts.MetricWindowRequest{
		ResourceType: "PBS", ResourceID: serviceID, Metric: "memory", Start: now.Add(-time.Hour), End: now,
	})
	if err != nil || len(alertMemory) != 1 || alertMemory[0].Value != 50 {
		t.Fatalf("persisted PBS native alert memory = %v, err %v; want one 50%% sample", alertMemory, err)
	}

	fixture.setMode(pbsHealthTestNodeDenied)
	monitor.pollPBSInstance(context.Background(), instance.Name, client)
	store.Flush()
	denied := query()
	if len(denied["cpu"]) != 1 || len(denied["memory"]) != 1 {
		t.Fatalf("node-status denial added false samples: %v", denied)
	}

	fixture.setMode(pbsHealthTestLowMemory)
	monitor.pollPBSInstance(context.Background(), instance.Name, client)
	store.Flush()
	recovered := query()
	// Store buckets are second-resolution, so a fast retest can replace the
	// first point in the same bucket. The changed measured value must still
	// supersede it; a denied status must not do so.
	memory := recovered["memory"]
	if len(recovered["cpu"]) == 0 || len(memory) == 0 ||
		memory[len(memory)-1].Value != float64(100)/1024*100 {
		t.Fatalf("PBS recovery did not record the new measured memory: %v", recovered)
	}
}

func TestRecordPBSNodeHistoryRejectsInvalidMeasurements(t *testing.T) {
	t.Parallel()
	monitor := &Monitor{metricsHistory: NewMetricsHistory(16, time.Hour)}
	stamp := time.Now()
	for _, status := range []*pbs.NodeStatus{
		nil,
		{CPU: -1, Memory: pbs.Memory{Used: 1, Total: 2}},
		{CPU: 0.2, Memory: pbs.Memory{Used: 1, Total: 0}},
		{CPU: 0.2, Memory: pbs.Memory{Used: -1, Total: 2}},
	} {
		monitor.recordPBSNodeHistory("pbs-invalid", status, stamp)
	}
	if got := monitor.GetGuestMetrics("agent:pbs-invalid", time.Hour); len(got) != 0 {
		t.Fatalf("invalid PBS status produced history: %v", got)
	}
	if got := monitor.GetGuestMetrics("pbs:pbs-invalid", time.Hour); len(got) != 0 {
		t.Fatalf("invalid PBS status produced alert history: %v", got)
	}
}

// The hostname a PBS node reports about itself (GET /nodes) is
// machine-identity evidence for connected-system grouping: it merges the
// host agent running on the PBS machine into the PBS connection even when
// the connection was configured by IP or DNS alias. The fetch is optional
// collection — capture it when available, never fail the poll on it.
func TestPollPBSInstanceCapturesReportedNodeName(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/version":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"version": "3.4"},
			})
		case "/api2/json/nodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"node": "pbs01"}},
			})
		case "/api2/json/nodes/localhost/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{}})
		default:
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, User: "root@pam"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	monitor := &Monitor{
		config: &config.Config{
			PBSInstances: []config.PBSInstance{{
				Name: "pbs-nodename",
				Host: server.URL,
			}},
		},
		state:           models.NewState(),
		authFailures:    make(map[string]int),
		lastAuthAttempt: make(map[string]time.Time),
		pollStatusMap:   make(map[string]*pollStatus),
		circuitBreakers: make(map[string]*circuitBreaker),
	}

	monitor.pollPBSInstance(context.Background(), "pbs-nodename", client)

	snapshot := monitor.state.GetSnapshot()
	if len(snapshot.PBSInstances) != 1 {
		t.Fatalf("PBS instances = %+v, want one", snapshot.PBSInstances)
	}
	instance := snapshot.PBSInstances[0]
	if instance.NodeName != "pbs01" {
		t.Fatalf("NodeName = %q, want %q", instance.NodeName, "pbs01")
	}
	if instance.Status != "online" || instance.ConnectionHealth != "healthy" {
		t.Fatalf("status = %q health = %q, want online/healthy", instance.Status, instance.ConnectionHealth)
	}
}

func TestMonitor_PollPBSInstance_AuthFailure(t *testing.T) {
	t.Parallel()
	// Setup mock server that returns 401
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	// Setup client
	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Setup monitor
	m := &Monitor{
		config: &config.Config{
			PBSInstances: []config.PBSInstance{
				{Name: "pbs-auth-fail", Host: server.URL, MonitorDatastores: true},
			},
		},
		state:           models.NewState(),
		authFailures:    make(map[string]int),
		lastAuthAttempt: make(map[string]time.Time),
		pollStatusMap:   make(map[string]*pollStatus),
		circuitBreakers: make(map[string]*circuitBreaker),
		// We need connectionHealth map initialized if SetConnectionHealth uses it?
		// models.NewState() handles it.
	}

	// Execute
	ctx := context.Background()
	m.pollPBSInstance(ctx, "pbs-auth-fail", client)

	// Verify
	// status should be offline
	// recordAuthFailure should have been called?
	// Monitor stores auth failures in memory map `authFailures`.
	// We can check `m.state.ConnectionHealth` for "pbs-pbs-auth-fail".

	// Verify manually using snapshot
	snapshot := m.state.GetSnapshot()
	if snapshot.ConnectionHealth["pbs-pbs-auth-fail"] {
		t.Error("Expected connection health to be false")
	}
	if len(snapshot.PBSInstances) != 1 {
		t.Fatalf("expected failed PBS poll to refresh one dashboard projection, got %+v", snapshot.PBSInstances)
	}
	if instance := snapshot.PBSInstances[0]; instance.Status != "offline" || instance.ConnectionHealth != "error" {
		t.Fatalf("failed PBS dashboard projection = %+v, want offline/error", instance)
	}

	// Regression: pollStatusMap must record the failure. A defer-arg bug
	// previously captured pollErr at register-time (always nil), so failed
	// polls were recorded as success and the connections aggregator reported
	// broken instances as healthy.
	if status := m.pollStatusMap["pbs::pbs-auth-fail"]; status == nil {
		t.Fatal("expected pollStatusMap entry for pbs::pbs-auth-fail, got nil")
	} else {
		if !status.LastSuccess.IsZero() {
			t.Errorf("expected LastSuccess to remain zero on auth failure, got %v", status.LastSuccess)
		}
		if status.ConsecutiveFailures == 0 {
			t.Error("expected ConsecutiveFailures > 0 after auth failure, got 0")
		}
	}

	// We can't easily check authFailures map as it is private and no getter (except checking if it backs off?)
}

func TestMonitor_PollPBSInstance_DatastoreDetails(t *testing.T) {
	t.Parallel()
	// Setup mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/version") {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"data": map[string]interface{}{"version": "2.0"},
			})
			return
		}
		if strings.Contains(r.URL.Path, "/nodes/localhost/status") {
			// Fail node status
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if strings.Contains(r.URL.Path, "/admin/datastore") && strings.HasSuffix(r.URL.Path, "/admin/datastore") {
			// GetDatastores list
			json.NewEncoder(w).Encode(map[string]interface{}{
				"data": []map[string]interface{}{
					{"store": "ds1", "comment": "comment1"}, // GetDatastores list returns small subset of fields
					{"store": "ds2", "comment": "comment2"},
					{"store": "ds-error", "comment": "status failure"},
				},
			})
			return
		}

		if strings.Contains(r.URL.Path, "/status") {
			// Datastore Status
			var data map[string]interface{}
			if strings.Contains(r.URL.Path, "ds1") {
				data = map[string]interface{}{"total": 100.0, "used": 50.0, "avail": 50.0}
			} else if strings.Contains(r.URL.Path, "ds2") {
				data = map[string]interface{}{"total-space": 200.0, "used-space": 100.0, "avail-space": 100.0, "deduplication-factor": 1.5, "status": "read_only"}
			} else if strings.Contains(r.URL.Path, "ds-error") {
				http.Error(w, "datastore unavailable", http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
			return
		}

		if strings.Contains(r.URL.Path, "/rrd") {
			// RRD
			json.NewEncoder(w).Encode(map[string]interface{}{"data": []interface{}{}})
			return
		}

		if strings.Contains(r.URL.Path, "/namespace") {
			// ListNamespaces
			if strings.Contains(r.URL.Path, "ds1") {
				// DS 1: Fail namespaces
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if strings.Contains(r.URL.Path, "ds2") {
				// DS 2: Varied namespaces
				json.NewEncoder(w).Encode(map[string]interface{}{
					"data": []map[string]interface{}{
						{"ns": "ns1"},
						{"path": "ns2"}, // alternate field
						{"name": "ns3"}, // alternate field
					},
				})
				return
			}
		}

		// Catch-all success for rrd/status calls from client.GetDatastores (it calls internal methods)
		// Wait, client.GetDatastores calls /api2/json/admin/datastore
		// client.ListNamespaces calls /api2/json/admin/datastore/{store}/namespace?
		// No, client.ListNamespaces: req to /admin/datastore/%s/namespace

		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{"data": []interface{}{}})
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "root@pam!token", TokenValue: "val"})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	m := &Monitor{
		config: &config.Config{
			PBSInstances: []config.PBSInstance{
				{Name: "pbs-details", Host: server.URL, MonitorDatastores: true},
			},
		},
		state:           models.NewState(),
		authFailures:    make(map[string]int),
		lastAuthAttempt: make(map[string]time.Time),
		pollStatusMap:   make(map[string]*pollStatus),
		circuitBreakers: make(map[string]*circuitBreaker),
	}

	m.pollPBSInstance(context.Background(), "pbs-details", client)

	// Verify State
	snapshot := m.state.GetSnapshot()
	var inst *models.PBSInstance
	for _, i := range snapshot.PBSInstances {
		if i.Name == "pbs-details" {
			copy := i
			inst = &copy
			break
		}
	}

	if inst == nil {
		t.Fatal("Instance not found")
	}

	if len(inst.Datastores) != 3 {
		t.Errorf("Expected 3 datastores, got %d", len(inst.Datastores))
	}

	// Check DS2 size calculation and status propagation.
	var ds2 *models.PBSDatastore
	var dsError *models.PBSDatastore
	for _, ds := range inst.Datastores {
		if ds.Name == "ds2" {
			copy := ds
			ds2 = &copy
		}
		if ds.Name == "ds-error" {
			copy := ds
			dsError = &copy
		}
	}
	if ds2 != nil {
		if ds2.Total != 200 {
			t.Errorf("Expected DS2 total 200, got %d", ds2.Total)
		}
		if ds2.Status != "read_only" {
			t.Errorf("Expected DS2 status read_only, got %q", ds2.Status)
		}
		if len(ds2.Namespaces) != 4 {
			t.Errorf("Expected 4 namespaces for DS2, got %d", len(ds2.Namespaces))
		}
	} else {
		t.Error("DS2 not found")
	}
	if dsError == nil {
		t.Error("ds-error not found")
	} else {
		if dsError.Status != "unavailable" {
			t.Errorf("Expected ds-error status unavailable, got %q", dsError.Status)
		}
		if !strings.Contains(dsError.Error, "Failed to get status") {
			t.Errorf("Expected ds-error to preserve status error, got %q", dsError.Error)
		}
	}
}

func TestPBSJobHealthEvidenceKeepsFreshnessSeparateFromConfidence(t *testing.T) {
	t.Parallel()
	observedAt := time.Unix(1700007200, 0).UTC()
	facts := []pbs.JobHealthEvidence{
		{
			ID:             "sync-remote-a",
			Family:         "sync",
			Store:          "fast",
			LastRunState:   "OK",
			LastRunUPID:    "UPID:sync:1",
			LastRunEndtime: 1700000000,
			NextRun:        1700003600,
			UPID:           "UPID:sync:1",
			TaskStatus:     "OK",
			Confidence:     "direct-task-match",
			EvidenceSource: pbs.JobEvidenceSourcePBSJobConfig,
			EvidenceScope:  pbs.JobEvidenceScopeConfiguredJob,
		},
	}

	evidence := pbsJobHealthEvidenceFromFacts(facts, observedAt)
	if len(evidence) != 1 {
		t.Fatalf("expected 1 evidence item, got %d", len(evidence))
	}
	got := evidence[0]
	if got.Confidence != "direct-task-match" {
		t.Fatalf("confidence = %q, want direct-task-match", got.Confidence)
	}
	if got.EvidenceSource != pbs.JobEvidenceSourcePBSJobConfig || got.EvidenceScope != pbs.JobEvidenceScopeConfiguredJob {
		t.Fatalf("evidence source/scope = %q/%q, want configured PBS job", got.EvidenceSource, got.EvidenceScope)
	}
	if got.Freshness.State != "overdue" {
		t.Fatalf("freshness state = %q, want overdue", got.Freshness.State)
	}
	if got.Posture != "warning" || got.PostureReason != "job-overdue" {
		t.Fatalf("posture = %q/%q, want warning/job-overdue", got.Posture, got.PostureReason)
	}
	if got.LastRunState != "OK" || got.LastRunUPID != "UPID:sync:1" || got.LastRunEndtime != 1700000000 || got.NextRun != 1700003600 {
		t.Fatalf("raw PBS last-run fields were not preserved: %+v", got)
	}
}

func TestPBSJobHealthEvidenceLabelsBackupTasksAsObservedOnly(t *testing.T) {
	t.Parallel()
	observedAt := time.Unix(1700007200, 0).UTC()
	facts := []pbs.JobHealthEvidence{
		{
			ID:             "backup:vm/100",
			Family:         "backup",
			Store:          "fast",
			UPID:           "UPID:backup:1",
			WorkerType:     "backup",
			WorkerID:       "vm/100",
			TaskStatus:     "OK",
			TaskStartTime:  1700000000,
			TaskEndTime:    1700000060,
			Confidence:     pbs.JobEvidenceConfidenceObservedBackupTask,
			EvidenceSource: pbs.JobEvidenceSourcePBSTaskHistory,
			EvidenceScope:  pbs.JobEvidenceScopeObservedTask,
		},
	}

	evidence := pbsJobHealthEvidenceFromFacts(facts, observedAt)
	if len(evidence) != 1 {
		t.Fatalf("expected 1 evidence item, got %d", len(evidence))
	}
	got := evidence[0]
	if got.Family != "backup" || got.Confidence != pbs.JobEvidenceConfidenceObservedBackupTask {
		t.Fatalf("expected observed backup task evidence, got %+v", got)
	}
	if got.EvidenceSource != pbs.JobEvidenceSourcePBSTaskHistory || got.EvidenceScope != pbs.JobEvidenceScopeObservedTask {
		t.Fatalf("evidence source/scope = %q/%q, want PBS task-history observed-task", got.EvidenceSource, got.EvidenceScope)
	}
	if got.Schedule != "" || got.NextRun != 0 || !got.Freshness.NextRun.IsZero() || got.Freshness.State == "scheduled" {
		t.Fatalf("backup task evidence must not become scheduled backup compliance: %+v", got)
	}
}

// TestPBSAndPMGPollSkipDisabledInstances asserts that the PBS and PMG poll
// entry points short-circuit when their resolved instance config carries
// `Disabled: true`. This is a source-level guardrail for the discovery
// provider surface: the unified connections ledger surfaces `Disabled` as
// `paused`, and the PBS/PMG pollers must not drive live API calls or
// surface ingest while that flag is set, across restarts or reloads.
func TestPBSAndPMGPollSkipDisabledInstances(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("monitor_pbs_pmg.go")
	if err != nil {
		t.Fatalf("failed to read monitor_pbs_pmg.go: %v", err)
	}
	source := string(data)

	// Both PBS and PMG poll flows must explicitly guard on Disabled.
	if count := strings.Count(source, "if instanceCfg.Disabled {"); count < 2 {
		t.Fatalf("monitor_pbs_pmg.go must contain the Disabled-skip guard in both PBS and PMG poll entry points; found %d", count)
	}

	// The guards must short-circuit the poll with an early return so no
	// downstream API client is constructed for a paused instance.
	for _, snippet := range []string{
		"Skipping PBS poll: instance is paused",
		"Skipping PMG poll: instance is paused",
	} {
		if !strings.Contains(source, snippet) {
			t.Fatalf("monitor_pbs_pmg.go must emit debug-log %q when skipping a disabled instance so operators can correlate paused ledger rows with runtime behavior", snippet)
		}
	}
}

// Exercise real HTTP polling and one manager through missing metrics and recovery.
func TestPBSMetricAvailabilityAlertLifecycle(t *testing.T) {
	t.Parallel()
	fixture := newPBSHealthTestServer(t)
	instance := config.PBSInstance{Name: "pbs-lifecycle", Host: fixture.server.URL, MonitorDatastores: true}
	monitor := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	client := newPBSHealthTestClient(t, instance.Host)
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	monitor.alertManager = manager
	manager.UpdateConfig(alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationActive,
		TimeThresholds: map[string]int{"pbs": 0}, PBSDefaults: alerts.ThresholdConfig{
			Memory: &alerts.HysteresisThreshold{Trigger: 40, Clear: 30},
		}})
	fired, resolved := make(chan string, 8), make(chan string, 8)
	manager.SetAlertCallback(func(a *alerts.Alert) { fired <- a.ID })
	manager.SetResolvedCallback(func(id string) { resolved <- id })
	poll := func() models.PBSInstance {
		monitor.pollPBSInstance(context.Background(), instance.Name, client)
		return pbsInstanceByName(t, monitor.state.GetSnapshot(), instance.Name)
	}
	poll()
	if len(manager.GetActiveAlerts()) != 1 {
		t.Fatal("high memory failed to activate")
	}
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("missing alert dispatch")
	}
	for _, mode := range []pbsHealthTestMode{pbsHealthTestNodeDenied, pbsHealthTestNodeGatewayFailure} {
		fixture.setMode(mode)
		missing := poll()
		if missing.Status != "online" || !missing.NodeMetricsUnavailable {
			t.Fatalf("bad missing projection: %+v", missing)
		}
		for range 5 {
			poll()
		}
		if len(manager.GetActiveAlerts()) != 1 {
			t.Fatal("endpoint failure resolved memory alert")
		}
		if len(manager.GetRecentlyResolved()) != 0 {
			t.Fatal("false resolved history")
		}
		select {
		case id := <-resolved:
			t.Fatalf("false recovery dispatch %s", id)
		case <-time.After(50 * time.Millisecond):
		}
	}
	fixture.setMode(pbsHealthTestLowMemory)
	for range 5 {
		poll()
	}
	if len(manager.GetActiveAlerts()) != 0 {
		t.Fatal("valid low memory failed to recover")
	}
	select {
	case <-resolved:
	case <-time.After(time.Second):
		t.Fatal("missing recovery dispatch")
	}
	if len(manager.GetRecentlyResolved()) != 1 {
		t.Fatal("missing resolved history")
	}
}

// Exercise HTTP decoding, poll evaluation and subsequent unified alert sync together.
// This is synthetic integration evidence, not installed notification receipt.
func TestPBSPolledCapacityRequiresObservedRecovery(t *testing.T) {
	t.Parallel()
	var listing atomic.Value
	listing.Store(`{"data":[{"store":"backups"}]}`)
	var listingStatus atomic.Int64
	listingStatus.Store(http.StatusOK)
	var response atomic.Value
	response.Store(`{"data":{"total":1000,"used":850,"avail":150}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/version":
			_, _ = w.Write([]byte(`{"data":{"version":"3.4.2"}}`))
		case "/api2/json/nodes/localhost/status":
			_, _ = w.Write([]byte(`{"data":{"cpu":0.1,"memory":{"used":100,"total":1000}}}`))
		case "/api2/json/admin/datastore":
			w.WriteHeader(int(listingStatus.Load()))
			_, _ = w.Write([]byte(listing.Load().(string)))
		case "/api2/json/admin/datastore/backups/status":
			_, _ = w.Write([]byte(response.Load().(string)))
		default:
			_, _ = w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer server.Close()
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	basePolicy := alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationActive, MinimumDelta: 1,
		TimeThresholds: map[string]int{"storage": 0}, StorageDefault: alerts.HysteresisThreshold{Trigger: 80, Clear: 70}}
	manager.UpdateConfig(basePolicy)
	instance := config.PBSInstance{Name: "pbs-capacity", Host: server.URL, MonitorDatastores: true}
	monitor := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	monitor.alertManager = manager
	client := newPBSHealthTestClient(t, server.URL)
	adapter := unifiedresources.NewMonitorAdapter(nil)
	poll := func() {
		t.Helper()
		for range 5 {
			monitor.pollPBSInstance(context.Background(), instance.Name, client)
			adapter.PopulateFromSnapshot(monitor.state.GetSnapshot())
			monitor.syncUnifiedResourceAlertsToState(adapter.GetAll(), monitor.mockModeFence.begin())
		}
	}
	// Exercise the production poll-to-storage conversion, not just the
	// manager's alias resolver: UI-written datastore policy must gate the
	// new direct evaluation before it can create a capacity incident.
	for _, policy := range []struct {
		name      string
		configure func(*alerts.AlertConfig)
	}{
		{"alerts disabled", func(c *alerts.AlertConfig) { c.Enabled = false }},
		{"storage disabled", func(c *alerts.AlertConfig) { c.DisableAllStorage = true }},
		{"canonical datastore disabled", func(c *alerts.AlertConfig) {
			c.Overrides = map[string]alerts.ThresholdConfig{"pbs-pbs-capacity/backups": {Disabled: true}}
		}},
		{"canonical datastore threshold", func(c *alerts.AlertConfig) {
			c.Overrides = map[string]alerts.ThresholdConfig{"pbs-pbs-capacity/backups": {
				Usage: &alerts.HysteresisThreshold{Trigger: 90, Clear: 80},
			}}
		}},
	} {
		t.Run(policy.name, func(t *testing.T) {
			cfg := basePolicy
			policy.configure(&cfg)
			manager.UpdateConfig(cfg)
			poll()
			if active := manager.GetActiveAlerts(); len(active) != 0 {
				t.Fatalf("poll bypassed capacity policy: %+v", active)
			}
		})
	}
	manager.UpdateConfig(basePolicy)
	poll()
	active := manager.GetActiveAlerts()
	if len(active) != 1 || active[0].Type != "usage" || active[0].Value != 85 {
		t.Fatalf("expected one polled capacity incident: %+v", active)
	}
	original := active[0]
	if original.ResourceID != "pbs-pbs-capacity-backups" {
		t.Fatalf("unexpected datastore identity: %q", original.ResourceID)
	}
	for _, missing := range []string{
		`{"data":null}`,
		`{"data":{}}`,
		`{"data":{"total":1000}}`,
		`{"data":{"total":1000,"used":0}}`,
	} {
		response.Store(missing)
		poll()
		active = manager.GetActiveAlerts()
		if len(active) != 1 || active[0].ID != original.ID || active[0].Value != 85 || !active[0].StartTime.Equal(original.StartTime) || manager.GetResolvedAlert(original.ID) != nil {
			t.Fatalf("missing capacity %s changed incident: %+v", missing, active)
		}
	}
	// Losing the listing itself must not turn a retained capacity incident
	// into recovery when unified resources are repopulated from the snapshot.
	for _, missing := range []struct {
		name   string
		status int
		body   string
	}{
		{"permission denied", http.StatusForbidden, `{"message":"permission denied"}`},
		{"gateway failure", http.StatusBadGateway, `{"message":"upstream unavailable"}`},
		{"malformed listing", http.StatusOK, `{"data":`},
		{"empty listing", http.StatusOK, `{"data":[]}`},
	} {
		listingStatus.Store(int64(missing.status))
		listing.Store(missing.body)
		poll()
		active = manager.GetActiveAlerts()
		if len(active) != 1 || active[0].ID != original.ID || active[0].Value != 85 || !active[0].StartTime.Equal(original.StartTime) || manager.GetResolvedAlert(original.ID) != nil {
			t.Fatalf("%s changed capacity incident: %+v", missing.name, active)
		}
	}
	listingStatus.Store(http.StatusOK)
	listing.Store(`{"data":[{"store":"backups"}]}`)
	response.Store(`{"data":{"total":1000,"used":0,"avail":1000}}`)
	poll()
	if len(manager.GetActiveAlerts()) != 0 {
		t.Fatal("observed empty datastore did not recover")
	}
	if resolved := manager.GetResolvedAlert(original.ID); resolved == nil || resolved.Value != 0 || !resolved.StartTime.Equal(original.StartTime) {
		t.Fatalf("incorrect recovery: %+v", resolved)
	}
	// Alternate PBS counter names must feed the same policy and identity.
	// The configured minimum delta of one permits this immediate recurrence.
	response.Store(`{"data":{"total-space":1000,"used-space":860,"avail-space":140}}`)
	poll()
	active = manager.GetActiveAlerts()
	if len(active) != 1 || active[0].ID != original.ID || active[0].Value != 86 || !active[0].StartTime.After(original.StartTime) {
		t.Fatalf("incorrect recurrent incident: %+v", active)
	}
	// The reported 97.9% crosses both topology bands. Neither the datastore
	// nor parent posture may bypass the UI's 99% capacity policy.
	response.Store(`{"data":{"total":1000,"used":979,"avail":21}}`)
	highPolicy := basePolicy
	highPolicy.Overrides = map[string]alerts.ThresholdConfig{"pbs-pbs-capacity/backups": {
		Usage: &alerts.HysteresisThreshold{Trigger: 99, Clear: 98},
	}}
	manager.UpdateConfig(highPolicy)
	poll()
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("97.9%% poll bypassed 99%% policy with topology incidents: %+v", active)
	}
	manager.UpdateConfig(basePolicy)
	poll()
	if active := manager.GetActiveAlerts(); len(active) != 1 || active[0].Type != "usage" {
		t.Fatalf("high usage must have one policy-owned alert: %+v", active)
	}
	manager.UpdateConfig(highPolicy)
	poll()
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("raised policy did not clear high-usage alert: %+v", active)
	}
}

func TestPBSNamespaceDiscoveryFirstPollDoesNotInventScope(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusForbidden} {
		t.Run(fmt.Sprintf("status-%d", status), func(t *testing.T) {
			f := newPBSNamespacePollFixture(t)
			f.namespaceStatus.Store(int32(status))
			f.poll(t, "pbs-main")
			if len(f.points(t, "pbs-main")) != 1 || f.childReads.Load() != 0 {
				t.Fatal("failed first discovery invented a child namespace or lost readable root history")
			}
			// The root snapshot was read; only undiscovered namespaces are
			// unknown, so coverage is partial and names the datastore.
			for _, p := range f.postures(t) {
				if len(p.ProviderStates) == 0 {
					if p.State == recovery.ProtectionStateProtected {
						t.Errorf("guest without evidence claimed protection: %+v", p)
					}
					continue
				}
				if p.State != recovery.ProtectionStateProtected || p.Coverage != recovery.ProtectionCoveragePartial ||
					len(p.ProviderStates[0].UnreadScopes) != 1 ||
					p.ProviderStates[0].UnreadScopes[0].Kind != recovery.ProtectionUnreadScopeDatastore {
					t.Errorf("incomplete first discovery lost the read root or its partial coverage: %+v", p)
				}
			}
		})
	}
}

func TestPBSNamespaceDiscoveryLegacyRootOnlyRemainsComplete(t *testing.T) {
	t.Parallel()
	f := newPBSNamespacePollFixture(t)
	// The existing PBS client treats an absent namespace endpoint on legacy
	// versions as a successful root-only inventory. Preserve that support.
	f.namespaceStatus.Store(http.StatusNotFound)
	f.poll(t, "pbs-main")
	if len(f.points(t, "pbs-main")) != 1 || f.childReads.Load() != 0 {
		t.Fatal("legacy root-only inventory was not collected")
	}
	for _, p := range f.postures(t) {
		if p.SubjectResourceID == f.ids[0] && (p.State != recovery.ProtectionStateProtected || len(p.ProviderStates) != 1 ||
			p.ProviderStates[0].HistoryCompleteness != recovery.ProtectionHistoryComplete) {
			t.Errorf("legacy root-only support was marked incomplete: %+v", p)
		}
	}
}

// Exercise the real detached-discovery admission and its current binding,
// rather than inferring lifecycle safety from a component observation.
func TestPBSBudgetOwnerWithdrawsLatePublication(t *testing.T) {
	t.Parallel()
	exercisePBSBudgetOwnerWithdrawal(t)
}

func carriedJob(id, family, state, posture, reason string) models.PBSJobHealthEvidence {
	return models.PBSJobHealthEvidence{
		ID:            id,
		Family:        family,
		Store:         "offsite",
		Enabled:       true,
		LastRunState:  state,
		Posture:       posture,
		PostureReason: reason,
	}
}

func postureOf(evidence []models.PBSJobHealthEvidence, family, id string) string {
	for _, entry := range evidence {
		if entry.Family == family && entry.ID == id {
			return entry.Posture + "/" + entry.PostureReason
		}
	}
	return "absent"
}

// A failed sync stays failed through the polls that cannot report a newer
// outcome (#1815): otherwise its alert would clear and fire again each time.
func TestCarryPBSJobFailuresHoldsAFailureUntilAnOutcomeIsObserved(t *testing.T) {
	t.Parallel()
	failed := []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "connection error", "critical", "last-run-failed")}

	cases := []struct {
		name       string
		current    []models.PBSJobHealthEvidence
		readFailed bool
		want       string
	}{
		// PBS drops the previous result while the next run is in progress.
		{"next run in progress", []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "", "unknown", "no-run-observed")}, false, "critical/last-run-failed"},
		{"state unknown", []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "unknown", "unknown", "last-run-state-unknown")}, false, "critical/last-run-failed"},
		{"whole read failed", nil, true, "critical/last-run-failed"},
		{"job list read failed", []models.PBSJobHealthEvidence{{ID: "sync:partial", Family: "sync", Error: "403", EvidenceSource: pbs.JobEvidenceSourcePBSPartialRead}}, false, "critical/last-run-failed"},
		{"retry succeeded", []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "OK", "healthy", "last-run-success")}, false, "healthy/last-run-success"},
		{"retry warned", []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "WARNINGS: 1", "warning", "last-run-warning")}, false, "warning/last-run-warning"},
		// A successful run first seen after the next schedule passed is still
		// a recovery, even though the posture reads late.
		{"retry succeeded, now overdue", []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "OK", "warning", "job-overdue")}, false, "warning/job-overdue"},
		{"job removed", []models.PBSJobHealthEvidence{}, false, "absent"},
		// Task history trouble says nothing about the configured job list.
		{"job removed while task history failed", []models.PBSJobHealthEvidence{{ID: "sync:task-history-partial", Family: "sync", Error: "500", EvidenceSource: pbs.JobEvidenceSourcePBSPartialRead}}, false, "absent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := carryPBSJobFailures(failed, tc.current, tc.readFailed)
			if posture := postureOf(got, "sync", "s-1"); posture != tc.want {
				t.Fatalf("posture = %s, want %s", posture, tc.want)
			}
		})
	}

	disabled := carriedJob("s-1", "sync", "", "unknown", "no-run-observed")
	disabled.Enabled = false
	got := carryPBSJobFailures(failed, []models.PBSJobHealthEvidence{disabled}, false)
	if len(got) != 1 || got[0].Enabled {
		t.Fatalf("a disabled job must replace its carried failure, got %+v", got)
	}
}

func TestCarryPBSJobFailuresKeysJobsByFamily(t *testing.T) {
	t.Parallel()
	previous := []models.PBSJobHealthEvidence{carriedJob("daily", "sync", "connection error", "critical", "last-run-failed")}
	current := []models.PBSJobHealthEvidence{
		carriedJob("daily", "verify", "OK", "healthy", "last-run-success"),
		carriedJob("daily", "sync", "", "unknown", "no-run-observed"),
	}
	got := carryPBSJobFailures(previous, current, false)
	if posture := postureOf(got, "sync", "daily"); posture != "critical/last-run-failed" {
		t.Fatalf("sync daily = %s, want the carried failure", posture)
	}
	if posture := postureOf(got, "verify", "daily"); posture != "healthy/last-run-success" {
		t.Fatalf("verify daily = %s, want its own success", posture)
	}
}

func TestPBSJobHealthPostureRanksAFailedRunAboveOverdue(t *testing.T) {
	t.Parallel()
	observedAt := time.Unix(1700010000, 0)
	evidence := pbsJobHealthEvidenceFromFacts([]pbs.JobHealthEvidence{{
		ID:             "s-1",
		Family:         "sync",
		Store:          "offsite",
		Enabled:        true,
		LastRunState:   "connection error",
		LastRunEndtime: 1700000000,
		NextRun:        1700003600,
	}}, observedAt)
	if got := evidence[0]; got.Freshness.State != "overdue" || got.Posture != "critical" || got.PostureReason != "last-run-failed" {
		t.Fatalf("freshness/posture = %s %s/%s, want overdue critical/last-run-failed", got.Freshness.State, got.Posture, got.PostureReason)
	}
}

// PBS reports a failed run as the bare error message. Every message that is
// not OK, a WARNINGS count or unknown is a failure, whatever words it holds.
func TestPBSJobHealthPostureReadsStatusLikeProxmox(t *testing.T) {
	t.Parallel()
	observedAt := time.Unix(1700010000, 0)
	cases := []struct {
		status, posture, reason string
	}{
		{"OK", "healthy", "last-run-success"},
		{"ok", "healthy", "last-run-success"},
		{"WARNINGS: 2", "warning", "last-run-warning"},
		{"unknown", "unknown", "last-run-state-unknown"},
		{"", "unknown", "no-run-observed"},
		{"remote 'offsite' does not exist", "critical", "last-run-failed"},
		{"broken pipe", "critical", "last-run-failed"},
		{"token lookup timed out", "critical", "last-run-failed"},
		{"connection error", "critical", "last-run-failed"},
	}
	for _, tc := range cases {
		evidence := pbsJobHealthEvidenceFromFacts([]pbs.JobHealthEvidence{{
			ID: "s-1", Family: "sync", Store: "offsite", Enabled: true,
			LastRunState: tc.status, LastRunEndtime: 1700009000,
		}}, observedAt)
		if got := evidence[0]; got.Posture != tc.posture || got.PostureReason != tc.reason {
			t.Fatalf("status %q: posture = %s/%s, want %s/%s", tc.status, got.Posture, got.PostureReason, tc.posture, tc.reason)
		}
	}
}

// A Pulse restart empties state; the persisted record still carries the
// failure, so the first poll that meets the job's next run in progress does
// not read as recovery and clear the job's alert.
func TestCarryPBSJobFailuresSurvivesARestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	before := &Monitor{state: models.NewState(), pbsJobFailureStore: config.NewPBSJobFailureStore(dir, nil)}
	before.carryPBSJobFailuresForInstance("pbs-main", "https://pbs-a:8007", []models.PBSJobHealthEvidence{
		carriedJob("s-1", "sync", "connection error", "critical", "last-run-failed"),
	}, false)

	after := &Monitor{state: models.NewState(), pbsJobFailureStore: config.NewPBSJobFailureStore(dir, nil)}
	running := []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "", "unknown", "no-run-observed")}
	if posture := postureOf(after.carryPBSJobFailuresForInstance("pbs-main", "https://pbs-a:8007", running, false), "sync", "s-1"); posture != "critical/last-run-failed" {
		t.Fatalf("after restart posture = %s, want the carried failure", posture)
	}

	// The next run succeeds: the failure clears and so does its record.
	succeeded := []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "OK", "healthy", "last-run-success")}
	if posture := postureOf(after.carryPBSJobFailuresForInstance("pbs-main", "https://pbs-a:8007", succeeded, false), "sync", "s-1"); posture != "healthy/last-run-success" {
		t.Fatalf("posture = %s, want the observed success", posture)
	}
	if left := config.NewPBSJobFailureStore(dir, nil).Get("pbs-main", "https://pbs-a:8007"); len(left) != 0 {
		t.Fatalf("a recovered job stayed recorded: %+v", left)
	}
}

// A record belongs to the server it was read from and to a configured
// connection: a different server under a reused name, or a removed
// connection, carries nothing.
func TestCarryPBSJobFailuresIgnoresAnotherServerAndPrunesRemovedConnections(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := config.NewPBSJobFailureStore(dir, nil)
	failed := []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "connection error", "critical", "last-run-failed")}
	if err := store.Set("pbs-main", "https://pbs-a:8007", failed); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := store.Set("pbs-old", "https://pbs-old:8007", failed); err != nil {
		t.Fatalf("Set: %v", err)
	}

	m := &Monitor{
		state:              models.NewState(),
		pbsJobFailureStore: config.NewPBSJobFailureStore(dir, nil),
		config:             &config.Config{PBSInstances: []config.PBSInstance{{Name: "main"}}},
	}
	running := []models.PBSJobHealthEvidence{carriedJob("s-1", "sync", "", "unknown", "no-run-observed")}
	if posture := postureOf(m.carryPBSJobFailuresForInstance("pbs-main", "https://pbs-b:8007", running, false), "sync", "s-1"); posture != "unknown/no-run-observed" {
		t.Fatalf("another server under the same name inherited %s", posture)
	}
	if left := config.NewPBSJobFailureStore(dir, nil).Get("pbs-old", "https://pbs-old:8007"); len(left) != 0 {
		t.Fatalf("a removed connection kept its record: %+v", left)
	}
}

func TestPBSUnreadTaskHistoryDoesNotClearObservedFailure(t *testing.T) {
	const failed = `{"data":[{"upid":"UPID:sync:1","worker-type":"syncjob","worker-id":"copy-offsite","store":"offsite","status":"connection error","endtime":1796900000}]}`
	const success = `{"data":[{"upid":"UPID:sync:2","worker-type":"syncjob","worker-id":"copy-offsite","store":"offsite","status":"OK","endtime":1796900300}]}`
	taskReplies := []string{
		failed,
		strings.TrimSuffix(success, "}") + `,"errors":{"list":"incomplete listing"}}`,
		`{"data":null}`,
		`{"data":null}`,
		strings.TrimSuffix(success, "]}") + "," + strings.TrimPrefix(failed, `{"data":[`),
		`{"data":null}`,
		failed,
		`{"data":[]}`,
	}
	var phase atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Path {
		case "/api2/json/version":
			body = `{"data":{"version":"4.2"}}`
		case "/api2/json/nodes/localhost/status":
			body = `{"data":{"cpu":0.15,"memory":{"used":4096,"total":8192},"uptime":120}}`
		case "/api2/json/admin/datastore":
			body = `{"data":[{"store":"offsite"}]}`
		case "/api2/json/admin/datastore/offsite/status":
			body = `{"data":{"total":2199023255552,"used":659706976666,"avail":1539316278886}}`
		case "/api2/json/admin/datastore/offsite/rrd",
			"/api2/json/admin/datastore/offsite/namespace", "/api2/json/admin/sync":
			body = `{"data":[]}`
		case "/api2/json/admin/datastore/offsite/gc":
			body = `{"data":{}}`
		case "/api2/json/admin/verify":
			body = `{"data":[{"id":"verify-offsite","store":"offsite","last-run-state":"OK"}]}`
		case "/api2/json/nodes/localhost/tasks":
			switch r.URL.Query().Get("typefilter") {
			case "syncjob":
				body = taskReplies[phase.Load()]
			case "verificationjob":
				body = `{"data":[]}`
			default:
				t.Errorf("unexpected task query %s", r.URL)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		default:
			t.Errorf("unexpected PBS request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)

	const name = "backup-vault"
	instance := config.PBSInstance{
		Name: name, Host: server.URL, MonitorDatastores: true, MonitorSyncJobs: true, MonitorVerifyJobs: true,
	}
	client, err := pbs.NewClient(pbs.ClientConfig{
		Host: server.URL, TokenName: "fixture@pbs!read", TokenValue: "fixture-only", Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	newMonitor := func() *Monitor {
		m := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
		m.pbsJobFailureStore = config.NewPBSJobFailureStore(dir, nil)
		return m
	}
	m := newMonitor()
	registry := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(unifiedresources.NewMemoryStore()))
	const failure = "critical/last-run-failed"
	var observed time.Time
	for i, tc := range []struct {
		name, want string
		unread     bool
	}{
		{"failed", failure, false},
		{"unread", failure, true},
		{"still-unread", failure, true},
		{"restart-unread", failure, true},
		{"recovered", "healthy/last-run-success", false},
		{"unread-after-recovery", "absent", true},
		{"failed-again", failure, false},
		{"empty", "absent", false},
	} {
		if tc.name == "restart-unread" {
			m = newMonitor()
		}
		phase.Store(int32(i))
		m.pollPBSInstance(context.Background(), name, client)
		snapshot := m.state.GetSnapshot()
		result := pbsInstanceByName(t, snapshot, name)
		if got := postureOf(result.JobHealthEvidence, "sync", "sync:copy-offsite"); got != tc.want {
			t.Errorf("%s: sync posture = %s, want %s", tc.name, got, tc.want)
		}
		if got := postureOf(result.JobHealthEvidence, "verify", "verify-offsite"); got != "healthy/last-run-success" {
			t.Errorf("%s: readable verify job = %s", tc.name, got)
		}
		var partial bool
		for _, entry := range result.JobHealthEvidence {
			if entry.ID == "sync:task-history-partial" {
				partial = entry.Confidence == pbs.JobEvidenceConfidencePartialError && entry.EvidenceScope == pbs.JobEvidenceScopePartialRead &&
					!strings.Contains(entry.Error, "incomplete listing")
			}
			if entry.ID == "sync:copy-offsite" && entry.Posture == "critical" {
				if i == 0 {
					observed = entry.Freshness.ObservedAt
				}
				wantObserved := observed
				if tc.name == "restart-unread" {
					wantObserved = time.Time{}
				}
				if tc.unread && (!entry.Freshness.ObservedAt.Equal(wantObserved) || entry.TaskEndTime != 1796900000 || entry.UPID != "UPID:sync:1") {
					t.Errorf("%s: retained run was changed or renewed: %+v", tc.name, entry)
				}
			}
		}
		if partial != tc.unread {
			t.Errorf("%s: partial error = %t, want %t", tc.name, partial, tc.unread)
		}

		registry.PopulateFromSnapshot(snapshot)
		var servers []unifiedresources.Resource
		var failures int
		for _, row := range registry.GetAll() {
			if row.Type == unifiedresources.ResourceTypePBS {
				servers = append(servers, row)
			}
			for _, incident := range row.Incidents {
				if incident.Code == unifiedresources.PBSJobFailedIncidentCode {
					failures++
					if row.Name != "offsite" || incident.StartedAt.Unix() != 1796900000 {
						t.Errorf("%s: wrong datastore or run time: %+v", tc.name, incident)
					}
				}
			}
		}
		wantFailure := tc.want == failure
		if failures > 1 || (failures == 1) != wantFailure {
			t.Errorf("%s: canonical failures = %d, want active = %t", tc.name, failures, wantFailure)
		}
		persisted := config.NewPBSJobFailureStore(dir, nil).Get(result.ID, instance.Host)
		if len(persisted) > 1 || (len(persisted) == 1) != wantFailure {
			t.Errorf("%s: persisted failures = %d, want active = %t", tc.name, len(persisted), wantFailure)
		}
		if os.Getenv("PULSE_PBS_TASK_HISTORY_FRAMES") == "1" && i <= 4 {
			if len(servers) != 1 || servers[0].PBS == nil {
				t.Fatalf("%s: missing canonical PBS resource", tc.name)
			}
			data, err := json.Marshal(servers)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("PBS_HISTORY_FRAME %s %s", tc.name, data)
		}
	}
}

func TestCarryPBSJobFailuresCopiesOnlyOnChange(t *testing.T) {
	t.Parallel()
	failed := carriedJob("a", "sync", "error", "critical", "last-run-failed")
	prior := []models.PBSJobHealthEvidence{failed}
	rows := []models.PBSJobHealthEvidence{
		carriedJob("b", "sync", "OK", "healthy", "last-run-success"),
		carriedJob("a", "sync", "OK", "healthy", "last-run-success"),
	}
	if got := carryPBSJobFailures(prior, rows, false); &got[0] != &rows[0] {
		t.Fatal("copied authoritative results")
	}
	rows[1] = carriedJob("a", "sync", "", "unknown", "no-run-observed")
	got := carryPBSJobFailures(prior, rows, false)
	if got[0].ID != "b" || got[1].Posture != "critical" || rows[1].Posture != "unknown" {
		t.Fatal("replacement lost the prefix or changed the source")
	}
	got = carryPBSJobFailures(prior, rows[:1], true)
	if len(got) != 2 || got[1].Posture != "critical" || rows[1].Posture != "unknown" {
		t.Fatal("append lost a failure or overwrote spare capacity")
	}
}
