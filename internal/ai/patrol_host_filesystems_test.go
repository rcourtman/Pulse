package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestPatrolHostFilesystemCoverageAndVerdict(t *testing.T) {
	t.Parallel()
	host := unifiedresources.Resource{
		ID: "host-01", Name: "lab-host", Type: unifiedresources.ResourceTypeAgent,
		SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{unifiedresources.SourceAgent: {Status: "online", LastSeen: time.Now()}},
		Agent: &unifiedresources.AgentData{AgentID: "source-01", Disks: []unifiedresources.DiskInfo{
			{Mountpoint: "/", Total: 100, Used: 20, Free: 80, Usage: 20},
			{Mountpoint: "/media", Total: 100, Used: 99, Free: 1, Usage: 99},
			{Mountpoint: "/unavailable", Usage: 100},
		}},
	}
	view := unifiedresources.NewHostView(&host)
	state := patrolRuntimeState{readState: &mockReadState{hosts: []*unifiedresources.HostView{&view}}}
	p := NewPatrolService(nil, nil)
	p.SetConfig(PatrolConfig{AnalyzeHosts: true})
	triage := p.runDeterministicTriageState(t.Context(), state, nil, nil)
	seed, _ := p.buildTriageSeedContextState(triage, state, nil, nil)
	if triage.Summary.TotalHosts != 1 || len(triage.Flags) != 1 || triage.IsQuiet ||
		!strings.Contains(seed, "Scanned 1 resource") || !strings.Contains(seed, "/media") ||
		!strings.Contains(seed, "20.0% used") || strings.Contains(seed, "/unavailable") {
		t.Fatalf("host triage lost or fabricated readings: %+v\n%s", triage, seed)
	}
	result := &AIAnalysisResult{Response: "### Key Observations\nCould not identify the largest folder.", filesystemObservation: patrolFilesystemObservation(triage.hostFilesystems)}
	record := PatrolRunRecord{Status: "healthy", ResourcesChecked: 1}
	applyPatrolFilesystemVerdict(&record, result, "")
	record.AIAnalysis = patrolRunAIAnalysisForRecord(result, patrolRunAnalysisRecordContext{ResourcesChecked: 1})
	if record.Status != patrolRunObservations || record.FindingsSummary != "/media on lab-host is 99% full." || strings.Contains(record.AIAnalysis, "all clear") || !strings.Contains(record.AIAnalysis, record.FindingsSummary) || !strings.Contains(record.AIAnalysis, "largest folder") {
		t.Fatalf("misleading run: %+v", record)
	}
	for _, initial := range []string{"error", "issues_found", "critical"} {
		record := PatrolRunRecord{Status: initial, FindingsSummary: "Existing outcome"}
		applyPatrolFilesystemVerdict(&record, result, "")
		if record.Status != initial || record.FindingsSummary != "Existing outcome" {
			t.Fatalf("replaced prior outcome: %+v", record)
		}
	}
	state.ActiveAlerts = []models.Alert{{Type: "disk", ResourceID: "agent:source-01/disk:other"}}
	if text := patrolFilesystemObservationBriefing(patrolHostFilesystemReadings(state, nil, nil)); !strings.Contains(text, "No disk usage alert is active") {
		t.Fatal(text)
	}
	state.ActiveAlerts[0].ResourceID = "agent:source-01/disk:media"
	if text := patrolFilesystemObservationBriefing(patrolHostFilesystemReadings(state, nil, nil)); !strings.Contains(text, "A disk usage alert is active") {
		t.Fatal(text)
	}
	state.ActiveAlerts = nil
	rows := patrolHostFilesystemReadings(state, nil, &PatrolScope{AlertContext: &PatrolAlertContext{Mountpoint: "/"}})
	if len(rows) != 1 || patrolFilesystemObservation(rows) != "" {
		t.Fatalf("unrelated mount changed targeted verdict: %v", rows)
	}
	rows = patrolHostFilesystemReadings(state, map[string]bool{"host-01": true}, &PatrolScope{ResourceIDs: []string{"another-resource"}})
	if len(rows) != 0 {
		t.Fatal("correlated host changed an unrelated check")
	}
	scope := map[string]bool{"different-host": true}
	if got := patrolHostFilesystemReadings(state, scope, nil); len(got) != 0 {
		t.Fatalf("unrelated host leaked into scope: %v", got)
	}
	host.Agent.Disks[1].Usage = 50
	host.Agent.Disks[1].Used = 50
	host.Agent.Disks[1].Free = 50
	healthy := p.runDeterministicTriageState(t.Context(), state, nil, nil)
	if !healthy.IsQuiet || patrolFilesystemObservation(healthy.hostFilesystems) != "" {
		t.Fatalf("healthy control flagged: %+v", healthy)
	}
	host.Agent.Stale = true
	if got := patrolHostFilesystemReadings(state, nil, nil); len(got) != 0 {
		t.Fatalf("stale samples admitted: %v", got)
	}
	host.Agent.Stale = false
	p.SetConfig(PatrolConfig{AnalyzeHosts: false})
	disabled := p.runDeterministicTriageState(t.Context(), state, nil, nil)
	if disabled.Summary.TotalHosts != 0 || len(disabled.hostFilesystems) != 0 {
		t.Fatal("host analysis disabled but host included")
	}
}

func TestPatrolHostFilesystemThresholdMatchesMountPolicy(t *testing.T) {
	t.Parallel()
	mgr := alerts.NewManager()
	cfg := mgr.GetConfig()
	cfg.Overrides = map[string]alerts.ThresholdConfig{}
	cfg.Overrides["agent:source-01/disk:media"] = alerts.ThresholdConfig{Disk: &alerts.HysteresisThreshold{Trigger: 98, Clear: 95}}
	cfg.Overrides["agent:source-01/disk:off"] = alerts.ThresholdConfig{Disabled: true}
	mgr.UpdateConfig(cfg)
	adapter := NewAlertThresholdAdapter(mgr)
	host := models.Host{ID: "source-01"}
	for _, tc := range []struct {
		mount, device string
		want          float64
	}{
		{"/media", "/dev/nvme0n1p1", 98}, {"/other", "/dev/nvme0n1p1", 92}, {"/off", "/dev/sdb1", 0}, {"/", "/dev/sda1", 90},
	} {
		if _, got := adapter.GetHostFilesystemPolicy(host, models.Disk{Mountpoint: tc.mount, Device: tc.device}); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.mount, got, tc.want)
		}
	}
}
