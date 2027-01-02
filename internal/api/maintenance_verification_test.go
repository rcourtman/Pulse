package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/maintenancesentinel"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func newMaintenanceVerificationFixture(t *testing.T) (*MaintenanceVerificationHandlers, unified.ResourceStore) {
	t.Helper()
	rh := NewResourceHandlers(&config.Config{DataPath: t.TempDir()})
	store, err := rh.getStore("default")
	if err != nil {
		t.Fatalf("get store: %v", err)
	}
	providers := maintenancesentinel.Providers{
		Stores: func(orgID string) (unified.ResourceStore, error) {
			return rh.getStore(orgID)
		},
		Now: func() time.Time { return time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC) },
	}
	sentinel, err := maintenancesentinel.New(maintenancesentinel.Config{OrgID: "default"}, providers)
	if err != nil {
		t.Fatalf("new sentinel: %v", err)
	}
	return NewMaintenanceVerificationHandlers(rh, sentinel), store
}

func withDefaultOrg(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "default"))
}

func seedMaintenanceWindow(t *testing.T, store unified.ResourceStore, canonicalID string, start, end time.Time) {
	t.Helper()
	if err := store.SetResourceOperatorState(unified.ResourceOperatorState{
		CanonicalID:        canonicalID,
		MaintenanceStartAt: &start,
		MaintenanceEndAt:   &end,
		SetAt:              start,
		SetBy:              "operator",
	}); err != nil {
		t.Fatalf("seed operator state: %v", err)
	}
}

