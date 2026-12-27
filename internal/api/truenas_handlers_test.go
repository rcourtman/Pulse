package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type fakeTrueNASClient struct {
	testConnection func(context.Context) error
}

func (c *fakeTrueNASClient) TestConnection(ctx context.Context) error {
	if c == nil || c.testConnection == nil {
		return nil
	}
	return c.testConnection(ctx)
}

func (c *fakeTrueNASClient) Close() {}

func TestTrueNASHandlers_HandleAdd_Success(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)

	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "nas",
		"host":     "nas.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAdd(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created config.TrueNASInstance
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.ID == "" {
		t.Fatalf("expected generated ID, got empty")
	}
	if created.APIKey != "********" {
		t.Fatalf("expected API key redacted, got %q", created.APIKey)
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected 1 saved instance, got %d", len(stored))
	}
	if stored[0].APIKey != "super-secret" {
		t.Fatalf("expected unredacted API key persisted, got %q", stored[0].APIKey)
	}
}

func TestTrueNASHandlers_HandleAdd_ValidationAndFeatureGate(t *testing.T) {
	t.Run("missing host", func(t *testing.T) {
		setTrueNASFeatureForTest(t, true)
		setMockModeForTest(t, false)
		handler, _, _ := newTrueNASHandlersForTest(t, nil)

		body := marshalTrueNASRequest(t, map[string]any{
			"apiKey":   "token",
			"username": "pulse-readonly",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAdd(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("API key owner username required", func(t *testing.T) {
		setTrueNASFeatureForTest(t, true)
		setMockModeForTest(t, false)
		handler, _, _ := newTrueNASHandlersForTest(t, nil)

		body := marshalTrueNASRequest(t, map[string]any{
			"host":   "nas.local",
			"apiKey": "token",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAdd(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "API key owner username is required") {
			t.Fatalf("expected owner username guidance, got %s", rec.Body.String())
		}
	})

	t.Run("feature disabled", func(t *testing.T) {
		setTrueNASFeatureForTest(t, false)
		setMockModeForTest(t, false)
		handler, _, _ := newTrueNASHandlersForTest(t, nil)

		body := marshalTrueNASRequest(t, map[string]any{
			"host":     "nas.local",
			"apiKey":   "token",
			"username": "pulse-readonly",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleAdd(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "explicitly disabled") {
			t.Fatalf("expected explicit disable message, got %s", rec.Body.String())
		}
	})
}

func TestTrueNASHandlers_HandleAdd_BlocksNewCountedSystemAtLimit(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "existing-host",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "existing-host",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"existing-host"},
				},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{ID: "existing", Host: "nas-a.local", APIKey: "a"},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"host":     "nas-b.local",
		"apiKey":   "b",
		"username": "pulse-readonly",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAdd(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("expected TrueNAS add to persist with monitored-system caps retired, got %d instances", len(stored))
	}
}

func TestTrueNASHandlers_HandleAdd_ReturnsUnavailableWhenSupplementalInventoryNotSafe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
	}{
		{
			name:   "unsettled",
			reason: monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryUnsettled,
		},
		{
			name:   "rebuild pending",
			reason: monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryRebuildPending,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTrueNASFeatureForTest(t, true)
			setMockModeForTest(t, false)
			setMaxMonitoredSystemsLicenseForTests(t, 1)

			handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
			bindUnavailableSupplementalUsageProviderForTest(t, monitor, unifiedresources.SourceTrueNAS, tc.reason)

			body := marshalTrueNASRequest(t, map[string]any{
				"name":     "tower",
				"host":     "tower.local",
				"apiKey":   "super-secret",
				"username": "pulse-readonly",
			})
			req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.HandleAdd(rec, req)

			if rec.Code != http.StatusCreated {
				t.Fatalf("expected 201 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
			}

			stored, err := persistence.LoadTrueNASConfig()
			if err != nil {
				t.Fatalf("load truenas config: %v", err)
			}
			if len(stored) != 1 {
				t.Fatalf("expected add to persist with monitored-system caps retired, got %d connections", len(stored))
			}
		})
	}
}

func TestTrueNASHandlers_HandleAdd_DoesNotCountDisabledConnectionAtLimit(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "existing.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "existing.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"existing.local"},
				},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
		"enabled":  false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAdd(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for disabled connection at the limit, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected 1 saved instance, got %d", len(stored))
	}
	if stored[0].Enabled {
		t.Fatalf("expected disabled connection to persist as disabled, got %+v", stored[0])
	}
}

func TestTrueNASHandlers_HandleAdd_AllowsDisabledConnectionWhenUsageUnavailable(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	bindUnavailableSupplementalUsageProviderForTest(
		t,
		monitor,
		unifiedresources.SourceTrueNAS,
		monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryUnsettled,
	)

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
		"enabled":  false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAdd(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for disabled connection while usage is unavailable, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load truenas config: %v", err)
	}
	if len(stored) != 1 || stored[0].Enabled {
		t.Fatalf("expected disabled connection to persist while usage is unavailable, got %+v", stored)
	}
}

func TestTrueNASHandlers_HandleAdd_AllowsCanonicalOverlapAtLimit(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "archive.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"archive.local"},
				},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "archive",
		"host":     "archive.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAdd(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected overlapping TrueNAS add to be allowed at limit, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected overlapping TrueNAS add to persist, got %d instances", len(stored))
	}
}

