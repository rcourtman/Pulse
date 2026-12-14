package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/chartapi"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

func TestHandleMetricsHistoryTypedResponsesJSONShape(t *testing.T) {
	monitor, state, _ := newTestMonitor(t)
	cfg := metrics.DefaultConfig(t.TempDir())
	store, err := metrics.NewStore(cfg)
	if err != nil {
		t.Fatalf("metrics.NewStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	setUnexportedField(t, monitor, "metricsStore", store)

	state.UpdateVMs([]models.VM{{
		ID:     "pve1:node1:101",
		Name:   "vm-101",
		Status: "running",
		CPU:    0.25,
	}})

	base := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	store.Write("vm", "pve1:node1:101", "cpu", 12.5, base)
	store.Write("vm", "pve1:node1:101", "cpu", 17.5, base.Add(30*time.Second))
	store.Write("vm", "pve1:node1:101", "cpu", 25.0, base.Add(2*time.Minute))
	store.Write("vm", "pve1:node1:101", "memory", 42.0, base.Add(2*time.Minute))
	store.Flush()

	r := &Router{
		monitor:      monitor,
		chartService: chartapi.NewService(&customWindowObserverResolver{}),
	}

	// Single-metric store response shape
	rec := httptest.NewRecorder()
	r.handleMetricsHistory(rec, httptest.NewRequest(http.MethodGet, "/api/metrics-store/history?resourceType=vm&resourceId=pve1:node1:101&metric=cpu&range=1h", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("single metric status=%d body=%s", rec.Code, rec.Body.String())
	}
	var single map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &single); err != nil {
		t.Fatalf("unmarshal single: %v", err)
	}
	for _, key := range []string{"resourceType", "resourceId", "metric", "range", "start", "end", "points", "source"} {
		if _, ok := single[key]; !ok {
			t.Fatalf("single response missing key %q: %v", key, single)
		}
	}
	singlePts, ok := single["points"].([]any)
	if !ok || len(singlePts) != 3 {
		t.Fatalf("single points=%T len=%d, want 3", single["points"], len(singlePts))
	}
	firstPt, ok := singlePts[0].(map[string]any)
	if !ok {
		t.Fatalf("point shape=%T", singlePts[0])
	}
	for _, key := range []string{"timestamp", "value", "min", "max"} {
		if _, ok := firstPt[key]; !ok {
			t.Fatalf("point missing key %q: %v", key, firstPt)
		}
	}

	// All-metrics store response shape and omitted metricSources when uniform
	recAll := httptest.NewRecorder()
	r.handleMetricsHistory(recAll, httptest.NewRequest(http.MethodGet, "/api/metrics-store/history?resourceType=vm&resourceId=pve1:node1:101&range=1h", nil))
	if recAll.Code != http.StatusOK {
		t.Fatalf("all metrics status=%d body=%s", recAll.Code, recAll.Body.String())
	}
	var all map[string]any
	if err := json.Unmarshal(recAll.Body.Bytes(), &all); err != nil {
		t.Fatalf("unmarshal all: %v", err)
	}
	for _, key := range []string{"resourceType", "resourceId", "range", "start", "end", "metrics", "source"} {
		if _, ok := all[key]; !ok {
			t.Fatalf("all response missing key %q: %v", key, all)
		}
	}
	if _, hasMetricSources := all["metricSources"]; hasMetricSources {
		t.Fatalf("unexpected metricSources in uniform store response: %v", all["metricSources"])
	}

	// Bucketed downsampling path via custom window
	startMs := base.Add(-1 * time.Minute).UnixMilli()
	endMs := base.Add(4 * time.Minute).UnixMilli()
	recBucket := httptest.NewRecorder()
	urlBucket := fmt.Sprintf("/api/metrics-store/history?resourceType=vm&resourceId=pve1:node1:101&metric=cpu&start=%d&end=%d&maxPoints=2", startMs, endMs)
	r.handleMetricsHistory(recBucket, httptest.NewRequest(http.MethodGet, urlBucket, nil))
	if recBucket.Code != http.StatusOK {
		t.Fatalf("bucketed status=%d body=%s", recBucket.Code, recBucket.Body.String())
	}
}
