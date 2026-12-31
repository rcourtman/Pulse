package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func learnedPoints(mean float64, count int) []ai.BaselineMetricPoint {
	now := time.Now()
	points := make([]ai.BaselineMetricPoint, count)
	for i := range points {
		// Small deterministic variance (~0.76 stddev) so CheckAnomaly classifies large spikes as critical.
		delta := float64(i%3-1) * 0.93
		points[i] = ai.BaselineMetricPoint{
			Value:     mean + delta,
			Timestamp: now.Add(-time.Duration(count-i) * time.Minute),
		}
	}
	return points
}

func TestHandleGetAnomalies_SourceIDLearnedBaselineAndSeverityCounts(t *testing.T) {
	svc := newEnabledAIService(t)
	state := models.StateSnapshot{
		Containers: []models.Container{
			{
				ID:       "pve-lab:pve1:102",
				Instance: "pve-lab",
				Node:     "pve1",
				VMID:     102,
				Name:     "media-lxc",
				Type:     "lxc",
				Status:   "running",
				CPU:      0.12,
				Memory:   models.Memory{Usage: 68, Total: 1024, Used: 696},
				Disk:     models.Disk{Usage: 20},
			},
		},
	}
	svc.SetStateProvider(snapshotStateProvider{state: state})

	rs := newTestReadState(state)
	cts := rs.Containers()
	if len(cts) != 1 {
		t.Fatalf("expected 1 container in ReadState, got %d", len(cts))
	}
	canonicalID := cts[0].ID()
	sourceID := cts[0].SourceID()
	if canonicalID == "" || sourceID == "" || canonicalID == sourceID {
		t.Fatalf("expected distinct canonical ID (%q) and SourceID (%q)", canonicalID, sourceID)
	}

	// Production learnBaselines() stores baselines under SourceID().
	store := ai.NewBaselineStore(ai.BaselineConfig{MinSamples: 50})
	if err := store.Learn(sourceID, "container", "memory", learnedPoints(13.8, 100)); err != nil {
		t.Fatalf("baseline Learn error: %v", err)
	}
	svc.SetBaselineStore(store)

	handler := &AISettingsHandler{defaultAIService: svc}
	handler.SetReadState(rs)

	for _, tc := range []struct {
		name  string
		query string
		want  int
	}{
		{name: "unfiltered", query: "", want: 1},
		{name: "filter by source ID", query: "?resource_id=" + sourceID, want: 1},
		{name: "filter by canonical ID", query: "?resource_id=" + canonicalID, want: 1},
		{name: "filter non-matching", query: "?resource_id=other-resource", want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/ai/intelligence/anomalies"+tc.query, nil)
			rec := httptest.NewRecorder()

			handler.HandleGetAnomalies(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
			}

			var payload struct {
				Anomalies      []map[string]interface{} `json:"anomalies"`
				Count          int                      `json:"count"`
				SeverityCounts map[string]int           `json:"severity_counts"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			if payload.Anomalies == nil {
				t.Fatalf("expected non-null anomalies slice, got nil: %s", rec.Body.String())
			}
			if payload.Count != tc.want || len(payload.Anomalies) != tc.want {
				t.Fatalf("count=%d len=%d, want %d: %s", payload.Count, len(payload.Anomalies), tc.want, rec.Body.String())
			}
			if tc.want == 1 {
				row := payload.Anomalies[0]
				if row["resource_id"] != canonicalID {
					t.Fatalf("resource_id = %v, want canonical %q", row["resource_id"], canonicalID)
				}
				if row["metric"] != "memory" || row["severity"] != "critical" {
					t.Fatalf("unexpected anomaly row: %+v", row)
				}
				if payload.SeverityCounts["critical"] != 1 {
					t.Fatalf("severity_counts[critical] = %d, want 1 (%+v)", payload.SeverityCounts["critical"], payload.SeverityCounts)
				}
			}
		})
	}
}

func TestCheckBaselineAnomalies_TriggersScopedPatrolOnceAndReTriggersAfterClear(t *testing.T) {
	monitor := &monitoring.Monitor{}
	state := models.NewState()
	state.Containers = []models.Container{
		{
			ID:       "pve-lab:pve1:102",
			Instance: "pve-lab",
			Node:     "pve1",
			VMID:     102,
			Name:     "media-lxc",
			Type:     "lxc",
			Status:   "running",
			CPU:      0.10,
			Memory:   models.Memory{Usage: 68, Total: 1024, Used: 696},
			Disk:     models.Disk{Usage: 20},
		},
	}
	setUnexportedField(t, monitor, "state", state)
	syncTestResourceStore(t, monitor, state)

	rs := monitor.GetUnifiedReadState()
	if rs == nil || len(rs.Containers()) != 1 {
		t.Fatalf("expected unified ReadState with 1 container")
	}
	ct := rs.Containers()[0]
	sourceID := ct.SourceID()
	canonicalID := ct.ID()

	store := ai.NewBaselineStore(ai.BaselineConfig{MinSamples: 50})
	if err := store.Learn(sourceID, "container", "memory", learnedPoints(13.8, 100)); err != nil {
		t.Fatalf("Learn failed: %v", err)
	}

	tm := ai.NewTriggerManager(ai.TriggerManagerConfig{
		MinResourceInterval: 10 * time.Millisecond,
		MinGlobalInterval:   10 * time.Millisecond,
	})
	triggeredCh := make(chan ai.PatrolScope, 4)
	tm.SetOnTrigger(func(_ context.Context, scope ai.PatrolScope) {
		triggeredCh <- scope
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tm.Start(ctx)
	defer tm.Stop()

	store.SetAnomalyCallback(func(resourceID, resourceType, metric string, severity baseline.AnomalySeverity, value, baselineValue float64) {
		if severity == baseline.AnomalyHigh || severity == baseline.AnomalyCritical {
			if resourceType == "container" {
				resourceType = "system-container"
			}
			scope := ai.AnomalyTriggeredPatrolScope(resourceID, resourceType, metric, string(severity))
			tm.TriggerPatrol(scope)
		}
	})

	router := &Router{}
	active := make(map[string]baseline.AnomalySeverity)

	// Pass 1: container is at 68% memory vs 13.8% baseline -> triggers one scoped anomaly patrol.
	router.checkBaselineAnomalies(store, monitor, tm, active)

	var firstScope ai.PatrolScope
	select {
	case firstScope = <-triggeredCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for anomaly-triggered patrol")
	}
	if firstScope.Reason != ai.TriggerReasonAnomalyDetected {
		t.Fatalf("reason = %q, want %q", firstScope.Reason, ai.TriggerReasonAnomalyDetected)
	}
	if len(firstScope.ResourceIDs) != 1 || firstScope.ResourceIDs[0] != sourceID {
		t.Fatalf("ResourceIDs = %v, want [%q]", firstScope.ResourceIDs, sourceID)
	}
	if len(firstScope.ResourceTypes) != 1 || firstScope.ResourceTypes[0] != "system-container" {
		t.Fatalf("ResourceTypes = %v, want [system-container]", firstScope.ResourceTypes)
	}

	// Verify Patrol's canonical scope resolver maps the SourceID-triggered scope to the container.
	ps := ai.NewPatrolService(nil, snapshotStateProvider{state: state.GetSnapshot()})
	ps.SetReadState(rs)
	_, resolution := ps.ResolvePatrolScope(firstScope)
	if len(resolution.UnmatchedResourceIDs) != 0 {
		t.Fatalf("expected zero unmatched resource IDs, got %+v", resolution)
	}
	foundCanonical := false
	for _, id := range resolution.EffectiveResourceIDs {
		if id == canonicalID {
			foundCanonical = true
			break
		}
	}
	if !foundCanonical {
		t.Fatalf("expected canonical ID %q in EffectiveResourceIDs %v", canonicalID, resolution.EffectiveResourceIDs)
	}

	// Pass 2: memory stays at 68% -> latched, must NOT re-trigger an anomaly storm.
	router.checkBaselineAnomalies(store, monitor, tm, active)
	select {
	case dup := <-triggeredCh:
		t.Fatalf("expected steady anomaly not to re-trigger, got %+v", dup)
	case <-time.After(150 * time.Millisecond):
	}
	if status := tm.GetStatus(); status.PendingTriggers != 0 || status.RecentEvents != 1 {
		t.Fatalf("expected steady anomaly to stay quiet, got pending=%d recent_events=%d", status.PendingTriggers, status.RecentEvents)
	}

	// Pass 3: memory returns to normal 14% -> clears latch.
	state.Containers[0].Memory.Usage = 14
	syncTestResourceStore(t, monitor, state)
	router.checkBaselineAnomalies(store, monitor, tm, active)
	if len(active) != 0 {
		t.Fatalf("expected active anomaly latch to clear when memory returned to normal, got %+v", active)
	}

	// Pass 4: memory spikes to 68% again -> queues a fresh anomaly patrol trigger
	// (TriggerManager's adaptive global interval has a 10s execution floor, so check the queue directly).
	state.Containers[0].Memory.Usage = 68
	syncTestResourceStore(t, monitor, state)
	router.checkBaselineAnomalies(store, monitor, tm, active)
	deadline := time.Now().Add(2 * time.Second)
	for {
		status := tm.GetStatus()
		if status.PendingTriggers == 1 && status.RecentEvents == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for re-triggered anomaly trigger in queue, got pending=%d recent_events=%d", status.PendingTriggers, status.RecentEvents)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCheckBaselineAnomalies_RespectsEnabledAndBlockedGates(t *testing.T) {
	monitor := &monitoring.Monitor{}
	state := models.NewState()
	state.Containers = []models.Container{
		{
			ID:       "pve-lab:pve1:102",
			Instance: "pve-lab",
			Node:     "pve1",
			VMID:     102,
			Name:     "media-lxc",
			Type:     "lxc",
			Status:   "running",
			Memory:   models.Memory{Usage: 68, Total: 1024, Used: 696},
		},
	}
	setUnexportedField(t, monitor, "state", state)
	syncTestResourceStore(t, monitor, state)

	sourceID := monitor.GetUnifiedReadState().Containers()[0].SourceID()
	store := ai.NewBaselineStore(ai.BaselineConfig{MinSamples: 50})
	if err := store.Learn(sourceID, "container", "memory", learnedPoints(13.8, 100)); err != nil {
		t.Fatalf("Learn failed: %v", err)
	}

	fired := make(chan struct{}, 2)
	store.SetAnomalyCallback(func(resourceID, resourceType, metric string, severity baseline.AnomalySeverity, value, baselineValue float64) {
		fired <- struct{}{}
	})

	tm := ai.NewTriggerManager(ai.DefaultTriggerManagerConfig())
	router := &Router{}
	active := make(map[string]baseline.AnomalySeverity)

	// Disabled anomaly triggers must not fire or latch active anomalies.
	tm.SetEventTriggerConfig(ai.PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: false,
	})
	router.checkBaselineAnomalies(store, monitor, tm, active)
	if len(active) != 0 {
		t.Fatalf("expected active latch empty while anomaly triggers disabled, got %+v", active)
	}

	// Blocked event triggers must not fire or latch either.
	tm.SetEventTriggerConfig(ai.PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: true,
	})
	tm.SetEventTriggerBlock(ai.BackgroundAutomationEventTriggerBlock())
	router.checkBaselineAnomalies(store, monitor, tm, active)
	if len(active) != 0 {
		t.Fatalf("expected active latch empty while event triggers blocked, got %+v", active)
	}
	select {
	case <-fired:
		t.Fatal("callback must not fire while disabled or blocked")
	case <-time.After(100 * time.Millisecond):
	}

	// Clearing the block allows the existing anomaly to fire immediately on the next pass.
	tm.SetEventTriggerBlock(ai.PatrolEventTriggerBlock{})
	router.checkBaselineAnomalies(store, monitor, tm, active)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("expected callback to fire once block cleared")
	}
}