func TestTrueNASHandlers_HandleList_RedactsSensitiveFields(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "a",
			Name:     "api-key-auth",
			Host:     "nas-a.local",
			APIKey:   "key-a",
			Username: "pulse-readonly",
			UseHTTPS: true,
			Enabled:  true,
		},
		{
			ID:       "b",
			Name:     "password-auth",
			Host:     "nas-b.local",
			Username: "admin",
			Password: "pw-b",
			UseHTTPS: true,
			Enabled:  true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/truenas/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var listed []config.TrueNASInstance
	if err := json.NewDecoder(rec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("expected 2 listed instances, got %d", len(listed))
	}
	if listed[0].APIKey != "********" {
		t.Fatalf("expected API key to be redacted, got %q", listed[0].APIKey)
	}
	if listed[1].Password != "********" {
		t.Fatalf("expected password to be redacted, got %q", listed[1].Password)
	}
}

func TestTrueNASHandlers_HandleList_ReturnsMockConnectionsInMockMode(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, true)

	handler, _, _ := newTrueNASHandlersForTest(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/truenas/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var listed []trueNASConnectionResponse
	if err := json.NewDecoder(rec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("expected 1 mock TrueNAS connection, got %d", len(listed))
	}
	if listed[0].Host != "truenas-main" {
		t.Fatalf("expected mock TrueNAS host truenas-main, got %q", listed[0].Host)
	}
	if !listed[0].MonitorDatasets || !listed[0].MonitorPools || !listed[0].MonitorReplication {
		t.Fatal("mock TrueNAS connection must retain its explicit all-on scope")
	}
	if listed[0].Poll == nil || listed[0].Poll.LastSuccessAt == nil {
		t.Fatalf("expected mock poll summary, got %+v", listed[0].Poll)
	}
	if listed[0].Observed == nil || listed[0].Observed.Systems != 1 || listed[0].Observed.StoragePools == 0 {
		t.Fatalf("expected populated mock observed summary, got %+v", listed[0].Observed)
	}
	if listed[0].Transport == nil ||
		listed[0].Transport.Mode != truenas.TransportJSONRPC ||
		!listed[0].Transport.Connected ||
		!listed[0].Transport.TLS {
		t.Fatalf("expected current mock transport diagnostics, got %+v", listed[0].Transport)
	}
}

