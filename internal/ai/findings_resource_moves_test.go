package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestReviewedFindingsFollowAChangedResourceID(t *testing.T) {
	const oldSource, oldCanonical, current = "lab:pve:101", "vm-9a46c82819226d76", "vm-64545d2bab0f12bc"
	resources := []unifiedresources.Resource{{
		ID: current, Type: unifiedresources.ResourceTypeVM, Name: "windows11",
		SupersededCanonicalIDs: []string{oldCanonical},
		Proxmox:                &unifiedresources.ProxmoxData{Instance: "lab", NodeName: "pve", VMID: 101},
	}}

	for _, oldID := range []string{oldSource, oldCanonical} {
		t.Run(oldID, func(t *testing.T) {
			ps := NewPatrolService(nil, nil)
			filed := generateFindingID(oldID, string(FindingCategoryReliability), "restart-loop")
			ps.findings.Add(&Finding{
				ID: filed, Key: "restart-loop", Severity: FindingSeverityWarning, Category: FindingCategoryReliability,
				ResourceID: oldID, ResourceName: "windows11", ResourceType: "vm", Title: "windows11 keeps restarting",
				DetectedAt: time.Now(), LastSeenAt: time.Now(),
			})
			if !ps.findings.Dismiss(filed, "expected_behavior", "known") {
				t.Fatal("dismiss failed")
			}
			ps.findings.AddSuppressionRule(oldID, "windows11", FindingCategorySecurity, "reviewed")

			ps.findings.adoptResourceIDs(supersededResourceIDs(resources))

			adapter := newPatrolFindingCreatorAdapterState(ps, patrolRuntimeState{})
			id, isNew, err := adapter.CreateFinding(tools.PatrolFindingInput{
				Key: "restart-loop", Severity: "warning", Category: "reliability", ResourceID: current,
				ResourceName: "windows11", ResourceType: "vm", Title: "windows11 keeps restarting", Description: "again",
			})
			if err != nil {
				t.Fatal(err)
			}
			if isNew || id != filed {
				t.Fatalf("dismissed finding came back as new: id=%s isNew=%v, want %s", id, isNew, filed)
			}
			if got := ps.findings.Get(filed); got.DismissedReason != "expected_behavior" || got.ResourceID != current {
				t.Fatalf("finding = %+v", got)
			}
			if got := ps.findings.GetByResource(current); len(got) == 0 && !ps.findings.HasFindingsForResource(current) {
				t.Fatal("finding is not indexed under the current resource ID")
			}
			if !ps.findings.MatchesSuppressionRule(current, FindingCategorySecurity) {
				t.Fatal("suppression rule no longer matches the resource")
			}
		})
	}
}

func TestSupersededResourceIDsLeavesOutAnAmbiguousID(t *testing.T) {
	moves := supersededResourceIDs([]unifiedresources.Resource{
		{ID: "vm-1", SupersededCanonicalIDs: []string{"shared", "vm-2", "old-1"}},
		{ID: "vm-2", SupersededCanonicalIDs: []string{"shared"}},
	})
	if len(moves) != 1 || moves["old-1"] != "vm-1" {
		t.Fatalf("moves = %v", moves)
	}
}

func TestAdoptResourceIDsKeepsNewerFindingAndRunsOnce(t *testing.T) {
	const oldID, current = "lab:pve:101", "vm-1"
	store := NewFindingsStore()
	add := func(resourceID string) string {
		id := generateFindingID(resourceID, string(FindingCategoryReliability), "restart-loop")
		store.Add(&Finding{
			ID: id, Key: "restart-loop", Severity: FindingSeverityWarning, Category: FindingCategoryReliability,
			ResourceID: resourceID, ResourceName: "windows11", ResourceType: "vm", Title: "windows11 keeps restarting: " + resourceID,
			DetectedAt: time.Now(), LastSeenAt: time.Now(),
		})
		return id
	}
	earlier, newer := add(oldID), add(current)
	if earlier == newer || store.Get(newer) == nil {
		t.Skip("the store folded the two findings into one")
	}
	if !store.Dismiss(earlier, "not_an_issue", "") {
		t.Fatal("dismiss failed")
	}

	moves := map[string]string{oldID: current}
	if store.adoptResourceIDs(moves) != 1 {
		t.Fatal("the earlier finding was not moved")
	}
	if again := store.adoptResourceIDs(moves); again != 0 {
		t.Fatalf("second pass moved %d more", again)
	}
	if id := store.continuedFindingID(newer, current, FindingCategoryReliability, "restart-loop"); id != newer {
		t.Fatalf("new reports go to %s, want the finding made since the upgrade", id)
	}
	if got := store.Get(newer); got.DismissedReason != "" {
		t.Fatalf("the newer finding was dismissed: %+v", got)
	}
}
