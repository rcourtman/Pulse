package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

func TestHandleAvailabilityHistoryReturnsBatchResultsAndPerTargetNotFound(t *testing.T) {
	monitor, _, _ := newTestMonitor(t)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	setUnexportedField(t, monitor, "metricsStore", store)

	persistence := config.NewConfigPersistence(t.TempDir())
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{
		ID: "target-one", Name: "Gateway", Address: "gateway.local", TargetKind: config.AvailabilityTargetService,
		Protocol: config.AvailabilityProbeHTTPS, Enabled: true,
	})
	if err := persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{target}); err != nil {
		t.Fatal(err)
	}
	latency := int64(24)
	at := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute)
	if err := store.WriteAvailabilityObservationSync(metrics.AvailabilityObservation{
		ObservationID: "api-observation", TargetID: target.ID, ConfigRevision: target.ConfigRevision,
		Outcome: metrics.AvailabilityReachable, ObservedAt: at, TimelineAt: at, IngestedAt: at,
		ValidFor: 5 * time.Minute, ExecutionSource: metrics.AvailabilitySourceLocal, LatencyMillis: &latency,
	}); err != nil {
		t.Fatal(err)
	}

	// No licence handlers: this is Community. Availability history is free on
	// every plan, so the long ranges answer exactly like the default one.
	router := &Router{monitor: monitor, persistence: persistence}
	for _, historyRange := range []string{"24h", "14d", "365d"} {
		body, _ := json.Marshal(availabilityHistoryRequest{TargetIDs: []string{target.ID, "missing"}, Range: historyRange})
		req := httptest.NewRequest(http.MethodPost, "/api/availability-history", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		router.handleAvailabilityHistory(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body=%s", historyRange, rec.Code, rec.Body.String())
		}
		var response availabilityHistoryResponse
		if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
			t.Fatal(err)
		}
		if len(response.Targets) != 2 {
			t.Fatalf("%s targets = %+v", historyRange, response.Targets)
		}
		if response.Targets[0].Summary == nil || response.Targets[0].Summary.ReachableSeconds != 300 {
			t.Fatalf("%s known target = %+v", historyRange, response.Targets[0])
		}
		if len(response.Targets[0].Buckets) == 0 || len(response.Targets[0].Buckets) > availabilityHistoryMaxBuckets {
			t.Fatalf("%s bucket count = %d", historyRange, len(response.Targets[0].Buckets))
		}
		if response.Targets[1].Error == nil || response.Targets[1].Error.Code != "not_found" {
			t.Fatalf("%s missing target = %+v", historyRange, response.Targets[1])
		}
	}
}

func TestHandleAvailabilityHistoryEnforcesMethodRangeAndUniqueTargetBound(t *testing.T) {
	router := &Router{}

	rec := httptest.NewRecorder()
	router.handleAvailabilityHistory(rec, httptest.NewRequest(http.MethodGet, "/api/availability-history", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", rec.Code)
	}

	body, _ := json.Marshal(availabilityHistoryRequest{TargetIDs: []string{"one"}, Range: "400d"})
	rec = httptest.NewRecorder()
	router.handleAvailabilityHistory(rec, httptest.NewRequest(http.MethodPost, "/api/availability-history", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported range status = %d, body=%s", rec.Code, rec.Body.String())
	}

	ids := make([]string, availabilityHistoryMaxTargets+1)
	for index := range ids {
		ids[index] = fmt.Sprintf("target-%d", index)
	}
	body, _ = json.Marshal(availabilityHistoryRequest{TargetIDs: ids, Range: "24h"})
	rec = httptest.NewRecorder()
	router.handleAvailabilityHistory(rec, httptest.NewRequest(http.MethodPost, "/api/availability-history", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("201 target status = %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestAvailabilityHistoryWindow(t *testing.T) {
	monitor, _, _ := newTestMonitor(t)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	setUnexportedField(t, monitor, "metricsStore", store)
	persistence := config.NewConfigPersistence(t.TempDir())
	target := config.NormalizeAvailabilityTarget(config.AvailabilityTarget{ID: "one", Name: "Service", Address: "service.local", Protocol: config.AvailabilityProbeHTTPS, Enabled: true})
	if err := persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{target}); err != nil {
		t.Fatal(err)
	}
	router := &Router{monitor: monitor, persistence: persistence}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute).Add(7 * time.Second)
	if err := store.WriteAvailabilityObservationSync(metrics.AvailabilityObservation{ObservationID: "fail", TargetID: target.ID, ConfigRevision: target.ConfigRevision, Outcome: metrics.AvailabilityUnreachable, TimelineAt: at, IngestedAt: at, ValidFor: 3 * time.Second, ExecutionSource: metrics.AvailabilitySourceLocal}); err != nil {
		t.Fatal(err)
	}
	query := func(ids []string, start, end time.Time, r string, status int) availabilityHistoryTargetResponse {
		t.Helper()
		body, _ := json.Marshal(availabilityHistoryRequest{TargetIDs: ids, Window: &metrics.AvailabilityWindow{Start: start, End: end}, Range: r})
		rec := httptest.NewRecorder()
		router.handleAvailabilityHistory(rec, httptest.NewRequest(http.MethodPost, "/api/availability-history", bytes.NewReader(body)))
		if rec.Code != status {
			t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
		}
		var response availabilityHistoryResponse
		if status != http.StatusOK {
			return availabilityHistoryTargetResponse{}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || len(response.Targets) != 1 {
			t.Fatalf("window: %s", rec.Body.String())
		}
		return response.Targets[0]
	}
	ids := []string{target.ID}
	end := at.Add(time.Minute)
	got := query(ids, at, end, "", 200)
	if len(got.Intervals) != 1 || got.Intervals[0].WindowReadings != 1 || !got.Intervals[0].Start.Equal(at) || !got.Intervals[0].End.Equal(at.Add(3*time.Second)) || got.CurrentRevision != target.ConfigRevision || got.Summary != nil {
		t.Fatalf("detail: %+v", got)
	}
	// Both requests see the same interval in context. Neither contains the reading.
	for _, w := range []metrics.AvailabilityWindow{
		{Start: at.Add(time.Second), End: end},
		{Start: at.Add(-time.Minute), End: at},
	} {
		result := query(ids, w.Start, w.End, "", 200)
		if len(result.Intervals) != 1 || result.Intervals[0].WindowReadings != 0 {
			t.Fatalf("context counted as a reading: %+v", result)
		}
	}
	if got := query([]string{"missing"}, at, end, "", 200); got.Error == nil || got.Error.Code != "not_found" {
		t.Fatal(got)
	}
	if got := query(ids, at.Add(-48*time.Hour), end.Add(-48*time.Hour), "", 200); got.Error == nil || got.Error.Code != "expired" {
		t.Fatal(got)
	}
	query(ids, at, end, "1h", 400)
	query(ids, end, at, "", 400)
	query(ids, at.Add(-24*time.Hour), end, "", 400)
	query(ids, at, end.Add(2*time.Hour), "", 400)
	query([]string{"one", "two"}, at, end, "", 400)
}