func TestTrueNASHandlers_HandleList_IncludesPollAndObservedSummary(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	cfg := &config.Config{DataPath: t.TempDir()}
	handler, persistence, _ := newTrueNASHandlersForTest(t, cfg)
	multiTenant := config.NewMultiTenantPersistence(cfg.DataPath)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2.0/system/info":
			_, _ = w.Write([]byte(`{"hostname":"tower","version":"TrueNAS-SCALE-24.10.2","buildtime":"24.10.2.1","uptime_seconds":86400,"system_serial":"SER-tower"}`))
		case "/api/v2.0/pool":
			_, _ = w.Write([]byte(`[{"id":1,"name":"tank","status":"ONLINE","size":1000,"allocated":400,"free":600}]`))
		case "/api/v2.0/pool/dataset":
			_, _ = w.Write([]byte(`[{"id":"tank/apps","name":"tank/apps","pool":"tank","used":{"rawvalue":"12345","parsed":12345},"available":{"rawvalue":"555","parsed":555},"mountpoint":"/mnt/tank/apps","readonly":{"rawvalue":"off","parsed":false},"mounted":true}]`))
		case "/api/v2.0/disk":
			_, _ = w.Write([]byte(`[{"identifier":"{disk-1}","name":"sda","serial":"SER-A","size":1000000,"model":"Seagate","type":"HDD","pool":"tank","bus":"SATA","rotationrate":7200,"status":"ONLINE"}]`))
		case "/api/v2.0/alert/list":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	connection := trueNASInstanceFromRawURL(t, "tower-1", server.URL, true)
	connection.PollIntervalSecs = 60
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{connection}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	poller := monitoring.NewTrueNASPoller(multiTenant, 50*time.Millisecond, nil)
	poller.Start(context.Background())
	t.Cleanup(poller.Stop)
	handler.getPoller = func(context.Context) *monitoring.TrueNASPoller { return poller }

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		summaries := poller.ConnectionSummaries("default", []config.TrueNASInstance{connection})
		if summary, ok := summaries[connection.ID]; ok && summary.Poll != nil && summary.Poll.LastSuccessAt != nil && summary.Observed != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/truenas/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var listed []trueNASConnectionResponse
	if err := json.NewDecoder(rec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("expected 1 listed instance, got %d", len(listed))
	}
	if listed[0].Poll == nil {
		t.Fatalf("expected poll summary, got nil")
	}
	if listed[0].Poll.IntervalSeconds != 60 {
		t.Fatalf("expected poll interval 60, got %d", listed[0].Poll.IntervalSeconds)
	}
	if listed[0].Poll.LastSuccessAt == nil {
		t.Fatalf("expected last success timestamp in poll summary")
	}
	if listed[0].Observed == nil {
		t.Fatalf("expected observed summary, got nil")
	}
	if listed[0].Observed.Host != "tower" || listed[0].Observed.ResourceID != "tower" {
		t.Fatalf("unexpected observed host summary: %+v", listed[0].Observed)
	}
	if listed[0].Observed.StoragePools != 1 || listed[0].Observed.Datasets != 1 || listed[0].Observed.Disks != 1 {
		t.Fatalf("unexpected observed counts: %+v", listed[0].Observed)
	}
	if listed[0].Transport == nil ||
		listed[0].Transport.Mode != truenas.TransportLegacyREST ||
		listed[0].Transport.ApplianceVersion != "TrueNAS-SCALE-24.10.2" {
		t.Fatalf("unexpected transport diagnostics: %+v", listed[0].Transport)
	}
	encodedTransport, err := json.Marshal(listed[0].Transport)
	if err != nil {
		t.Fatalf("encode transport diagnostics: %v", err)
	}
	if strings.Contains(string(encodedTransport), connection.APIKey) {
		t.Fatalf("transport diagnostics exposed API key: %s", encodedTransport)
	}
}

func TestTrueNASHandlers_HandleDelete_RemovesAndHandlesUnknownID(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)

	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{ID: "alpha", Host: "nas-a.local", APIKey: "a"},
		{ID: "beta", Host: "nas-b.local", APIKey: "b"},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/truenas/connections/alpha", nil)
	deleteRec := httptest.NewRecorder()
	handler.HandleDelete(deleteRec, deleteReq)

	if deleteRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", deleteRec.Code, deleteRec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	if len(stored) != 1 || stored[0].ID != "beta" {
		t.Fatalf("expected only beta to remain, got %+v", stored)
	}

	missingReq := httptest.NewRequest(http.MethodDelete, "/api/truenas/connections/missing", nil)
	missingRec := httptest.NewRecorder()
	handler.HandleDelete(missingRec, missingReq)

	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing ID, got %d: %s", missingRec.Code, missingRec.Body.String())
	}
}

