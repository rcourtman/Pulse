package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func diskCount[T int | int64](v T) *T { return &v }

// diskHealthPatrol builds Patrol over the inventory Pulse makes of a snapshot,
// with the tools a run has.
func diskHealthPatrol(t *testing.T, snapshot models.StateSnapshot) *PatrolService {
	t.Helper()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	adapter := unifiedresources.NewUnifiedAIAdapter(registry)

	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model", PatrolAutonomyLevel: config.PatrolAutonomyMonitor}
	svc.provider = &mockProvider{}
	svc.SetChatService(&patrolMockChatService{executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{
		ReadState: registry, UnifiedResourceProvider: adapter, DiskHealthProvider: diskHealthHosts{registry},
	})})
	ps := NewPatrolService(svc, &patrolTestStateProvider{state: snapshot})
	ps.SetConfig(PatrolConfig{Enabled: true, Interval: time.Hour, AnalyzeNodes: true, AnalyzeGuests: true, AnalyzeStorage: true, AnalyzeHosts: true})
	ps.SetReadState(registry)
	ps.SetUnifiedResourceProvider(adapter)
	return ps
}

type diskHealthHosts struct {
	registry *unifiedresources.ResourceRegistry
}

func (h diskHealthHosts) GetHosts() []*unifiedresources.HostView { return h.registry.Hosts() }

func diskHealthRow(t *testing.T, ps *PatrolService, device string) patrolPhysicalDiskRow {
	t.Helper()
	for _, row := range patrolPhysicalDiskRows(ps.currentPatrolRuntimeState(), nil) {
		if row.devPath == device {
			return row
		}
	}
	t.Fatalf("%s is not in the inventory", device)
	return patrolPhysicalDiskRow{}
}

func diskHealthHost(now time.Time, disks ...models.HostDiskSMART) models.Host {
	return models.Host{
		ID: "nas-host", Hostname: "nas", MachineID: "machine-nas", Status: "online", LastSeen: now,
		Sensors: models.HostSensorSummary{SMART: disks},
	}
}

// Disks are named after their model, so two bad disks in one machine often
// share a name. Each is its own problem.
func TestPatrolKeepsFindingsOnDisksWithTheSameModelApart(t *testing.T) {
	now := time.Now().UTC()
	pending := &models.SMARTAttributes{PendingSectors: diskCount(int64(8))}
	ps := diskHealthPatrol(t, models.StateSnapshot{Hosts: []models.Host{diskHealthHost(now,
		models.HostDiskSMART{Device: "sda", Model: "WDC WD40EFRX", Serial: "WD-A", Type: "sata", Health: "PASSED", Attributes: pending},
		models.HostDiskSMART{Device: "sdb", Model: "WDC WD40EFRX", Serial: "WD-B", Type: "sata", Health: "PASSED", Attributes: pending},
	)}})
	for _, device := range []string{"sda", "sdb"} {
		row := diskHealthRow(t, ps, device)
		if _, _, err := newPatrolFindingCreatorAdapterState(ps, ps.currentPatrolRuntimeState(), nil).CreateFinding(tools.PatrolFindingInput{
			Key: "smart-failure", Severity: "critical", Category: "reliability",
			ResourceID: row.id, ResourceName: row.name, ResourceType: "physical_disk",
			Title: "Disk has unreadable sectors", Description: "SMART reports 8 pending sectors.", Evidence: "pending sectors=8",
		}); err != nil {
			t.Fatalf("%s: %v", device, err)
		}
	}
	if open := ps.findings.GetActive(FindingSeverityCritical); len(open) != 2 {
		t.Fatalf("open findings = %d, want one for each disk", len(open))
	}
}
