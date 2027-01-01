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
	episodes := make(map[string]*baselineAnomalyEpisode)
	now := time.Now()
	check := func(after time.Duration) {
		now = now.Add(after)
		router.checkBaselineAnomalies(store, monitor, tm, episodes, now)
	}

	// A single reading of 68% memory vs the 13.8% baseline is not enough.
	check(0)
	check(30 * time.Second)
	if status := tm.GetStatus(); status.RecentEvents != 0 {
		t.Fatalf("a reading that has not lasted woke Patrol: %+v", status)
	}

	// Pass 1: it has lasted a minute -> triggers one scoped anomaly patrol.
	check(30 * time.Second)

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
	check(30 * time.Second)
	check(2 * time.Hour)
	select {
	case dup := <-triggeredCh:
		t.Fatalf("expected steady anomaly not to re-trigger, got %+v", dup)
	case <-time.After(150 * time.Millisecond):
	}
	if status := tm.GetStatus(); status.PendingTriggers != 0 || status.RecentEvents != 1 {
		t.Fatalf("expected steady anomaly to stay quiet, got pending=%d recent_events=%d", status.PendingTriggers, status.RecentEvents)
	}

	// Pass 3: it dips to normal and comes back. That is the same episode.
	setMemory := func(usage float64) {
		state.Containers[0].Memory.Usage = usage
		syncTestResourceStore(t, monitor, state)
	}
	setMemory(14)
	check(30 * time.Second)
	setMemory(68)
	check(30 * time.Second)
	check(5 * time.Minute)
	if status := tm.GetStatus(); status.RecentEvents != 1 {
		t.Fatalf("an anomaly that came straight back woke Patrol again: %+v", status)
	}

	// Pass 4: after an hour of normal readings a lasting spike is a new episode.
	setMemory(14)
	check(30 * time.Second)
	check(time.Hour)
	if len(episodes) != 0 {
		t.Fatalf("expected the episode to end after an hour of normal readings, got %+v", episodes)
	}
	setMemory(68)
	check(30 * time.Second)
	check(time.Minute)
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
	episodes := make(map[string]*baselineAnomalyEpisode)
	now := time.Now()
	check := func(after time.Duration) {
		now = now.Add(after)
		router.checkBaselineAnomalies(store, monitor, tm, episodes, now)
	}

	// Disabled anomaly triggers must not fire or latch active anomalies.
	tm.SetEventTriggerConfig(ai.PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: false,
	})
	check(0)
	check(time.Minute)
	if len(episodes) != 0 {
		t.Fatalf("expected episodes empty while anomaly triggers disabled, got %+v", episodes)
	}

	// Blocked event triggers must not fire or latch either.
	tm.SetEventTriggerConfig(ai.PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: true,
	})
	tm.SetEventTriggerBlock(ai.BackgroundAutomationEventTriggerBlock())
	check(0)
	check(time.Minute)
	if len(episodes) != 0 {
		t.Fatalf("expected episodes empty while event triggers blocked, got %+v", episodes)
	}
	select {
	case <-fired:
		t.Fatal("callback must not fire while disabled or blocked")
	case <-time.After(100 * time.Millisecond):
	}

	// Clearing the block lets the existing anomaly fire once it has lasted.
	tm.SetEventTriggerBlock(ai.PatrolEventTriggerBlock{})
	check(0)
	check(time.Minute)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("expected callback to fire once block cleared")
	}
}