func TestTrueNASHandlers_HandleUpdate_PreservesMaskedSecretsAndReplacesFields(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)

	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:                 "alpha",
			Name:               "old-name",
			Host:               "old.local",
			Port:               443,
			APIKey:             "super-secret",
			Username:           "pulse-readonly",
			UseHTTPS:           true,
			InsecureSkipVerify: false,
			Enabled:            true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"id":                 "ignored-id",
		"name":               "new-name",
		"host":               "OLD.local",
		"port":               443,
		"apiKey":             "********",
		"username":           "pulse-readonly",
		"useHttps":           true,
		"insecureSkipVerify": true,
		"enabled":            true,
	})

	req := httptest.NewRequest(http.MethodPut, "/api/truenas/connections/alpha", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdate(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var updated config.TrueNASInstance
	if err := json.NewDecoder(rec.Body).Decode(&updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updated.ID != "alpha" {
		t.Fatalf("expected path ID to win, got %q", updated.ID)
	}
	if updated.APIKey != "********" {
		t.Fatalf("expected api key to remain redacted, got %q", updated.APIKey)
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected 1 stored instance, got %d", len(stored))
	}
	if stored[0].Host != "OLD.local" || stored[0].Port != 443 {
		t.Fatalf("expected respelled endpoint to persist, got %+v", stored[0])
	}
	if stored[0].APIKey != "super-secret" {
		t.Fatalf("expected masked api key to preserve stored secret, got %q", stored[0].APIKey)
	}
	if !stored[0].InsecureSkipVerify {
		t.Fatalf("expected insecureSkipVerify update to persist")
	}
}

func TestTrueNASHandlers_HandleUpdate_BlocksProjectedNetNewSystemAtLimit(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "alpha",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			UseHTTPS: true,
			Enabled:  true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "archive.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"archive.local"},
				},
			},
		},
	})
	registry.IngestRecords(unifiedresources.SourceTrueNAS, []unifiedresources.IngestRecord{
		{
			SourceID: "system:archive.local",
			Resource: unifiedresources.Resource{
				ID:     "truenas-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive",
				Status: unifiedresources.StatusOnline,
				TrueNAS: &unifiedresources.TrueNASData{
					Hostname: "archive.local",
				},
			},
			Identity: unifiedresources.ResourceIdentity{
				MachineID: "machine-1",
				Hostnames: []string{"archive.local"},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "archive",
		"host":     "backup.local",
		"apiKey":   "new-secret",
		"username": "pulse-readonly",
		"useHttps": true,
		"enabled":  true,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/truenas/connections/alpha", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdate(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load persisted config: %v", err)
	}
	if stored[0].Host != "backup.local" {
		t.Fatalf("expected update to persist with monitored-system caps retired, got %+v", stored[0])
	}
}

func TestTrueNASHandlers_HandleUpdate_ReturnsUnavailableWhenSupplementalInventoryNotSafe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
	}{
		{
			name:   "unsettled",
			reason: monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryUnsettled,
		},
		{
			name:   "rebuild pending",
			reason: monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryRebuildPending,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTrueNASFeatureForTest(t, true)
			setMockModeForTest(t, false)
			setMaxMonitoredSystemsLicenseForTests(t, 1)

			handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
			bindUnavailableSupplementalUsageProviderForTest(t, monitor, unifiedresources.SourceTrueNAS, tc.reason)
			if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
				{
					ID:       "alpha",
					Name:     "archive",
					Host:     "archive.local",
					APIKey:   "super-secret",
					Username: "pulse-readonly",
					UseHTTPS: true,
					Enabled:  true,
				},
			}); err != nil {
				t.Fatalf("seed truenas config: %v", err)
			}

			body := marshalTrueNASRequest(t, map[string]any{
				"name":     "archive",
				"host":     "backup.local",
				"apiKey":   "new-secret",
				"username": "pulse-readonly",
				"useHttps": true,
				"enabled":  true,
			})
			req := httptest.NewRequest(http.MethodPut, "/api/truenas/connections/alpha", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.HandleUpdate(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
			}

			stored, err := persistence.LoadTrueNASConfig()
			if err != nil {
				t.Fatalf("load truenas config: %v", err)
			}
			if len(stored) != 1 || stored[0].Host != "backup.local" {
				t.Fatalf("expected update to persist with monitored-system caps retired, got %+v", stored)
			}
		})
	}
}

func TestTrueNASHandlers_HandleUpdate_AllowsDisablingConnectionWhenUsageUnavailable(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	bindUnavailableSupplementalUsageProviderForTest(
		t,
		monitor,
		unifiedresources.SourceTrueNAS,
		monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryRebuildPending,
	)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "alpha",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			UseHTTPS: true,
			Enabled:  true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "archive",
		"host":     "backup.local",
		"apiKey":   "new-secret",
		"username": "pulse-readonly",
		"useHttps": true,
		"enabled":  false,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/truenas/connections/alpha", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdate(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 while disabling with unavailable usage, got %d: %s", rec.Code, rec.Body.String())
	}

	stored, err := persistence.LoadTrueNASConfig()
	if err != nil {
		t.Fatalf("load truenas config: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("expected 1 stored connection, got %d", len(stored))
	}
	if stored[0].Enabled {
		t.Fatalf("expected stored connection to become disabled, got %+v", stored[0])
	}
	if stored[0].Host != "backup.local" {
		t.Fatalf("expected disabled update to persist other edits, got %+v", stored[0])
	}
}

