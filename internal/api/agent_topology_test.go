package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type topologyTenantStateProvider struct {
	byOrg map[string][]unified.Resource
	ts    time.Time
}

func (p topologyTenantStateProvider) UnifiedReadStateForTenant(orgID string) unified.ReadState {
	return nil
}

func (p topologyTenantStateProvider) UnifiedResourceSnapshotForTenant(orgID string) ([]unified.Resource, time.Time) {
	return p.byOrg[orgID], p.ts
}

func (p topologyTenantStateProvider) UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceForTenant(orgID string) ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration, bool, bool) {
	res, ok := p.byOrg[orgID]
	return res, p.ts, nil, mock.IsMockEnabled(), ok
}

func TestHandleAgentTopology_ReturnsGraphAndFilters(t *testing.T) {
	hostID := "pve:node:pve1"
	vmID := "pve:qemu:101"
	dbID := "docker:container:postgres"

	h, _, _ := fleetFixtureHandlers(t, []unified.Resource{
		{
			ID:         hostID,
			Type:       unified.ResourceTypeAgent,
			Technology: "proxmox",
			Name:       "pve1",
			Status:     unified.StatusOnline,
			Proxmox:    &unified.ProxmoxData{NodeName: "pve1"},
			Agent: &unified.AgentData{
				Hostname: "pve1",
				NetworkInterfaces: []unified.NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.10.0.10/24"}},
				},
			},
		},
		{
			ID:         vmID,
			Type:       unified.ResourceTypeVM,
			Technology: "proxmox",
			Name:       "app-vm",
			Status:     unified.StatusOnline,
			ParentID:   &hostID,
			Proxmox: &unified.ProxmoxData{
				NetworkInterfaces: []unified.NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.10.20.5"}},
				},
			},
			Relationships: []unified.ResourceRelationship{
				{
					SourceID:   vmID,
					TargetID:   dbID,
					Type:       unified.RelCommunicatesWith,
					Confidence: 0.9,
					Active:     true,
					Discoverer: "host_socket_table",
					Metadata:   map[string]any{"ports": []int{5432}},
				},
			},
		},
		{
			ID:         dbID,
			Type:       unified.ResourceTypeAppContainer,
			Technology: "docker",
			Name:       "postgres",
			Status:     unified.StatusOnline,
			Docker:     &unified.DockerData{Image: "postgres:16"},
		},
	})

	// Full topology read.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/agent/topology", nil)
	h.HandleTopology(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var snap unified.TopologySnapshot
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode topology: %v", err)
	}
	if snap.Summary.NodeCount != 3 {
		t.Fatalf("NodeCount = %d, want 3; body=%+v", snap.Summary.NodeCount, snap)
	}
	if snap.Summary.EdgeCount < 2 {
		t.Fatalf("expected at least 2 edges (runs_on + communicates_with), got %d", snap.Summary.EdgeCount)
	}
	for _, node := range snap.Nodes {
		if node.Health == nil || node.Health.Verdict == "" {
			t.Fatalf("expected node %q to include attached Health verdict, got %+v", node.ID, node.Health)
		}
	}

	// Limit query param caps nodes and flags truncation.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/agent/topology?limit=2", nil)
	h.HandleTopology(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("limit status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var limSnap unified.TopologySnapshot
	if err := json.NewDecoder(rec.Body).Decode(&limSnap); err != nil {
		t.Fatalf("decode limited topology: %v", err)
	}
	if !limSnap.Summary.Truncated || limSnap.Summary.NodeCount != 2 {
		t.Fatalf("expected truncated 2-node topology, got %+v", limSnap.Summary)
	}

	// Focus resource neighborhood + anonymize.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/agent/topology?resourceId="+vmID+"&anonymize=true", nil)
	h.HandleTopology(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("focus status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "pve1") || strings.Contains(rec.Body.String(), "10.10.0.10") {
		t.Fatalf("anonymized topology response leaked host/IP: %s", rec.Body.String())
	}

	// Unknown focus resource returns structured 404 resource_not_found.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/agent/topology?resourceId=missing:node", nil)
	h.HandleTopology(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown resource status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
	env, ok := agentcapabilities.DecodeErrorEnvelope(rec.Body.Bytes())
	if !ok || env.Error != agentcapabilities.AgentErrCodeResourceNotFound {
		t.Fatalf("expected resource_not_found envelope, got %s", rec.Body.String())
	}

	// Invalid filters return 400.
	for _, query := range []string{"anonymize=maybe", "summaryOnly=nope", "limit=0", "limit=abc"} {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/agent/topology?"+query, nil)
		h.HandleTopology(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("query %q status = %d, want 400", query, rec.Code)
		}
	}

	// Non-GET rejected with 405.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/agent/topology", nil)
	h.HandleTopology(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
}

func TestRouterTopologyAuthorizationAndOrgIsolation(t *testing.T) {
	const endpoint = "/api/agent/topology"

	for _, tc := range []struct {
		name, token, scope string
		status             int
	}{
		{name: "anonymous", status: http.StatusUnauthorized},
		{name: "insufficient scope", token: "topo-agent-token.12345678", scope: config.ScopeAgentReport, status: http.StatusForbidden},
		{name: "monitoring read", token: "topo-read-token.12345678", scope: config.ScopeMonitoringRead, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestConfigWithTokens(t, newTokenRecord(t, "configured-token.12345678", []string{config.ScopeMonitoringRead}, nil))
			if tc.token != "" {
				cfg = newTestConfigWithTokens(t, newTokenRecord(t, tc.token, []string{tc.scope}, nil))
			}
			router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
			req := httptest.NewRequest(http.MethodGet, endpoint, nil)
			if tc.token != "" {
				req.Header.Set("X-API-Token", tc.token)
			}
			w := httptest.NewRecorder()
			router.Handler().ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.status, w.Body.String())
			}
		})
	}

	// Multi-organization isolation through the real router: org-bound token for
	// org-a only sees org-a resources, and focusing on org-b's resource returns
	// the exact same 404 resource_not_found envelope as an unknown ID.
	t.Run("cross-org isolation via router", func(t *testing.T) {
		t.Setenv("PULSE_DEV", "true")
		wasMT := IsMultiTenantEnabled()
		SetMultiTenantEnabled(true)
		t.Cleanup(func() { SetMultiTenantEnabled(wasMT) })

		orgARes := []unified.Resource{{ID: "org-a:vm:1", Type: unified.ResourceTypeVM, Name: "alpha-vm", Status: unified.StatusOnline}}
		orgBRes := []unified.Resource{{ID: "org-b:vm:2", Type: unified.ResourceTypeVM, Name: "beta-vm", Status: unified.StatusOnline}}

		tokA := newTokenRecord(t, "orga-topo-token.12345678", []string{config.ScopeMonitoringRead}, nil)
		tokA.OrgIDs = []string{"org-a"}
		tokB := newTokenRecord(t, "orgb-topo-token.12345678", []string{config.ScopeMonitoringRead}, nil)
		tokB.OrgIDs = []string{"org-b"}

		cfg := newTestConfigWithTokens(t, tokA, tokB)
		cfg.TelemetryEnabled = true
		mtp := config.NewMultiTenantPersistence(cfg.DataPath)
		if err := mtp.SaveOrganization(&models.Organization{ID: "org-a", DisplayName: "ORG-A"}); err != nil {
			t.Fatalf("save org-a: %v", err)
		}
		if err := mtp.SaveOrganization(&models.Organization{ID: "org-b", DisplayName: "ORG-B"}); err != nil {
			t.Fatalf("save org-b: %v", err)
		}
		router := newMultiTenantRouter(t, cfg)
		mtm := &monitoring.MultiTenantMonitor{}
		setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{
			"org-a": monitorWithNode(t, "org-a-node", 0.5),
			"org-b": monitorWithNode(t, "org-b-node", 0.5),
		})
		router.mtMonitor = mtm
		router.resourceHandlers.SetTenantStateProvider(topologyTenantStateProvider{
			byOrg: map[string][]unified.Resource{
				"org-a": orgARes,
				"org-b": orgBRes,
			},
			ts: time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC),
		})

		call := func(orgHeader, token, query string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, endpoint+query, nil)
			req.Header.Set("X-Pulse-Org-ID", orgHeader)
			req.Header.Set("X-API-Token", token)
			router.Handler().ServeHTTP(rec, req)
			return rec
		}

		prevMock := mock.IsMockEnabled()
		setMockEnabledForTest(t, false)
		t.Cleanup(func() { setMockEnabledForTest(t, prevMock) })
		day1 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		router.topologyNow = func() time.Time { return day1 }
		recA := call("org-a", "orga-topo-token.12345678", "?resourceId=org-a:vm:1")
		if recA.Code != http.StatusOK {
			t.Fatalf("org-a own resource status = %d, want 200; body=%s", recA.Code, recA.Body.String())
		}
		if strings.Contains(recA.Body.String(), "beta-vm") {
			t.Fatalf("org-a topology leaked org-b resource: %s", recA.Body.String())
		}

		crossRec := call("org-a", "orga-topo-token.12345678", "?resourceId=org-b:vm:2")
		unknownRec := call("org-a", "orga-topo-token.12345678", "?resourceId=nonexistent:vm:999")
		if crossRec.Code != http.StatusNotFound || unknownRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-org (%d) and unknown (%d)", crossRec.Code, unknownRec.Code)
		}
		if crossRec.Body.String() != unknownRec.Body.String() {
			t.Fatalf("cross-org 404 body %q differs from unknown 404 body %q", crossRec.Body.String(), unknownRec.Body.String())
		}

		// Wait for day 1's async post-write observer before advancing the test clock.
		router.WaitTopologyObservers()
		// Advance the injected clock to a new UTC day and repeat both 404s so
		// same-day deduplication cannot mask a rejected request recording a day.
		day2 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		router.topologyNow = func() time.Time { return day2 }
		if rec := call("org-a", "orga-topo-token.12345678", "?resourceId=org-b:vm:2"); rec.Code != http.StatusNotFound {
			t.Fatalf("day2 cross-org status = %d, want 404", rec.Code)
		}
		if rec := call("org-a", "orga-topo-token.12345678", "?resourceId=nonexistent:vm:999"); rec.Code != http.StatusNotFound {
			t.Fatalf("day2 unknown status = %d, want 404", rec.Code)
		}

		// Only the earlier 200 OK org-a read should have recorded one root day,
		// and no topology tally file should exist inside org-a's tenant dir.
		var rootSnap telemetry.Snapshot
		router.ApplyInfrastructureMapTelemetrySnapshot(&rootSnap, day2)
		if !rootSnap.InfrastructureMapTopologyTelemetryAvailable || rootSnap.InfrastructureMapTopologyReadDays30d != 1 {
			t.Fatalf("cross-org read root topology snapshot = %+v, want avail=true read=1", rootSnap)
		}
		if router.multiTenant == nil {
			t.Fatalf("expected multiTenant persistence on cross-org router")
		}
		orgAP, err := router.multiTenant.GetPersistence("org-a")
		if err != nil || orgAP == nil {
			t.Fatalf("GetPersistence(org-a) = %v, %v", orgAP, err)
		}
		if _, err := orgAP.LoadInfrastructureMapTopologyTally(); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected no topology tally file in org-a dir, got err = %v", err)
		}
	})
}

