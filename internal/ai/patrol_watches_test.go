package ai

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type watchHarness struct {
	t        *testing.T
	patrol   *PatrolService
	store    *PatrolObjectiveStore
	resource unifiedresources.Resource
	others   []unifiedresources.Resource
	gone     bool
	now      time.Time
	alerts   *alerts.Manager
	// notified holds each alert as it was sent, findings each finding.
	notified []*alerts.Alert
	findings []*Finding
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
		resources := append([]unifiedresources.Resource{h.resource}, h.others...)
		for i := range resources {
			if resources[i].LastSeen.IsZero() {
				resources[i].LastSeen = h.now
			}
		}
		return resources
	}})
	h.patrol.SetFindingNotifyCallback(func(f *Finding) { h.findings = append(h.findings, f) })
	h.alerts = alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(h.alerts.Stop)
	config := h.alerts.GetConfig()
	config.Enabled, config.ActivationState = true, alerts.ActivationActive
	h.alerts.UpdateConfig(config)
	h.alerts.SetAlertCallback(func(alert *alerts.Alert) { h.notified = append(h.notified, alert) })
	h.patrol.SetAlerts(h.alerts)
	return h
}

func (h *watchHarness) openAlerts() []alerts.Alert { return h.alerts.GetActiveAlerts() }

func (h *watchHarness) watch(brief string) PatrolObjective {
	h.t.Helper()
	return h.install(brief, h.resource.ID)
}