func TestTrueNASHandlers_HandleUpdate_UnknownID(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)

	handler, _, _ := newTrueNASHandlersForTest(t, nil)

	body := marshalTrueNASRequest(t, map[string]any{
		"host":     "missing.local",
		"apiKey":   "secret",
		"username": "pulse-readonly",
	})

	req := httptest.NewRequest(http.MethodPut, "/api/truenas/connections/missing", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdate(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestTrueNASHandlers_HandleTestConnection_SuccessAndFailure(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, _, _ := newTrueNASHandlersForTest(t, nil)
	var gotConfig truenas.ClientConfig
	handler.newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) {
		gotConfig = cfg
		return &fakeTrueNASClient{}, nil
	}

	successBody := marshalTrueNASRequest(t, map[string]any{
		"host":     "nas.local",
		"port":     80,
		"useHttps": false,
		"apiKey":   "key",
		"username": "pulse-readonly",
	})
	successReq := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/test", bytes.NewReader(successBody))
	successRec := httptest.NewRecorder()
	handler.HandleTestConnection(successRec, successReq)

	if successRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", successRec.Code, successRec.Body.String())
	}
	if gotConfig.Host != "nas.local" || gotConfig.Port != 80 || gotConfig.UseHTTPS {
		t.Fatalf("unexpected client config: %+v", gotConfig)
	}

	// For invalid hosts, rely on the real TrueNAS client constructor so we exercise the
	// same endpoint parsing and validation logic as production.
	handler.newClient = nil

	failureBody := marshalTrueNASRequest(t, map[string]any{
		"host":     "http://127.0.0.1:65536",
		"apiKey":   "key",
		"username": "pulse-readonly",
	})
	failureReq := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/test", bytes.NewReader(failureBody))
	failureRec := httptest.NewRecorder()
	handler.HandleTestConnection(failureRec, failureReq)

	if failureRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad host, got %d: %s", failureRec.Code, failureRec.Body.String())
	}

	handler.newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) {
		return &fakeTrueNASClient{
			testConnection: func(context.Context) error { return errors.New("boom") },
		}, nil
	}
	errorBody := marshalTrueNASRequest(t, map[string]any{
		"host":     "nas.local",
		"port":     80,
		"apiKey":   "key",
		"username": "pulse-readonly",
	})
	errorReq := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/test", bytes.NewReader(errorBody))
	errorRec := httptest.NewRecorder()
	handler.HandleTestConnection(errorRec, errorReq)

	if errorRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for failing connection, got %d: %s", errorRec.Code, errorRec.Body.String())
	}
}

func TestTrueNASHandlers_HandleTestSavedConnection_UsesStoredLegacyAPIKey(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	connection := config.TrueNASInstance{
		ID:                 "conn-1",
		Name:               "tower",
		Host:               "truenas.local",
		Port:               443,
		APIKey:             "super-secret",
		UseHTTPS:           true,
		InsecureSkipVerify: false,
		Enabled:            true,
	}
	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{connection}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}
	poller := monitoring.NewTrueNASPoller(nil, time.Second, nil)
	handler.getPoller = func(context.Context) *monitoring.TrueNASPoller { return poller }

	var gotConfig truenas.ClientConfig
	handler.newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) {
		gotConfig = cfg
		return &fakeTrueNASClient{}, nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestSavedConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotConfig.Host != "truenas.local" || gotConfig.APIKey != "super-secret" || gotConfig.Username != "" || !gotConfig.UseHTTPS {
		t.Fatalf("unexpected saved client config: %+v", gotConfig)
	}
	summary := poller.ConnectionSummaries("default", []config.TrueNASInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastSuccessAt != nil || summary.Poll.LastAttemptAt != nil || summary.Observed != nil {
		t.Fatalf("a successful legacy-key probe must not invent runtime polling evidence, got %+v", summary)
	}

	missingReq := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/missing/test", nil)
	missingRec := httptest.NewRecorder()
	handler.HandleTestSavedConnection(missingRec, missingReq)

	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing saved connection, got %d: %s", missingRec.Code, missingRec.Body.String())
	}
}

func TestTrueNASHandlers_HandlePreviewConnection_ReturnsCanonicalImpact(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, _, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "tower.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "tower.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"tower.local"},
				},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var preview MonitoredSystemLedgerPreviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&preview); err != nil {
		t.Fatalf("decode preview response: %v", err)
	}
	if preview.CurrentCount != 1 || preview.ProjectedCount != 1 || preview.AdditionalCount != 0 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}
	if preview.Effect != "attaches_existing" {
		t.Fatalf("Effect = %q, want attaches_existing", preview.Effect)
	}
	if len(preview.CurrentSystems) != 1 || len(preview.ProjectedSystems) != 1 {
		t.Fatalf("unexpected affected systems: %+v", preview)
	}
}

func TestTrueNASHandlers_HandlePreviewConnection_ReturnsNoChangeForDisabledConnection(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, _, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "tower.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "tower.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"tower.local"},
				},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
		"enabled":  false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var preview MonitoredSystemLedgerPreviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&preview); err != nil {
		t.Fatalf("decode preview response: %v", err)
	}
	if preview.CurrentCount != 1 || preview.ProjectedCount != 1 || preview.AdditionalCount != 0 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}
	if preview.Effect != "no_change" {
		t.Fatalf("Effect = %q, want no_change", preview.Effect)
	}
	if len(preview.CurrentSystems) != 0 || len(preview.ProjectedSystems) != 0 {
		t.Fatalf("disabled add should not surface affected systems, got %+v", preview)
	}
}

func TestTrueNASHandlers_HandlePreviewConnection_ReturnsUnavailableWhenSupplementalInventoryUnsettled(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, _, monitor := newTrueNASHandlersForTest(t, nil)
	provider := newTestSupplementalUsageProvider(unifiedresources.SourceTrueNAS)
	bindTestSupplementalUsageProvider(monitor, unifiedresources.SourceTrueNAS, provider)

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewConnection(rec, req)

	assertMonitoredSystemUsageUnavailableReason(t, rec, monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryUnsettled)
}

