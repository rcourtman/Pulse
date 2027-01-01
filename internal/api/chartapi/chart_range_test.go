package chartapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestChartRangesItCannotHonorAreRefused(t *testing.T) {
	monitor, _, _ := newTestMonitor(t)
	service := NewService(fixedMonitorResolver{monitor: monitor})
	handlers := map[string]http.HandlerFunc{
		"charts":         service.HandleCharts,
		"workloads":      service.HandleWorkloadCharts,
		"infrastructure": service.HandleInfrastructureCharts,
		"storage":        service.HandleStorageCharts,
	}
	for name, handler := range handlers {
		for raw, want := range map[string]int{
			"": 200, "1h": 200, "30d": 200,
			"6h": 400, "90d": 400, "-1h": 400, "bogus": 400, "-5": 400, "0": 400, "99999999999": 400,
		} {
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/?range="+url.QueryEscape(raw), nil))
			if rec.Code != want {
				t.Errorf("%s range %q = %d, want %d", name, raw, rec.Code, want)
			}
		}
	}
}

func TestStorageChartRange(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"": time.Hour, "60": time.Hour, "1h": time.Hour, "7d": 7 * 24 * time.Hour,
		"5": 5 * time.Minute, "43200": 30 * 24 * time.Hour, "525600": 365 * 24 * time.Hour,
	} {
		if _, got, ok := storageChartRange(raw); !ok || got != want {
			t.Errorf("range %q = %v %v, want %v", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"525601", "5x", "1.5"} {
		if _, got, ok := storageChartRange(raw); ok {
			t.Errorf("range %q accepted as %v", raw, got)
		}
	}
}

func TestStorageChartStatsDescribeTheSeries(t *testing.T) {
	monitor, state, history := newTestMonitor(t)
	first := time.Now().Add(-10 * time.Minute)
	state.Storage = []models.Storage{{ID: "pool-1", Name: "pool-1", Node: "pve"}}
	history.AddStorageMetric("pool-1", "usage", 40, first)
	history.AddStorageMetric("pool-1", "usage", 41, first.Add(5*time.Minute))
	syncTestResourceStore(t, monitor, state)

	rec := httptest.NewRecorder()
	NewService(fixedMonitorResolver{monitor: monitor}).HandleStorageCharts(rec, httptest.NewRequest(http.MethodGet, "/api/storage-charts?range=1h", nil))
	var body StorageChartsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	points := body.Pools["pool-1"].Usage
	if len(points) == 0 {
		t.Fatalf("no usage points: %s", rec.Body)
	}
	stats := body.Stats
	if stats.OldestDataTimestamp != points[0].Timestamp || stats.PointCounts.Total != len(points) ||
		stats.PointCounts.Storage != len(points) || stats.RangeSeconds != 3600 || stats.Range != "1h" {
		t.Errorf("stats %+v do not describe %d points from %d", stats, len(points), points[0].Timestamp)
	}
	if want := monitor.GetMetricsStore() != nil; stats.MetricsStoreEnabled != want {
		t.Errorf("metricsStoreEnabled = %v, want %v", stats.MetricsStoreEnabled, want)
	}
}
