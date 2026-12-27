package ai

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A report under another key can be folded into an open finding. The findings
// list must then show what that finding became, and the model and the run
// record must get the ID of a finding that exists.
func TestReportFoldedIntoAnOpenFindingUpdatesTheOneThatIsShown(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	shown := map[string]FindingSeverity{}
	ps.SetUnifiedFindingCallback(func(f *Finding) bool {
		shown[f.ID] = f.Severity
		return false
	})
	state := newPatrolRuntimeState(models.StateSnapshot{
		VMs: []models.VM{{ID: "lab:pve1:101", VMID: 101, Name: "gitea", Status: "running", Memory: models.Memory{Usage: 96}}},
	})
	report := tools.PatrolFindingInput{
		Key: "memory-high", Severity: "warning", Category: "performance",
		ResourceID: "lab:pve1:101", ResourceName: "gitea", ResourceType: "vm",
		Title: "gitea is nearly out of memory", Description: "Memory is at 96%.",
		Recommendation: "Give it more memory.", Evidence: "Memory 96%.",
	}
	first, _, err := newPatrolFindingCreatorAdapterState(ps, state).CreateFinding(report)
	if err != nil {
		t.Fatal(err)
	}

	report.Key, report.Severity = "memory-exhausted", "critical"
	secondRun := newPatrolFindingCreatorAdapterState(ps, state)
	id, isNew, err := secondRun.CreateFinding(report)
	if err != nil || isNew || id != first {
		t.Fatalf("second report = (%q, new %t, %v), want existing %q", id, isNew, err, first)
	}
	if got := secondRun.getReportedFindingIDs(); len(got) != 1 || got[0] != first {
		t.Errorf("run reported %v, want [%s]", got, first)
	}
	if len(shown) != 1 || shown[first] != FindingSeverityCritical {
		t.Errorf("findings list shows %v, want %s as critical", shown, first)
	}
}