func TestTrueNASHandlers_HandlePreviewConnection_ReturnsUnavailableWhenSupplementalInventoryRebuildPending(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, _, monitor := newTrueNASHandlersForTest(t, nil)
	provider := newTestSupplementalUsageProvider(unifiedresources.SourceTrueNAS)
	bindTestSupplementalUsageProvider(monitor, unifiedresources.SourceTrueNAS, provider)
	provider.settleAtWithRecords(time.Now().UTC().Add(time.Minute), nil)

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "tower",
		"host":     "tower.local",
		"apiKey":   "super-secret",
		"username": "pulse-readonly",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewConnection(rec, req)

	assertMonitoredSystemUsageUnavailableReason(t, rec, monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryRebuildPending)
}

func TestTrueNASHandlers_HandlePreviewSavedConnection_UsesReplacementProjection(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "archive.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"archive.local"},
				},
			},
		},
	})
	registry.IngestRecords(unifiedresources.SourceTrueNAS, []unifiedresources.IngestRecord{
		{
			SourceID: "system:archive.local",
			Resource: unifiedresources.Resource{
				ID:     "truenas-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive",
				Status: unifiedresources.StatusOnline,
				TrueNAS: &unifiedresources.TrueNASData{
					Hostname: "archive.local",
				},
			},
			Identity: unifiedresources.ResourceIdentity{
				MachineID: "machine-1",
				Hostnames: []string{"archive.local"},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "conn-1",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			Enabled:  true,
			UseHTTPS: true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "backup",
		"host":     "backup.local",
		"apiKey":   "new-secret",
		"username": "pulse-readonly",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewSavedConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var preview MonitoredSystemLedgerPreviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&preview); err != nil {
		t.Fatalf("decode preview response: %v", err)
	}
	if preview.ProjectedCount != 2 || preview.AdditionalCount != 1 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}
	if preview.Effect != "splits_existing" {
		t.Fatalf("Effect = %q, want splits_existing", preview.Effect)
	}
}

func TestTrueNASHandlers_HandlePreviewSavedConnection_ReturnsRemovalForDisabledConnection(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceTrueNAS, []unifiedresources.IngestRecord{
		{
			SourceID: "system:archive.local",
			Resource: unifiedresources.Resource{
				ID:     "truenas-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "archive",
				Status: unifiedresources.StatusOnline,
				TrueNAS: &unifiedresources.TrueNASData{
					Hostname: "archive.local",
				},
			},
			Identity: unifiedresources.ResourceIdentity{
				Hostnames: []string{"archive.local"},
			},
		},
	})
	setUnexportedField(t, monitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "conn-1",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			Enabled:  true,
			UseHTTPS: true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"name":     "archive",
		"host":     "archive.local",
		"apiKey":   "********",
		"username": "pulse-readonly",
		"enabled":  false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/preview", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandlePreviewSavedConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var preview MonitoredSystemLedgerPreviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&preview); err != nil {
		t.Fatalf("decode preview response: %v", err)
	}
	if preview.CurrentCount != 1 || preview.ProjectedCount != 0 || preview.AdditionalCount != 0 {
		t.Fatalf("unexpected preview counts: %+v", preview)
	}
	if preview.Effect != "removes_existing" {
		t.Fatalf("Effect = %q, want removes_existing", preview.Effect)
	}
	if len(preview.CurrentSystems) != 1 {
		t.Fatalf("len(CurrentSystems) = %d, want 1", len(preview.CurrentSystems))
	}
	if len(preview.ProjectedSystems) != 0 {
		t.Fatalf("len(ProjectedSystems) = %d, want 0", len(preview.ProjectedSystems))
	}
}

func TestTrueNASHandlers_HandlePreviewSavedConnection_ReturnsUnavailableWhenSupplementalInventoryUnsettled(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	provider := newTestSupplementalUsageProvider(unifiedresources.SourceTrueNAS)
	bindTestSupplementalUsageProvider(monitor, unifiedresources.SourceTrueNAS, provider)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "conn-1",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			Enabled:  true,
			UseHTTPS: true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/preview", nil)
	rec := httptest.NewRecorder()
	handler.HandlePreviewSavedConnection(rec, req)

	assertMonitoredSystemUsageUnavailableReason(t, rec, monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryUnsettled)
}

