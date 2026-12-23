package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type watchHarness struct {
	t        *testing.T
	patrol   *PatrolService
	store    *PatrolObjectiveStore
	resource unifiedresources.Resource
	gone     bool
	now      time.Time
	notified []*Finding
}

func newWatchHarness(t *testing.T) *watchHarness {
	t.Helper()
	h := &watchHarness{t: t, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	h.resource = unifiedresources.Resource{
		ID: "pihole", Name: "pihole", Type: unifiedresources.ResourceTypeSystemContainer,
		Status:  unifiedresources.StatusOnline,
		Metrics: &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 40}, CPU: &unifiedresources.MetricValue{Percent: 5}},
	}
	h.store = NewInMemoryPatrolObjectiveStore()
	h.patrol = NewPatrolService(nil, nil)
	h.patrol.SetObjectiveStore(h.store)
	h.patrol.SetUnifiedResourceProvider(&mockUnifiedResourceProvider{getAllFunc: func() []unifiedresources.Resource {
		if h.gone {
			return nil
		}
		resource := h.resource
		if resource.LastSeen.IsZero() {
			resource.LastSeen = h.now
		}
		return []unifiedresources.Resource{resource}
	}})
	h.patrol.SetFindingNotifyCallback(func(f *Finding) { h.notified = append(h.notified, f) })
	return h
}

func (h *watchHarness) watch(brief string) PatrolObjective {
	h.t.Helper()
	objective, err := h.store.Create(CreatePatrolObjectiveInput{Brief: brief, ResourceIDs: []string{h.resource.ID}}, h.now)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.patrol.InstallWatch(objective, h.now)
}

// check advances the clock past the next check and returns its reading. Patrol
// itself is never started, so nothing here can depend on an AI model.
func (h *watchHarness) check(objective PatrolObjective) PatrolWatchReading {
	h.t.Helper()
	h.now = h.now.Add(6 * time.Minute)
	h.patrol.sweepObjectives(h.now, false)
	reading, ok := h.patrol.WatchReading(objective)
	if !ok {
		h.t.Fatalf("objective is not a watch: %+v", objective.Observer)
	}
	return reading
}

func (h *watchHarness) open() []*Finding {
	var open []*Finding
	for _, finding := range h.patrol.findings.GetAll(nil) {
		if finding.ResolvedAt == nil {
			open = append(open, finding)
		}
	}
	return open
}

func TestPatrolWatchReportsAStopAndClearsIt(t *testing.T) {
	h := newWatchHarness(t)
	objective := h.watch("Tell me if it stops running")
	if reading, _ := h.patrol.WatchReading(objective); reading.State != PatrolWatchChecking {
		t.Fatalf("before the first check: %+v", reading)
	}
	if reading := h.check(objective); reading.State != PatrolWatchOK || reading.Summary != "Running." {
		t.Fatalf("running: %+v", reading)
	}

	h.resource.Status = unifiedresources.StatusOffline
	if reading := h.check(objective); reading.State != PatrolWatchChecking || len(h.notified) != 0 {
		t.Fatalf("one failed check must not report: %+v, %d notified", reading, len(h.notified))
	}
	for range 3 {
		if reading := h.check(objective); reading.State != PatrolWatchTripped || reading.TrippedAt == nil {
			t.Fatalf("stopped: %+v", reading)
		}
	}
	if len(h.notified) != 1 || h.notified[0].Title != "pihole has stopped" || !strings.Contains(h.notified[0].Description, objective.Brief) {
		t.Fatalf("want one notification quoting the request, got %+v", h.notified)
	}

	h.resource.Status = unifiedresources.StatusOnline
	h.check(objective)
	if open := h.open(); len(open) != 0 {
		t.Fatalf("recovery left findings open: %+v", open)
	}

	// The next stop is news again.
	h.resource.Status = unifiedresources.StatusOffline
	h.check(objective)
	h.check(objective)
	if len(h.notified) != 2 {
		t.Fatalf("a second stop notified %d times in total, want 2", len(h.notified))
	}
}

func TestPatrolWatchMissingDataNeitherReportsNorClears(t *testing.T) {
	h := newWatchHarness(t)
	objective := h.watch("Tell me if it stops running")
	h.gone = true
	for range 3 {
		if reading := h.check(objective); reading.State != PatrolWatchUnknown {
			t.Fatalf("missing resource: %+v", reading)
		}
	}
	h.gone = false
	h.resource.LastSeen = h.now.Add(-time.Hour)
	h.resource.Status = unifiedresources.StatusOffline
	if reading := h.check(objective); reading.State != PatrolWatchUnknown || len(h.notified) != 0 {
		t.Fatalf("stale data: %+v", reading)
	}

	h.resource.LastSeen = time.Time{}
	h.check(objective)
	h.check(objective)
	h.gone = true
	h.check(objective)
	if len(h.open()) != 1 {
		t.Fatalf("losing sight of the resource closed its finding")
	}
}

