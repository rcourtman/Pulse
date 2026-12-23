package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
)

func postSummaryActivity(router *Router, body string) int {
	rec := httptest.NewRecorder()
	router.HandleSummaryActivity(rec, httptest.NewRequest(http.MethodPost, "/api/usage/summary", strings.NewReader(body)))
	return rec.Code
}

func summaryActivityRouter(t *testing.T, telemetryEnabled bool) (*Router, *config.ConfigPersistence, string) {
	t.Helper()
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &telemetryEnabled}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return &Router{
		persistence: persistence,
		config:      &config.Config{DataPath: dir, ConfigPath: dir, TelemetryEnabled: telemetryEnabled, EnvOverrides: map[string]bool{}},
	}, persistence, filepath.Join(dir, "summary_activity_tally.json")
}

func TestHandleSummaryActivityCountsAnOpenAndReportsIt(t *testing.T) {
	setMockEnabledForTest(t, false)
	router, persistence, _ := summaryActivityRouter(t, true)
	for range 2 {
		if code := postSummaryActivity(router, `{"activity":"open"}`); code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", code)
		}
	}
	now := time.Now().UTC()
	if err := persistence.RecordSummaryActivity(config.SummaryActivityOpen, now.AddDate(0, 0, -31)); err != nil {
		t.Fatal(err)
	}

	var snapshot telemetry.Snapshot
	router.ApplySummaryTelemetrySnapshot(&snapshot, now)
	if snapshot.SummaryOpenSessions30d != 2 {
		t.Fatalf("reported opens = %d, want 2", snapshot.SummaryOpenSessions30d)
	}
	if snapshot.InfrastructureMapOpenSessions30d != 0 {
		t.Fatalf("an open of Summary was reported as a map open")
	}
}

func TestHandleSummaryActivityRefusesAnythingButAnOpen(t *testing.T) {
	setMockEnabledForTest(t, false)
	router, _, file := summaryActivityRouter(t, true)
	for _, body := range []string{
		``, `{}`, `{"activity":"export"}`, `{"activity":"payroll-vm"}`,
		`{"activity":"open","resource":"payroll-vm"}`, `{"activity":"open"} {"activity":"open"}`,
	} {
		if code := postSummaryActivity(router, body); code != http.StatusBadRequest {
			t.Fatalf("body %q: status = %d, want 400", body, code)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("a refused request wrote the tally: %v", err)
	}
}

func TestHandleSummaryActivityRecordsNothingWithUsageDataOff(t *testing.T) {
	setMockEnabledForTest(t, false)
	router, _, file := summaryActivityRouter(t, false)
	if code := postSummaryActivity(router, `{"activity":"open"}`); code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", code)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("an install with usage data off kept a count: %v", err)
	}
}

func TestHandleSummaryActivityRecordsNothingForDemoData(t *testing.T) {
	setMockEnabledForTest(t, true)
	t.Cleanup(func() { setMockEnabledForTest(t, false) })
	router, _, file := summaryActivityRouter(t, true)
	if code := postSummaryActivity(router, `{"activity":"open"}`); code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", code)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("demo data was counted: %v", err)
	}
}