func TestTrueNASHandlers_HandlePreviewSavedConnection_ReturnsUnavailableWhenSupplementalInventoryRebuildPending(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, monitor := newTrueNASHandlersForTest(t, nil)
	provider := newTestSupplementalUsageProvider(unifiedresources.SourceTrueNAS)
	bindTestSupplementalUsageProvider(monitor, unifiedresources.SourceTrueNAS, provider)
	provider.settleAtWithRecords(time.Now().UTC().Add(time.Minute), nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:       "conn-1",
			Name:     "archive",
			Host:     "archive.local",
			APIKey:   "super-secret",
			Username: "pulse-readonly",
			Enabled:  true,
			UseHTTPS: true,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/preview", nil)
	rec := httptest.NewRecorder()
	handler.HandlePreviewSavedConnection(rec, req)

	assertMonitoredSystemUsageUnavailableReason(t, rec, monitoring.MonitoredSystemUsageUnavailableSupplementalInventoryRebuildPending)
}

func TestTrueNASHandlers_HandleTestSavedConnection_FailureDoesNotInventPollAttempt(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	connection := config.TrueNASInstance{
		ID:                 "conn-1",
		Name:               "tower",
		Host:               "truenas.local",
		Port:               443,
		APIKey:             "super-secret",
		Username:           "pulse-readonly",
		UseHTTPS:           true,
		InsecureSkipVerify: false,
		Enabled:            true,
	}
	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{connection}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}
	poller := monitoring.NewTrueNASPoller(nil, time.Second, nil)
	handler.getPoller = func(context.Context) *monitoring.TrueNASPoller { return poller }
	handler.newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) {
		return &fakeTrueNASClient{
			testConnection: func(context.Context) error { return errors.New("authentication failed") },
		}, nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/truenas/connections/conn-1/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestSavedConnection(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	summary := poller.ConnectionSummaries("default", []config.TrueNASInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastError != nil || summary.Poll.LastAttemptAt != nil || summary.Poll.LastSuccessAt != nil {
		t.Fatalf("a separate failed probe must not invent a runtime poll attempt, got %+v", summary.Poll)
	}
	if !strings.Contains(rec.Body.String(), "authentication failed") {
		t.Fatalf("expected probe failure in its own response, got %s", rec.Body.String())
	}
}

func TestTrueNASHandlers_HandleTestSavedConnection_MergesEditedPayloadWithStoredSecrets(t *testing.T) {
	setTrueNASFeatureForTest(t, true)

	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{
			ID:                 "conn-1",
			Name:               "tower",
			Host:               "truenas.local",
			Port:               443,
			APIKey:             "super-secret",
			Username:           "pulse-readonly",
			UseHTTPS:           true,
			InsecureSkipVerify: false,
			Fingerprint:        "sha256:old",
			Enabled:            true,
			PollIntervalSecs:   60,
		},
	}); err != nil {
		t.Fatalf("seed truenas config: %v", err)
	}

	var gotConfig truenas.ClientConfig
	handler.newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) {
		gotConfig = cfg
		return &fakeTrueNASClient{}, nil
	}

	body := marshalTrueNASRequest(t, map[string]any{
		"name":                "Tower Edited",
		"host":                "https://TrueNAS.local/",
		"port":                443,
		"apiKey":              "********",
		"username":            "pulse-readonly",
		"useHttps":            true,
		"insecureSkipVerify":  true,
		"fingerprint":         "sha256:new",
		"enabled":             true,
		"pollIntervalSeconds": 120,
	})
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/truenas/connections/conn-1/test",
		bytes.NewReader(body),
	)
	rec := httptest.NewRecorder()
	handler.HandleTestSavedConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotConfig.Host != "https://TrueNAS.local/" {
		t.Fatalf("expected respelled host, got %+v", gotConfig)
	}
	if gotConfig.Port != 443 {
		t.Fatalf("expected unchanged port, got %+v", gotConfig)
	}
	if gotConfig.APIKey != "super-secret" {
		t.Fatalf("expected stored API key to be reused, got %+v", gotConfig)
	}
	if !gotConfig.InsecureSkipVerify || gotConfig.Fingerprint != "sha256:new" {
		t.Fatalf("expected edited TLS settings, got %+v", gotConfig)
	}
}

func newTrueNASHandlersForTest(t *testing.T, cfg *config.Config) (*TrueNASHandlers, *config.ConfigPersistence, *monitoring.Monitor) {
	t.Helper()

	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.DataPath == "" {
		cfg.DataPath = t.TempDir()
	}

	persistence := config.NewConfigPersistence(cfg.DataPath)
	mon, _, _ := newTestMonitor(t)

	handler := &TrueNASHandlers{
		getPersistence: func(context.Context) *config.ConfigPersistence { return persistence },
		getConfig:      func(context.Context) *config.Config { return cfg },
		getMonitor:     func(context.Context) *monitoring.Monitor { return mon },
	}

	return handler, persistence, mon
}