func TestBaselineAnomalyEpisode(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }

	t.Run("a short CPU burst stays quiet and a lasting one does not", func(t *testing.T) {
		episode := &baselineAnomalyEpisode{}
		for s := 0; s < 300; s += 30 {
			if episode.observe("cpu", baseline.AnomalyCritical, at(s)) {
				t.Fatalf("woke Patrol after %ds", s)
			}
		}
		if !episode.observe("cpu", baseline.AnomalyCritical, at(300)) {
			t.Fatal("five minutes of unusual CPU did not wake Patrol")
		}
	})

	t.Run("a normal reading restarts the wait", func(t *testing.T) {
		episode := &baselineAnomalyEpisode{}
		episode.observe("memory", baseline.AnomalyHigh, at(0))
		if !episode.settle(at(30)) {
			t.Fatal("an episode Patrol never saw should end with the first normal reading")
		}
		if episode.observe("memory", baseline.AnomalyHigh, at(60)) {
			t.Fatal("counted time from before the normal reading")
		}
	})

	t.Run("only lasting worse readings wake Patrol again", func(t *testing.T) {
		episode := &baselineAnomalyEpisode{}
		episode.observe("memory", baseline.AnomalyHigh, at(0))
		if !episode.observe("memory", baseline.AnomalyHigh, at(60)) {
			t.Fatal("first run missing")
		}
		if episode.observe("memory", baseline.AnomalyCritical, at(90)) ||
			episode.observe("memory", baseline.AnomalyHigh, at(120)) ||
			episode.observe("memory", baseline.AnomalyCritical, at(150)) {
			t.Fatal("one worse reading woke Patrol")
		}
		if !episode.observe("memory", baseline.AnomalyCritical, at(210)) {
			t.Fatal("lasting worse readings did not wake Patrol")
		}
		if episode.observe("memory", baseline.AnomalyHigh, at(240)) || episode.observe("memory", baseline.AnomalyCritical, at(900)) {
			t.Fatal("a severity Patrol already saw woke it again")
		}
	})
}

func TestBaselineLookupsAcceptUnifiedIDs(t *testing.T) {
	state := models.StateSnapshot{
		Containers: []models.Container{{
			ID: "pve-lab:pve1:102", Instance: "pve-lab", Node: "pve1", VMID: 102,
			Name: "media-lxc", Type: "lxc", Status: "running",
			Memory: models.Memory{Usage: 68, Total: 1024, Used: 696},
		}},
	}
	rs := newTestReadState(state)
	ct := rs.Containers()[0]
	if got := readStateIDAliases(rs, ct.ID()); len(got) != 1 || got[0] != ct.SourceID() {
		t.Fatalf("aliases of the unified ID = %v, want [%s]", got, ct.SourceID())
	}
	if got := readStateIDAliases(rs, ct.SourceID()); len(got) != 1 || got[0] != ct.ID() {
		t.Fatalf("aliases of the source ID = %v, want [%s]", got, ct.ID())
	}
	if got := readStateIDAliases(rs, "unknown"); len(got) != 0 {
		t.Fatalf("aliases of an unknown ID = %v", got)
	}

	store := ai.NewBaselineStore(ai.BaselineConfig{MinSamples: 50})
	store.SetIDAliases(func(id string) []string { return readStateIDAliases(rs, id) })
	if err := store.Learn(ct.SourceID(), "container", "memory", learnedPoints(13.8, 100)); err != nil {
		t.Fatal(err)
	}

	source := &baselineSourceWrapper{store: store}
	if _, _, _, ok := source.GetBaseline(ct.ID(), "memory"); !ok {
		t.Fatal("the Assistant's baseline lookup missed the unified ID")
	}
	// The source ID contains colons, which must not cut it short.
	if _, ok := source.GetAllBaselines()[ct.SourceID()]["memory"]; !ok {
		t.Fatalf("baseline list lost the resource ID: %v", source.GetAllBaselines())
	}

	svc := newEnabledAIService(t)
	svc.SetStateProvider(snapshotStateProvider{state: state})
	svc.SetBaselineStore(store)
	handler := &AISettingsHandler{defaultAIService: svc}
	for id, want := range map[string]int{"": 1, ct.ID(): 1, ct.SourceID(): 1, "unknown": 0} {
		rec := httptest.NewRecorder()
		handler.HandleGetBaselines(rec, httptest.NewRequest(http.MethodGet, "/api/ai/intelligence/baselines?resource_id="+id, nil))
		var payload struct {
			Count int `json:"count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Count != want {
			t.Errorf("baselines for %q = %d, want %d: %s", id, payload.Count, want, rec.Body.String())
		}
	}
}
