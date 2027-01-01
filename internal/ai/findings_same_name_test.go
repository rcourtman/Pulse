package ai

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Every Proxmox node has a storage called "local". Two of them filling up are
// two problems, each on its own node.
func TestPatrolReportsSameNamedStoragesOnDifferentNodesSeparately(t *testing.T) {
	t.Parallel()
	storage := func(node string) models.Storage {
		return models.Storage{
			ID: "lab-" + node + "-local", Name: "local", Node: node, Instance: "lab", Type: "dir",
			Status: "available", Enabled: true, Active: true, Total: 100, Used: 96, Free: 4, Usage: 96,
		}
	}
	snapshot := models.StateSnapshot{Storage: []models.Storage{storage("pve1"), storage("pve2")}}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	state := newPatrolRuntimeState(snapshot)
	state.readState = registry

	ids := map[string]string{}
	for _, pool := range registry.StoragePools() {
		ids[pool.Node()] = pool.ID()
	}
	if ids["pve1"] == "" || ids["pve2"] == "" || ids["pve1"] == ids["pve2"] {
		t.Fatalf("fixture storages = %v, want one per node", ids)
	}

	ps := NewPatrolService(nil, nil)
	adapter := newPatrolFindingCreatorAdapterState(ps, state)
	report := func(node string) (string, bool) {
		t.Helper()
		id, isNew, err := adapter.CreateFinding(tools.PatrolFindingInput{
			ResourceID: ids[node], ResourceName: "local", ResourceType: "storage",
			Key: "storage-usage", Severity: "warning", Category: "capacity",
			Title: "Storage local on " + node + " at 96%", Description: "Storage local is nearly full.",
			Evidence: node + " usage 96%",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id, isNew
	}
	for _, node := range []string{"pve1", "pve2"} {
		id, isNew := report(node)
		stored := ps.findings.Get(id)
		if !isNew || stored == nil {
			t.Fatalf("local on %s was folded into another finding: %+v", node, ps.findings.GetActive(FindingSeverityInfo))
		}
		if stored.Node != node || stored.ResourceID != ids[node] {
			t.Errorf("finding for %s is on node %q, resource %q", node, stored.Node, stored.ResourceID)
		}
	}
}

// A finding saved before findings carried a node learns it when it is seen
// again, and does not take it from another resource's report.
func TestFindingWithoutANodeTakesOnlyItsOwnResourcesNode(t *testing.T) {
	t.Parallel()
	local := func(id, resourceID, node string) *Finding {
		return &Finding{
			ID: id, ResourceID: resourceID, ResourceName: "local", ResourceType: "storage", Node: node,
			Severity: FindingSeverityWarning, Category: FindingCategoryCapacity, Title: "Storage local nearly full",
		}
	}
	store := NewFindingsStore()
	store.Add(local("one", "storage-aaa", ""))
	store.Add(local("two", "storage-bbb", "pve2"))
	if got := store.Get("one").Node; got != "" {
		t.Fatalf("storage-aaa's finding took node %q from storage-bbb", got)
	}
	store.Add(local("one", "storage-aaa", "pve1"))
	if got := store.Get("one").Node; got != "pve1" {
		t.Fatalf("node after its own re-detection = %q, want pve1", got)
	}
	if !store.Add(local("two", "storage-bbb", "pve2")) {
		t.Fatal("the storage on pve2 is still folded into the one on pve1")
	}
}

// One pool can be listed under two IDs, by a node's short name and its full
// one, and a shared storage has no node of its own. Those stay one finding.
func TestOneStorageUnderTwoIDsStaysOneFinding(t *testing.T) {
	t.Parallel()
	for _, nodes := range [][2]string{{"pve1", "PVE1"}, {"pve1", "pve1.lan"}, {"pve1.lan", "pve1"}, {"", "pve2"}} {
		store := NewFindingsStore()
		for i, node := range nodes {
			isNew := store.Add(&Finding{
				ID: []string{"one", "two"}[i], ResourceID: []string{"storage-aaa", "storage-bbb"}[i],
				ResourceName: "tank", ResourceType: "storage", Node: node,
				Severity: FindingSeverityWarning, Category: FindingCategoryCapacity, Title: "Storage tank nearly full",
			})
			if isNew != (i == 0) {
				t.Errorf("nodes %q: report %d new = %v", nodes, i+1, isNew)
			}
		}
	}
}