func TestMaintenanceVerification_HandleListForResource_Empty(t *testing.T) {
	t.Parallel()
	h, _ := newMaintenanceVerificationFixture(t)
	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(http.MethodGet, "/api/resources/vm:101/maintenance-verifications", nil))
	h.HandleListForResource(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data []maintenanceVerificationReportAPI `json:"data"`
		Meta struct {
			ResourceID string `json:"resourceId"`
			Limit      int    `json:"limit"`
			Total      int    `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse body: %v", err)
	}
	if resp.Meta.ResourceID != "vm:101" || resp.Meta.Total != 0 || resp.Meta.Limit != 25 {
		t.Fatalf("meta = %+v", resp.Meta)
	}
}

func TestMaintenanceVerification_RerunWritesReport(t *testing.T) {
	t.Parallel()
	h, store := newMaintenanceVerificationFixture(t)
	now := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)
	seedMaintenanceWindow(t, store, "vm:101", now.Add(-time.Hour), now.Add(-15*time.Minute))

	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil))
	h.HandleRerun(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rerun status = %d body=%s", rec.Code, rec.Body.String())
	}
	var report maintenanceVerificationReportAPI
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if report.ResourceID != "vm:101" {
		t.Fatalf("resource id = %q", report.ResourceID)
	}
	if report.Status == "" {
		t.Fatalf("status must be set")
	}

	// Confirm the report landed in the store.
	reports, err := store.ListLoopReportsForResource(unified.LoopReportTypeMaintenanceVerification, "vm:101", 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 report after rerun, got %d", len(reports))
	}
}

func TestMaintenanceVerification_RerunIsScopedToRequestOrg(t *testing.T) {
	t.Parallel()
	h, defaultStore := newMaintenanceVerificationFixture(t)
	acmeStore, err := h.resources.getStore("acme")
	if err != nil {
		t.Fatalf("get acme store: %v", err)
	}
	now := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)
	seedMaintenanceWindow(t, defaultStore, "vm:101", now.Add(-time.Hour), now.Add(-15*time.Minute))

	rerunAsAcme := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil)
		req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "acme"))
		h.HandleRerun(rec, req)
		return rec
	}
	countReports := func(store unified.ResourceStore) int {
		t.Helper()
		reports, err := store.ListLoopReportsForResource(unified.LoopReportTypeMaintenanceVerification, "vm:101", 0)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return len(reports)
	}

	// The window belongs to the default org. A rerun authorized for
	// another org must neither disclose it nor add to its history.
	rec := rerunAsAcme()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-org rerun status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body must be JSON: %v", err)
	}
	if body["error"] != "maintenance_window_missing" {
		t.Fatalf("error code = %q want maintenance_window_missing", body["error"])
	}
	if got := countReports(defaultStore); got != 0 {
		t.Fatalf("cross-org rerun wrote %d reports into the default org", got)
	}

	acmeEnd := now.Add(-2 * time.Hour)
	seedMaintenanceWindow(t, acmeStore, "vm:101", now.Add(-3*time.Hour), acmeEnd)
	rec = rerunAsAcme()
	if rec.Code != http.StatusOK {
		t.Fatalf("acme rerun status = %d body=%s", rec.Code, rec.Body.String())
	}
	var report maintenanceVerificationReportAPI
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if report.WindowEndedAt == nil || !report.WindowEndedAt.Equal(acmeEnd) {
		t.Fatalf("window end = %v, want acme's %v", report.WindowEndedAt, acmeEnd)
	}
	if got := countReports(acmeStore); got != 1 {
		t.Fatalf("acme reports = %d, want 1", got)
	}
	if got := countReports(defaultStore); got != 0 {
		t.Fatalf("acme rerun wrote %d reports into the default org", got)
	}
}

func TestMaintenanceVerification_RerunWithoutWindowReturns400(t *testing.T) {
	t.Parallel()
	h, _ := newMaintenanceVerificationFixture(t)
	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil))
	h.HandleRerun(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing window, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body must be JSON: %v", err)
	}
	if body["error"] != "maintenance_window_missing" {
		t.Fatalf("error code = %q want maintenance_window_missing", body["error"])
	}
}

func TestMaintenanceVerification_ReviewMarksReportReviewed(t *testing.T) {
	t.Parallel()
	h, store := newMaintenanceVerificationFixture(t)
	now := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)
	seedMaintenanceWindow(t, store, "vm:101", now.Add(-time.Hour), now.Add(-15*time.Minute))

	rerunRec := httptest.NewRecorder()
	rerunReq := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil))
	h.HandleRerun(rerunRec, rerunReq)
	if rerunRec.Code != http.StatusOK {
		t.Fatalf("rerun status = %d body=%s", rerunRec.Code, rerunRec.Body.String())
	}
	var seeded maintenanceVerificationReportAPI
	if err := json.Unmarshal(rerunRec.Body.Bytes(), &seeded); err != nil {
		t.Fatalf("parse rerun: %v", err)
	}

	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(
		http.MethodPost,
		"/api/maintenance-verifications/"+seeded.ID+"/review",
		nil,
	))
	h.HandleReview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("review status = %d body=%s", rec.Code, rec.Body.String())
	}
	var reviewed maintenanceVerificationReportAPI
	if err := json.Unmarshal(rec.Body.Bytes(), &reviewed); err != nil {
		t.Fatalf("parse review response: %v", err)
	}
	if reviewed.UserOutcome != string(unified.LoopReportUserOutcomeReviewed) {
		t.Fatalf("userOutcome = %q want reviewed", reviewed.UserOutcome)
	}
	if reviewed.Status != seeded.Status {
		t.Fatalf("status mutated: was %q, now %q", seeded.Status, reviewed.Status)
	}
}

func TestMaintenanceVerification_ReviewRejectsOversizedBody(t *testing.T) {
	t.Parallel()
	h, store := newMaintenanceVerificationFixture(t)
	now := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)
	seedMaintenanceWindow(t, store, "vm:101", now.Add(-time.Hour), now.Add(-15*time.Minute))

	rerunRec := httptest.NewRecorder()
	rerunReq := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil))
	h.HandleRerun(rerunRec, rerunReq)
	if rerunRec.Code != http.StatusOK {
		t.Fatalf("rerun status = %d body=%s", rerunRec.Code, rerunRec.Body.String())
	}
	var seeded maintenanceVerificationReportAPI
	if err := json.Unmarshal(rerunRec.Body.Bytes(), &seeded); err != nil {
		t.Fatalf("parse rerun: %v", err)
	}

	body, _ := json.Marshal(map[string]string{
		"note": strings.Repeat("a", maxMaintenanceVerificationReviewRequestBytes),
	})
	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(
		http.MethodPost,
		"/api/maintenance-verifications/"+seeded.ID+"/review",
		bytes.NewReader(body),
	))
	h.HandleReview(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized body, got %d", rec.Code)
	}

	persisted, found, err := store.GetLoopReport(seeded.ID)
	if err != nil || !found {
		t.Fatalf("get report: found=%v err=%v", found, err)
	}
	if persisted.UserOutcome == unified.LoopReportUserOutcomeReviewed || persisted.ReviewNote != "" {
		t.Fatalf("oversized review must not persist; outcome=%q note length=%d", persisted.UserOutcome, len(persisted.ReviewNote))
	}
}

func TestMaintenanceVerification_ReviewMissingReportReturns404(t *testing.T) {
	t.Parallel()
	h, _ := newMaintenanceVerificationFixture(t)
	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/maintenance-verifications/no-such-id/review", nil))
	h.HandleReview(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing report, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMaintenanceVerification_RerunReturns503WhenSentinelNil(t *testing.T) {
	t.Parallel()
	rh := NewResourceHandlers(&config.Config{DataPath: t.TempDir()})
	h := NewMaintenanceVerificationHandlers(rh, nil)

	rec := httptest.NewRecorder()
	req := withDefaultOrg(httptest.NewRequest(http.MethodPost, "/api/resources/vm:101/maintenance-verifications/rerun", nil))
	h.HandleRerun(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when sentinel disabled, got %d body=%s", rec.Code, rec.Body.String())
	}
}

// A window is saved under the registry's canonical ID, while metric history and
// alerts are keyed by the source's own ID. The report has to bridge the two.
func TestMaintenanceVerification_UsesHistoryAndAlertsOfInventoriedResources(t *testing.T) {
	const guestID, nodeID = "pve1:node1:101", "pve1-node1"
	for _, tc := range []struct {
		name       string
		resource   unified.ResourceType
		record     func(*monitoring.MetricsHistory, string, float64, time.Time)
		alertRef   string
		wantStatus unified.LoopReportStatus
	}{
		{
			name: "healthy guest", resource: unified.ResourceTypeVM, wantStatus: unified.LoopReportStatusHealthy,
			record: func(h *monitoring.MetricsHistory, metric string, v float64, at time.Time) {
				h.AddGuestMetric(guestID, metric, v, at)
			},
		},
		{
			name: "healthy node", resource: unified.ResourceTypeAgent, wantStatus: unified.LoopReportStatusHealthy,
			record: func(h *monitoring.MetricsHistory, metric string, v float64, at time.Time) {
				h.AddNodeMetric(nodeID, metric, v, at)
			},
		},
		{name: "guest alert", resource: unified.ResourceTypeVM, alertRef: guestID, wantStatus: unified.LoopReportStatusFailedVerification},
		{name: "guest filesystem alert", resource: unified.ResourceTypeVM, alertRef: guestID + "-disk-root", wantStatus: unified.LoopReportStatusFailedVerification},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			monitor, state, history := newTestMonitor(t)
			state.UpdateNodesForInstance("pve1", []models.Node{{ID: nodeID, Name: "node1", Instance: "pve1", Status: "online", LastSeen: now}})
			state.UpdateVMsForInstance("pve1", []models.VM{{
				ID: guestID, VMID: 101, Name: "db-01", Node: "node1", Instance: "pve1", Status: "running", Type: "qemu", LastSeen: now,
			}})
			adapter := unified.NewMonitorAdapter(nil)
			adapter.PopulateFromSnapshot(state.GetSnapshot())
			manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
			t.Cleanup(manager.Stop)
			manager.SetResourceIntentIdentityResolver(adapter.ResolveCanonicalResourceID)
			setUnexportedField(t, monitor, "alertManager", manager)

			rh := NewResourceHandlers(&config.Config{DataPath: t.TempDir()})
			rh.SetStateProvider(resourceUnifiedSeedProvider{snapshot: state.GetSnapshot(), resources: adapter.GetAll()})
			router := &Router{monitor: monitor, resourceHandlers: rh}

			var canonicalID string
			for _, resource := range adapter.GetAll() {
				if resource.Type == tc.resource {
					canonicalID = resource.ID
				}
			}
			if canonicalID == "" {
				t.Fatalf("no %s in the inventory", tc.resource)
			}
			if tc.record != nil {
				for _, age := range []time.Duration{3 * time.Minute, 2 * time.Minute, time.Minute} {
					tc.record(history, "cpu", 20, now.Add(-age))
					tc.record(history, "memory", 40, now.Add(-age))
				}
			}
			if tc.alertRef != "" {
				setUnexportedField(t, manager, "activeAlerts", map[string]*alerts.Alert{
					"a1": {ID: "a1", Type: "cpu", Level: alerts.AlertLevelCritical, ResourceID: tc.alertRef, StartTime: now, LastSeen: now},
				})
			}
			store, err := rh.getStore("default")
			if err != nil {
				t.Fatalf("get store: %v", err)
			}
			seedMaintenanceWindow(t, store, canonicalID, now.Add(-time.Hour), now.Add(-10*time.Minute))

			report, err := router.buildMaintenanceVerificationSentinel().EvaluateOnce(context.Background(), "default", canonicalID)
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
			if report.Status != tc.wantStatus {
				t.Fatalf("%s status = %q (%s), want %q", canonicalID, report.Status, report.Recommendation, tc.wantStatus)
			}
		})
	}
}
