package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

func patrolEstateSeed(t *testing.T, snapshot models.StateSnapshot, vmwareRecords []unifiedresources.IngestRecord, budget int) (string, *TriageResult, *unifiedresources.ResourceRegistry) {
	t.Helper()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	if len(vmwareRecords) > 0 {
		registry.IngestRecords(unifiedresources.SourceVMware, vmwareRecords)
	}
	state := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))
	ps := NewPatrolService(nil, nil)
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	sections, _ := ps.buildTriageSeedSectionsState(triage, state, nil, nil)
	return ps.assembleSeedWithinBudget(sections, budget), triage, registry
}

// Pulse reads no backups of a vSphere guest, so it cannot say that one was
// never backed up, and a triggered alarm does not stop the machine.
func TestPatrolSeedDoesNotInventVMwareGuestState(t *testing.T) {
	t.Parallel()
	inventory := vmware.DefaultFixtures()
	inventory.CollectedAt = time.Now()
	seed, triage, _ := patrolEstateSeed(t, models.StateSnapshot{}, vmware.NewProvider(inventory).Records(), 100_000)
	poweredOn := 0
	for _, vm := range inventory.VMs {
		if vm.PowerState == "POWERED_ON" {
			poweredOn++
		}
	}
	if triage.Summary.RunningGuests != poweredOn {
		t.Errorf("running guests = %d, want the %d that are powered on", triage.Summary.RunningGuests, poweredOn)
	}
	for _, flag := range triage.Flags {
		if flag.Category == "backup" {
			t.Errorf("%s flagged %q", flag.ResourceName, flag.Reason)
		}
	}
	if !strings.Contains(seed, "Pulse does not read this platform's backups") || strings.Contains(seed, "| never |") {
		t.Errorf("seed does not say the backups are unknown:\n%s", seed)
	}
}

func TestTriageAlertTypeOfAConditionIsNotDiskUsage(t *testing.T) {
	t.Parallel()
	for alertType, want := range map[string]string{
		"backup-storage-incident": "Health Risk", "storage-incident": "Health Risk", "disk-health": "Health Risk", "disk-wearout": "Health Risk",
		"disk": "High Disk Usage", "backup-age": "Backup Risk",
	} {
		if got := triageFlagLabel(TriageFlag{Category: triageAlertCategory(alertType), Metric: triageAlertMetric(alertType)}); got != want {
			t.Errorf("%s is labelled %q, want %q", alertType, got, want)
		}
	}
}

func TestPatrolSeedSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()
	ps := &PatrolService{}
	sections := []seedSection{
		{priority: 0, name: "triage_overview", content: "overview\n"},
		{priority: 2, name: "triage_flags", content: strings.Repeat("flag row\n", 200), summary: "flags in short\n"},
		{priority: 2, name: "flagged_inventory", content: strings.Repeat("inventory row\n", 200)},
	}
	small := ps.assembleSeedWithinBudget(sections, 100)
	for _, want := range []string{"flags in short", "Shortened to fit this model's context: the flagged resource table.", "Left out to fit this model's context: flagged resource rows"} {
		if !strings.Contains(small, want) {
			t.Errorf("small seed lacks %q:\n%s", want, small)
		}
	}
	if large := ps.assembleSeedWithinBudget(sections, 100_000); strings.Contains(large, "# Not Shown") {
		t.Errorf("a complete seed claims something is missing:\n%s", large)
	}
}