func TestHandleAgentTopology_RejectsAmbiguousAndMalformedQueryParams(t *testing.T) {
	h, _, _ := fleetFixtureHandlers(t, []unified.Resource{
		{
			ID:       "pve:node:secret-prod-01",
			Type:     unified.ResourceTypeAgent,
			Name:     "secret-prod-01.corp.lan",
			Status:   unified.StatusOnline,
			Identity: unified.ResourceIdentity{IPAddresses: []string{"10.88.77.66"}},
		},
	})

	badQueries := []string{
		"?anonymize",
		"?anonymize=",
		"?anonymise=true",
		"?secret-host.corp.lan=1",
		"?anonymize=false&anonymize=true",
		"?anonymize=true&anonymize=false",
		"?anonymize=%zz",
		"?summaryOnly=",
		"?summaryOnly=true&summaryOnly=false",
		"?limit=",
		"?limit=10&limit=20",
		"?platform=proxmox&platform=docker",
	}
	for _, q := range badQueries {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, agentcapabilities.TopologyCapabilityPath+q, nil)
		h.HandleTopology(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("query %q status = %d, want 400; body=%s", q, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if strings.Contains(body, "secret-prod-01") || strings.Contains(body, "10.88.77.66") || strings.Contains(body, "secret-host.corp.lan") || strings.Contains(body, "\"nodes\"") {
			t.Errorf("query %q leaked topology data or raw parameter in 400 response: %s", q, body)
		}
	}
}