func TestPatrolWatchResolvedByHandStaysQuietUntilItReturns(t *testing.T) {
	h := newWatchHarness(t)
	objective := h.watch("Tell me if it stops running")
	h.resource.Status = unifiedresources.StatusOffline
	h.check(objective)
	h.check(objective)
	if !h.patrol.findings.Resolve(h.open()[0].ID, false) {
		t.Fatal("resolve failed")
	}
	h.check(objective)
	h.check(objective)
	if len(h.notified) != 1 {
		t.Fatalf("notified %d times for one problem", len(h.notified))
	}
}

func TestPatrolWatchClosesItsFindingWhenRemoved(t *testing.T) {
	for _, pause := range []bool{true, false} {
		h := newWatchHarness(t)
		objective := h.watch("Tell me if it stops running")
		h.resource.Status = unifiedresources.StatusOffline
		h.check(objective)
		h.check(objective)
		// Dismissed findings must close too, or they would outlive the watch.
		if !h.patrol.findings.Snooze(h.open()[0].ID, 24*time.Hour) {
			t.Fatal("snooze failed")
		}
		current, _ := h.store.Get(objective.ID, h.now)
		if pause {
			paused := PatrolObjectivePaused
			if _, err := h.store.Update(objective.ID, UpdatePatrolObjectiveInput{ExpectedRevision: current.Revision, Status: &paused}, h.now); err != nil {
				t.Fatal(err)
			}
		} else if err := h.store.Delete(objective.ID, current.Revision); err != nil {
			t.Fatal(err)
		}
		h.patrol.sweepObjectives(h.now.Add(time.Second), false)
		if open := h.open(); len(open) != 0 {
			t.Fatalf("pause=%t left %+v open", pause, open)
		}
	}
}

type watchMaintenance struct{ until time.Time }

func (m *watchMaintenance) OperatorStateProjection(_ string, now time.Time) (ResourceOperatorStateProjection, bool) {
	if m.until.IsZero() {
		return ResourceOperatorStateProjection{}, false
	}
	return ResourceOperatorStateProjection{MaintenanceWindow: &ResourceOperatorStateMaintenanceWindow{EndAt: m.until}}, true
}

func TestPatrolWatchReportsAProblemThatOutlastsMaintenance(t *testing.T) {
	h := newWatchHarness(t)
	maintenance := &watchMaintenance{until: h.now.Add(time.Hour)}
	h.patrol.findings.SetResourceOperatorStateProvider(maintenance)
	objective := h.watch("Tell me if it stops running")
	h.resource.Status = unifiedresources.StatusOffline
	for range 4 {
		h.check(objective)
	}
	for _, finding := range h.notified {
		if finding.IsActive() {
			t.Fatalf("maintenance should keep this quiet: %+v", finding)
		}
	}
	h.notified = nil
	maintenance.until = time.Time{}
	h.check(objective)
	h.check(objective)
	if len(h.notified) != 1 || !h.notified[0].IsActive() {
		t.Fatalf("after maintenance want one live report, got %+v", h.notified)
	}
}

func diskHistory(end time.Time, days int, from, perDay float64) []MetricPoint {
	var points []MetricPoint
	for hour := 0; hour <= days*24; hour++ {
		points = append(points, MetricPoint{
			Timestamp: end.Add(time.Duration(hour-days*24) * time.Hour),
			Value:     from + perDay*float64(hour)/24,
		})
	}
	return points
}