func setTrueNASFeatureForTest(t *testing.T, enabled bool) {
	t.Helper()
	previous := truenas.IsFeatureEnabled()
	truenas.SetFeatureEnabled(enabled)
	t.Cleanup(func() {
		truenas.SetFeatureEnabled(previous)
	})
}

func marshalTrueNASRequest(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	return body
}

func trueNASInstanceFromRawURL(t *testing.T, id string, rawURL string, enabled bool) config.TrueNASInstance {
	t.Helper()

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", rawURL, err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatalf("parse port from %q: %v", rawURL, err)
	}

	return config.TrueNASInstance{
		ID:                 id,
		Name:               "connection-" + id,
		Host:               parsed.Hostname(),
		Port:               port,
		APIKey:             "test-api-key",
		Username:           "pulse-readonly",
		UseHTTPS:           strings.EqualFold(parsed.Scheme, "https"),
		Enabled:            enabled,
		PollIntervalSecs:   60,
		MonitorDatasets:    true,
		MonitorPools:       true,
		MonitorReplication: true,
	}
}

// This is an API + real client + periodic poller fixture, not native appliance
// acceptance or attribution of either operator's #2382 installation.
func TestTrueNASHandlers_SavedProbeAndPollingSurviveUnrelatedMetadata(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	for _, tc := range []struct{ name, metadataDir, body string }{
		{name: "default_empty_id", body: `{}`},
		{name: "default_foreign_id", body: `{"id":"metadata-redirect"}`},
		{name: "unrelated_corrupt_metadata", metadataDir: "orgs/broken-peer", body: `{broken`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{DataPath: t.TempDir()}
			handler, persistence, _ := newTrueNASHandlersForTest(t, cfg)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v2.0/system/info":
					_, _ = w.Write([]byte(`{"hostname":"fixture-nas","version":"TrueNAS-SCALE-24.10.2","system_serial":"FIXTURE-NAS"}`))
				case "/api/v2.0/pool", "/api/v2.0/pool/dataset", "/api/v2.0/disk", "/api/v2.0/alert/list":
					_, _ = w.Write([]byte(`[]`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			connection := trueNASInstanceFromRawURL(t, "fixture-saved-id", server.URL, true)
			if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{connection}); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cfg.DataPath, tc.metadataDir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "org.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			poller := monitoring.NewTrueNASPoller(config.NewMultiTenantPersistence(cfg.DataPath), 50*time.Millisecond, nil)
			handler.getPoller = func(context.Context) *monitoring.TrueNASPoller { return poller }
			probe := httptest.NewRecorder()
			handler.HandleTestSavedConnection(probe, httptest.NewRequest(http.MethodPost, "/api/truenas/connections/fixture-saved-id/test", nil))
			if probe.Code != http.StatusOK {
				t.Fatalf("saved probe status = %d: %s", probe.Code, probe.Body.String())
			}
			before := poller.ConnectionSummaries("default", []config.TrueNASInstance{connection})[connection.ID]
			if before.Poll.LastSuccessAt != nil || before.Observed != nil || before.Transport != nil {
				t.Fatal("standalone saved probe manufactured runtime evidence")
			}
			poller.Start(context.Background())
			t.Cleanup(poller.Stop)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				summary := poller.ConnectionSummaries("default", []config.TrueNASInstance{connection})[connection.ID]
				if summary.Poll.LastSuccessAt != nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			listed := httptest.NewRecorder()
			handler.HandleList(listed, httptest.NewRequest(http.MethodGet, "/api/truenas/connections", nil))
			var records []trueNASConnectionResponse
			if listed.Code != http.StatusOK || json.Unmarshal(listed.Body.Bytes(), &records) != nil || len(records) != 1 {
				t.Fatalf("invalid list response: %d %s", listed.Code, listed.Body.String())
			}
			result := records[0]
			if result.Poll == nil || result.Poll.IntervalSeconds != 60 || result.Poll.LastSuccessAt == nil ||
				result.Observed == nil || result.Observed.Host != "fixture-nas" || result.Transport == nil || !result.Transport.Connected {
				t.Fatalf("API did not expose actual saved polling: %s", listed.Body.String())
			}
			if result.APIKey != "********" || strings.Contains(listed.Body.String(), connection.APIKey) {
				t.Fatal("connected runtime summary disclosed stored credentials")
			}
		})
	}
}

func TestTrueNASConnectionTestErrorOmitsTheResolver(t *testing.T) {
	err := fmt.Errorf("dial: %w", &net.DNSError{Err: "no such host", Name: "nas.example", Server: "10.0.0.53:53", IsNotFound: true})
	got := trueNASConnectionTestError(err)
	if strings.Contains(got, "10.0.0.53") || !strings.Contains(got, "nas.example") || !strings.Contains(got, "no such host") {
		t.Fatalf("message = %q", got)
	}
}