// install saves an instruction. Without resources it is about everything.
func (h *watchHarness) install(brief string, resourceIDs ...string) PatrolObjective {
	h.t.Helper()
	objective, err := h.store.Create(CreatePatrolObjectiveInput{Brief: brief, ResourceIDs: resourceIDs}, h.now)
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
	if len(h.notified) != 1 || h.notified[0].Message != "pihole has stopped. You asked: “Tell me if it stops running”." {
		t.Fatalf("want one notification quoting the request, got %+v", h.notified)
	}

	h.resource.Status = unifiedresources.StatusOnline
	h.check(objective)
	if open := h.openAlerts(); len(open) != 0 || len(h.findings) != 0 {
		t.Fatalf("recovery left alerts open: %+v, findings %+v", open, h.findings)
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
	if len(h.openAlerts()) != 1 {
		t.Fatalf("losing sight of the resource closed its alert")
	}
}

func TestPatrolWatchAcknowledgedStaysQuiet(t *testing.T) {
	h := newWatchHarness(t)
	objective := h.watch("Tell me if it stops running")
	h.resource.Status = unifiedresources.StatusOffline
	h.check(objective)
	h.check(objective)
	if err := h.alerts.AcknowledgeAlert(h.openAlerts()[0].ID, "admin"); err != nil {
		t.Fatal(err)
	}
	h.check(objective)
	h.check(objective)
	if open := h.openAlerts(); len(h.notified) != 1 || len(open) != 1 || !open[0].Acknowledged {
		t.Fatalf("notified %d times for one problem, open %+v", len(h.notified), open)
	}
}

func TestPatrolWatchClosesItsAlertWhenRemoved(t *testing.T) {
	for _, pause := range []bool{true, false} {
		h := newWatchHarness(t)
		objective := h.watch("Tell me if it stops running")
		h.resource.Status = unifiedresources.StatusOffline
		h.check(objective)
		h.check(objective)
		var recovered atomic.Bool
		h.alerts.SetResolvedCallback(func(string) { recovered.Store(true) })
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
		if open := h.openAlerts(); len(open) != 0 || recovered.Load() {
			t.Fatalf("pause=%t left %+v open, said it recovered: %t", pause, open, recovered.Load())
		}
	}
}

func TestPatrolWatchReportsAProblemThatOutlastsMaintenance(t *testing.T) {
	h := newWatchHarness(t)
	maintenance := true
	h.alerts.SetOperatorIntentContextResolver(func(string, time.Time) (alerts.OperatorIntentContext, bool) {
		if !maintenance {
			return alerts.OperatorIntentContext{}, false
		}
		start, end := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		return alerts.OperatorIntentContext{MaintenanceStartAt: &start, MaintenanceEndAt: &end}, true
	})
	objective := h.watch("Tell me if it stops running")
	h.resource.Status = unifiedresources.StatusOffline
	for range 4 {
		h.check(objective)
	}
	if len(h.notified) != 0 || len(h.openAlerts()) != 0 {
		t.Fatalf("maintenance should keep this quiet: %+v", h.notified)
	}
	maintenance = false
	h.check(objective)
	h.check(objective)
	if len(h.notified) != 1 {
		t.Fatalf("after maintenance want one report, got %+v", h.notified)
	}
}

func TestPatrolWatchSaysWhenAlertsAreOff(t *testing.T) {
	h := newWatchHarness(t)
	config := h.alerts.GetConfig()
	config.ActivationState = alerts.ActivationSnoozed
	h.alerts.UpdateConfig(config)
	objective := h.watch("Tell me if it stops running")
	h.resource.Status = unifiedresources.StatusOffline
	h.check(objective)
	reading := h.check(objective)
	if reading.State != PatrolWatchTripped || reading.Summary != "Stopped. Alert notifications are off, so Pulse won't message you." || len(h.notified) != 0 {
		t.Fatalf("got %+v, notified %+v", reading, h.notified)
	}
}

func TestPatrolWatchesTakeOverFromTheirOldFindings(t *testing.T) {
	h := newWatchHarness(t)
	old := &Finding{ID: "patrol-watch:o1:pihole:1", Severity: FindingSeverityWarning, Category: FindingCategoryReliability,
		ResourceID: "pihole", ResourceName: "pihole", Title: "pihole has stopped", DetectedAt: h.now, LastSeenAt: h.now}
	h.patrol.findings.Add(old)
	h.patrol.StartWatches(context.Background())
	defer h.patrol.StopWatches()
	if open := h.open(); len(open) != 0 {
		t.Fatalf("left open: %+v", open)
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
		"one jump": {85, func(end time.Time) []MetricPoint {
			points := diskHistory(end, 6, 61, 0)
			for i := len(points) / 2; i < len(points); i++ {
				points[i].Value = 85
			}
			return points
		}, PatrolWatchOK, "not filling up"},
		"one jump with small changes": {85, func(end time.Time) []MetricPoint {
			points := diskHistory(end, 6, 60, 0)
			for i := range points {
				points[i].Value += float64(i%5) / 4
				if i >= 60 {
					points[i].Value += 24
				}
			}
			return points
		}, PatrolWatchOK, "not filling up"},
		"daily increases": {85, func(end time.Time) []MetricPoint {
			points := diskHistory(end, 6, 61, 0)
			for i := range points {
				points[i].Value += 4 * float64(i/24)
			}
			return points
		}, PatrolWatchTripped, "fills in about 4 days"},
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

func TestPatrolWatchForecastUsesTheDiskWithHistory(t *testing.T) {
	agent := &unifiedresources.AgentData{Disks: []unifiedresources.DiskInfo{
		{Mountpoint: "/", Total: 100, Used: 85, Usage: 85},
		{Mountpoint: "/mnt/archive", Total: 100, Used: 87, Usage: 87},
	}}
	h := newRoundHarness(t, unifiedresources.Resource{
		ID: "nas", Name: "nas", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline, Agent: agent,
		Metrics: &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 85}},
	})
	h.patrol.SetWatchHistory(func(string, time.Duration) []MetricPoint { return diskHistory(h.now, 6, 61, 4) })
	h.round(0)
	if check := h.check("nas", PatrolRoundDisk); check.State != PatrolRoundAttention || check.Summary != "85% full on /. At this rate it fills in about 4 days." {
		t.Errorf("the root is growing: %+v", check)
	}
	agent.Disks[1].Used, agent.Disks[1].Usage = 95, 95
	h.round(time.Minute)
	if check := h.check("nas", PatrolRoundDisk); check.State != PatrolRoundAttention || check.Summary != "The disk on /mnt/archive is 95% full." {
		t.Errorf("the archive is full: %+v", check)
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

// An instruction reaches neither an investigation nor the checks on an action,
// so a model must not be offered as the way to keep something from changing.
func TestPatrolReadInstructionDoesNotPromiseToLeaveThingsAlone(t *testing.T) {
	h := newWatchHarness(t)
	h.patrol.aiService = &Service{cfg: &config.AIConfig{Enabled: true}, provider: &mockProvider{}}
	h.patrol.config.Enabled = true
	readings, _ := h.patrol.ReadInstruction("Tell me if DNS is slow. Never restart it.", "pihole")
	if len(readings) != 2 || !readings[0].Ready {
		t.Fatalf("want the first part offered to the model, got %+v", readings)
	}
	if readings[1].Ready || readings[1].Brief != "" || !strings.Contains(readings[1].Detail, "Never auto-remediate") {
		t.Fatalf("got %+v", readings[1])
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
	if reading := h.check(objective); reading.State != PatrolWatchTripped || len(h.notified) != 1 || !strings.HasPrefix(h.notified[0].Message, "pihole has gone offline.") {
		t.Fatalf("got %+v, notified %+v", reading, h.notified)
	}
}

func TestPatrolReadsAnUnclearInstructionOnce(t *testing.T) {
	h := newWatchHarness(t)
	objective := h.watch("Tell me if the vibes are off")
	h.patrol.sweepObjectives(h.now, false)
	runtime := h.patrol.watchRuntime
	if _, known := runtime.unreadable[objective.ID]; !known {
		t.Fatal("the wording was not remembered")
	}
	// The same words can be clear for a machine with another name.
	if _, ok := runtime.readBrief(objective.ID, "Tell me if web stops", "db", false); ok {
		t.Fatal("web is not db")
	}
	if _, ok := runtime.readBrief(objective.ID, "Tell me if web stops", "web", false); !ok {
		t.Fatal("a renamed machine was not read again")
	}
	runtime.unreadable["deleted"] = patrolUnreadableBrief{}
	h.patrol.sweepObjectives(h.now, false)
	if _, known := runtime.unreadable["deleted"]; known {
		t.Fatal("a deleted instruction was kept")
	}
}

func watchedContainer(name string, status unifiedresources.ResourceStatus) unifiedresources.Resource {
	return unifiedresources.Resource{ID: name, Name: name, Type: unifiedresources.ResourceTypeSystemContainer, Status: status}
}

func TestPatrolWatchesEverythingWithoutAModel(t *testing.T) {
	h := newWatchHarness(t)
	h.others = []unifiedresources.Resource{
		watchedContainer("db", unifiedresources.StatusOnline),
		// Stopped before the watch began, so not news.
		watchedContainer("old", unifiedresources.StatusOffline),
	}
	objective := h.install("Tell me if anything stops running")
	if reading := h.check(objective); reading.State != PatrolWatchOK || reading.Summary != "All 2 are fine." {
		t.Fatalf("running: %+v", reading)
	}

	h.others[0].Status = unifiedresources.StatusOffline
	h.check(objective)
	reading := h.check(objective)
	if reading.State != PatrolWatchTripped || len(h.notified) != 1 || !strings.HasPrefix(h.notified[0].Message, "db has stopped.") {
		t.Fatalf("stopped: %+v, notified %+v", reading, h.notified)
	}

	// One added later is watched too, once it has run.
	h.others = append(h.others, watchedContainer("web", unifiedresources.StatusOnline))
	h.check(objective)
	h.others[2].Status = unifiedresources.StatusOffline
	h.check(objective)
	h.check(objective)
	if len(h.notified) != 2 || !strings.HasPrefix(h.notified[1].Message, "web has stopped.") {
		t.Fatalf("a new container's stop: notified %+v", h.notified)
	}
}

func TestPatrolWatchOnEverythingClosesTheAlertOfARemovedResource(t *testing.T) {
	h := newWatchHarness(t)
	h.others = []unifiedresources.Resource{watchedContainer("db", unifiedresources.StatusOnline)}
	objective := h.install("Tell me if anything stops running")
	h.check(objective)
	h.others[0].Status = unifiedresources.StatusOffline
	h.check(objective)
	h.check(objective)

	h.others = nil
	h.check(objective)
	if len(h.openAlerts()) != 1 {
		t.Fatal("losing sight of a resource closed its alert at once")
	}
	for range 3 {
		h.check(objective)
	}
	if open := h.openAlerts(); len(open) != 0 {
		t.Fatalf("the alert of a removed resource stayed open: %+v", open)
	}
}

func TestPatrolWatchOnEverythingSkipsWhatHasNoReading(t *testing.T) {
	h := newWatchHarness(t)
	h.others = []unifiedresources.Resource{watchedContainer("db", unifiedresources.StatusOnline)}
	objective := h.install("Tell me if any disk goes over 80%")
	if reading := h.check(objective); reading.State != PatrolWatchOK {
		t.Fatalf("a container without a disk reading: %+v", reading)
	}
	h.resource.Metrics.Disk.Percent = 91
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || len(h.notified) != 1 {
		t.Fatalf("full disk: %+v, notified %d", reading, len(h.notified))
	}
}

func TestPatrolLeavesAnUnclearInstructionForEverythingToAModel(t *testing.T) {
	h := newWatchHarness(t)
	for brief, waits := range map[string]bool{
		"Tell me if anything stops running": false,
		"Tell me if pihole stops running":   true,
		"Tell me if the vibes are off":      true,
	} {
		objective := h.install(brief)
		if got := h.patrol.WaitsForModel(objective); got != waits {
			t.Errorf("%q waits for a model = %v, want %v", brief, got, waits)
		}
	}
}

// Pulse keeps history of a machine's main filesystem, not of each one.
func TestPatrolWatchPredictsOnlyTheFilesystemItHasHistoryOf(t *testing.T) {
	for name, tc := range map[string]struct {
		perDay  float64
		want    PatrolWatchState
		summary string
	}{
		"main one is level": {0, PatrolWatchOK, "85% full on /data. Patrol can't predict when that fills, because Pulse keeps no history of it."},
		"main one fills":    {8, PatrolWatchTripped, "60% full on /. At this rate it fills in about 5 days."},
	} {
		t.Run(name, func(t *testing.T) {
			h := newWatchHarness(t)
			h.resource.Type = unifiedresources.ResourceTypeAgent
			h.resource.Metrics.Disk.Percent = 60
			h.resource.Agent = &unifiedresources.AgentData{Disks: []unifiedresources.DiskInfo{
				{Mountpoint: "/", Total: 100, Used: 60, Usage: 60}, {Mountpoint: "/data", Total: 100, Used: 85, Usage: 85},
			}}
			h.patrol.SetWatchHistory(func(string, time.Duration) []MetricPoint { return diskHistory(h.now, 6, 60-6*tc.perDay, tc.perDay) })
			objective := h.watch("Tell me if the disk will fill up within 7 days")
			h.check(objective)
			if reading := h.check(objective); reading.State != tc.want || reading.Summary != tc.summary {
				t.Fatalf("got %+v, want %s %q", reading, tc.want, tc.summary)
			}
		})
	}
}