func TestPatrolWatchPredictsADiskFilling(t *testing.T) {
	for name, tc := range map[string]struct {
		used    float64
		history func(time.Time) []MetricPoint
		want    PatrolWatchState
		summary string
	}{
		"fills soon": {90, func(end time.Time) []MetricPoint { return diskHistory(end, 6, 78, 2) }, PatrolWatchTripped, "fills in about 5 days"},
		"steady":     {60, func(end time.Time) []MetricPoint { return diskHistory(end, 6, 60, 0) }, PatrolWatchOK, "not filling up"},
		"too little history": {50, func(end time.Time) []MetricPoint {
			return diskHistory(end, 6, 20, 40)[:10]
		}, PatrolWatchOK, "a day of history"},
		"nearly full already": {97, func(time.Time) []MetricPoint { return nil }, PatrolWatchTripped, "97% full"},
		// One clean-up and refill is not a trend.
		"sawtooth": {80, func(end time.Time) []MetricPoint {
			points := diskHistory(end, 6, 0, 0)
			for i := range points {
				points[i].Value = 60 + float64(i%24)
			}
			return points
		}, PatrolWatchOK, "not filling up"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newWatchHarness(t)
			h.resource.Metrics.Disk.Percent = tc.used
			h.patrol.SetWatchHistory(func(string, time.Duration) []MetricPoint { return tc.history(h.now) })
			objective := h.watch("Tell me if the disk will fill up within 7 days")
			h.check(objective)
			reading := h.check(objective)
			if reading.State != tc.want || !strings.Contains(reading.Summary, tc.summary) {
				t.Fatalf("got %+v, want %s containing %q", reading, tc.want, tc.summary)
			}
			if (tc.want == PatrolWatchTripped) != (len(h.notified) == 1) {
				t.Fatalf("notified %d times", len(h.notified))
			}
		})
	}
}

func TestPatrolWatchLooksAtTheFullestFilesystem(t *testing.T) {
	h := newWatchHarness(t)
	h.resource.Proxmox = &unifiedresources.ProxmoxData{Disks: []unifiedresources.DiskInfo{
		{Mountpoint: "/", Total: 100, Used: 20}, {Mountpoint: "/data", Total: 100, Used: 93},
	}}
	objective := h.watch("Tell me if the disk goes over 90%")
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || reading.Summary != "93% full on /data." {
		t.Fatalf("got %+v", reading)
	}
}

func TestPatrolWatchOnlyTakesWhatItCanRead(t *testing.T) {
	h := newWatchHarness(t)
	if objective := h.watch("Make sure ad blocking works"); objective.Observer != nil {
		t.Fatalf("unclear text became a watch: %+v", objective.Observer)
	}
	// A model cannot install one by proposing the format itself.
	objective, err := h.store.Create(CreatePatrolObjectiveInput{Brief: "Something only a model reads", ResourceIDs: []string{"pihole"}}, h.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.ProposeObserver(objective.ID, ProposePatrolObserverInput{
		ExpectedRevision: objective.Revision, EvidenceFit: PatrolObserverEvidenceFitDirect, Interpretation: "x",
		TriggerKinds: []PatrolObserverTriggerKind{PatrolObserverTriggerInterval},
		ProbeJSON:    `{"runtime":"pulse-watch/v1","watch":{"kind":"running"}}`, WakeEvidence: "x", RequirementsJSON: `{}`,
	}, h.now); err != nil {
		t.Fatal(err)
	}
	h.patrol.processObjectiveObservers(h.now)
	got, _ := h.store.Get(objective.ID, h.now)
	if got.Observer == nil || got.Observer.State != PatrolObserverRejected {
		t.Fatalf("model-proposed watch was accepted: %+v", got.Observer)
	}
}

func TestPatrolReadInstructionSaysWhatIsMissing(t *testing.T) {
	h := newWatchHarness(t)
	h.resource.Metrics.Disk = nil
	readings, ok := h.patrol.ReadInstruction("Tell me if it stops, and warn me if the disk goes over 90%. Keep the packages updated.", "pihole")
	if !ok || len(readings) != 3 {
		t.Fatalf("got %+v", readings)
	}
	if !readings[0].Ready || readings[1].Ready || readings[2].Ready {
		t.Fatalf("got %+v", readings)
	}
	if !strings.Contains(readings[1].Detail, "can't see disk use") || readings[2].Kind != PatrolInstructionDo || readings[2].Brief != "" {
		t.Fatalf("got %+v", readings)
	}
	if _, ok := h.patrol.ReadInstruction("anything", "missing"); ok {
		t.Fatal("read an instruction for a resource that does not exist")
	}
}

func TestPatrolWatchReportsAHostThatGoesQuiet(t *testing.T) {
	h := newWatchHarness(t)
	h.resource.Type = unifiedresources.ResourceTypeAgent
	h.resource.Status = unifiedresources.StatusOffline
	h.resource.LastSeen = h.now.Add(-time.Hour)
	objective := h.watch("Tell me if it stops running")

	// Right after a restart a healthy host is still listed as offline.
	h.patrol.watchRuntime.startedAt = h.now.Add(5 * time.Minute)
	if reading := h.check(objective); reading.State != PatrolWatchUnknown {
		t.Fatalf("while Pulse settles: %+v", reading)
	}
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || len(h.notified) != 1 || h.notified[0].Title != "pihole has gone offline" {
		t.Fatalf("got %+v, notified %+v", reading, h.notified)
	}
}
