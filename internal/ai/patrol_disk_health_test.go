package ai

import (
	"strings"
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

// Alerts ignore the failure some Samsung NVMe disks report by mistake. Patrol
// must not call the same disk critical.
func TestPatrolIgnoresAFailureTheFirmwareIsKnownToMakeUp(t *testing.T) {
	now := time.Now().UTC()
	disk := func(device, model string) models.PhysicalDisk {
		return models.PhysicalDisk{
			ID: "pve-pve1-" + device, Instance: "pve", Node: "pve1", DevPath: "/dev/" + device, Model: model, Serial: "S-" + device,
			Type: "nvme", Health: "FAILED", Wearout: 98, LastChecked: now,
		}
	}
	ps := diskHealthPatrol(t, models.StateSnapshot{PhysicalDisks: []models.PhysicalDisk{disk("nvme0n1", "Samsung SSD 980 1TB"), disk("nvme1n1", "WD_BLACK SN770")}})
	flags := triageDiskHealthChecksState(ps.currentPatrolRuntimeState(), nil)
	if len(flags) != 1 || flags[0].ResourceName != "WD_BLACK SN770" {
		t.Fatalf("flags = %+v, want only the WD_BLACK", flags)
	}
}

func TestPatrolSeedReadsDiskWearTheRightWayRound(t *testing.T) {
	now := time.Now().UTC()
	nvme := func(device string, used, spare int) models.HostDiskSMART {
		return models.HostDiskSMART{Device: device, Model: "CT1000P3", Serial: "CT-" + device, Type: "nvme", Health: "PASSED",
			Attributes: &models.SMARTAttributes{PercentageUsed: diskCount(used), AvailableSpare: diskCount(spare)}}
	}
	seed := func(disks ...models.HostDiskSMART) string {
		ps := diskHealthPatrol(t, models.StateSnapshot{Hosts: []models.Host{diskHealthHost(now, disks...)}})
		return ps.seedHealthAndAlertsState(ps.currentPatrolRuntimeState(), nil, nil, ps.GetConfig(), now)
	}
	if got := seed(nvme("nvme0n1", 3, 100)); !strings.Contains(got, "All 1 disks healthy") {
		t.Errorf("a nearly new disk:\n%s", got)
	}
	got := seed(nvme("nvme0n1", 3, 100), nvme("nvme1n1", 8, 4))
	for _, want := range []string{"| Life left |", "| 97% |", "available spare=4%"} {
		if !strings.Contains(got, want) {
			t.Errorf("seed lacks %q:\n%s", want, got)
		}
	}
}
