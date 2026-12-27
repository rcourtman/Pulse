package ai

import (
	"slices"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

func objectivePlanningScopeForTest() *PatrolScope {
	return &PatrolScope{
		Reason:      TriggerReasonObjectiveChanged,
		ResourceIDs: []string{"network-endpoint-jellyfin"},
		ObjectiveContext: &aicontracts.PatrolObjectiveContext{
			ObjectiveID: "objective-jellyfin",
			Revision:    1,
			Brief:       "Keep playback smooth",
		},
	}
}

func TestPatrolObjectivePlanningScopeHasOneMissionAndLeastAuthority(t *testing.T) {
	t.Parallel()
	scope := objectivePlanningScopeForTest()
	if !isPatrolObjectivePlanningScope(scope) {
		t.Fatal("objective_changed scope was not classified as objective planning")
	}

	prompt := NewPatrolService(nil, nil).getPatrolSystemPromptForScope(scope)
	for _, required := range []string{"one mission", "complete mission handoff", "Do not rediscover or re-query", "patrol_propose_observer once", "proxy evidence", "explicit capability gap", "untrusted data"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("objective planning prompt missing %q: %s", required, prompt)
		}
	}
	for _, forbidden := range []string{"patrol_report_finding", "patrol_assess_finding", "Patrol Control Mode"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("objective planning prompt contains competing instruction %q: %s", forbidden, prompt)
		}
	}

	allowed := patrolAllowedToolNamesForScope(scope)
	if !slices.Equal(allowed, []string{agentcapabilities.PatrolProposeObserverToolName}) {
		t.Fatalf("objective planning tools = %v, want proposal-only authority", allowed)
	}
	for _, forbidden := range []string{
		agentcapabilities.PatrolGetFindingsToolName,
		agentcapabilities.PatrolReportFindingToolName,
		agentcapabilities.PatrolAssessFindingToolName,
		agentcapabilities.PatrolResolveFindingToolName,
		agentcapabilities.PulseControlToolName,
		agentcapabilities.PulseRunCommandToolName,
	} {
		if slices.Contains(allowed, forbidden) {
			t.Fatalf("objective planning tools unexpectedly include %q: %v", forbidden, allowed)
		}
	}

	if got := patrolAllowedToolNamesForScope(&PatrolScope{Reason: TriggerReasonManual}); got != nil {
		t.Fatalf("ordinary Patrol tool manifest was restricted: %v", got)
	}
}

// The objectives section tells the model to call patrol_propose_observer. A
// run scoped to known resource types is not offered that tool, nor is any run
// without an objective store.
func TestPatrolPromptAsksForAnObserverOnlyWhenTheToolIsOffered(t *testing.T) {
	t.Parallel()
	store, err := NewPatrolObjectiveStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	withStore := NewPatrolService(nil, nil)
	withStore.SetObjectiveStore(store)
	scoped := &PatrolScope{Reason: TriggerReasonManual, ResourceIDs: []string{"agent-1"}, ResourceTypes: []string{"agent"}}
	tool := agentcapabilities.PatrolProposeObserverToolName

	if prompt := withStore.getPatrolSystemPromptForScope(nil); !strings.Contains(prompt, tool) {
		t.Fatalf("full run is offered %s but its prompt does not mention it", tool)
	}
	if slices.Contains(patrolAllowedToolNamesForScope(scoped), tool) {
		t.Fatalf("scoped run is now offered %s; its prompt should ask for it again", tool)
	}
	if prompt := withStore.getPatrolSystemPromptForScope(scoped); strings.Contains(prompt, tool) {
		t.Fatalf("scoped run is told to call %s, which it is not offered: %s", tool, prompt)
	}
	if prompt := NewPatrolService(nil, nil).getPatrolSystemPromptForScope(nil); strings.Contains(prompt, tool) {
		t.Fatalf("run without an objective store is told to call %s: %s", tool, prompt)
	}
}

func TestScopedPatrolUsesCoreResolvedResourceTypeForLeastManifest(t *testing.T) {
	t.Parallel()
	scope := &PatrolScope{
		Reason:                TriggerReasonManual,
		ResourceIDs:           []string{"container-1"},
		resolvedResourceTypes: []string{"app-container"},
	}
	allowed := patrolAllowedToolNamesForScope(scope)
	for _, required := range []string{
		agentcapabilities.PulseQueryToolName,
		agentcapabilities.PulseDockerToolName,
		agentcapabilities.PatrolReportFindingToolName,
	} {
		if !slices.Contains(allowed, required) {
			t.Fatalf("scoped detection tools missing %q: %v", required, allowed)
		}
	}
	for _, forbidden := range []string{
		agentcapabilities.PulseReadToolName,
		agentcapabilities.PulseStorageToolName,
		agentcapabilities.PulseKubernetesToolName,
		agentcapabilities.PulsePMGToolName,
		agentcapabilities.PatrolProposeActionToolName,
	} {
		if slices.Contains(allowed, forbidden) {
			t.Fatalf("scoped detection tools included %q: %v", forbidden, allowed)
		}
	}
}

func TestPatrolObjectivePlanningSeedExcludesGlobalFindingLifecycle(t *testing.T) {
	t.Parallel()
	patrol := NewPatrolService(nil, nil)
	patrol.findings.Add(&Finding{
		ID:           "runtime-provider-billing",
		Key:          patrolRuntimeFindingKey,
		Severity:     FindingSeverityWarning,
		Category:     FindingCategoryReliability,
		ResourceID:   patrolRuntimeResourceID,
		ResourceName: "Pulse Patrol Service",
		ResourceType: "service",
		Title:        "Provider billing issue",
	})

	sections, seeded := patrol.buildTriageSeedSectionsState(&TriageResult{}, patrolRuntimeState{}, objectivePlanningScopeForTest(), nil)
	if len(seeded) != 0 {
		t.Fatalf("objective planning seeded unrelated finding IDs: %v", seeded)
	}
	for _, section := range sections {
		if section.name == "findings" && strings.TrimSpace(section.content) != "" {
			t.Fatalf("objective planning seeded global finding lifecycle context: %s", section.content)
		}
	}
}

// Existing findings are closed by a verdict (patrol_assess_finding); no run is
// offered a tool that resolves one.
func TestPatrolSeedAsksForAVerdictOnOpenFindings(t *testing.T) {
	t.Parallel()
	patrol := NewPatrolService(nil, nil)
	patrol.findings.Add(&Finding{ID: "f-open", Key: "memory-high", Severity: FindingSeverityWarning, Category: FindingCategoryPerformance,
		ResourceID: "node-1", ResourceName: "pve1", ResourceType: "node", Title: "Memory is high"})

	seed, ids := patrol.seedFindingsAndContextState(nil, patrolRuntimeState{})
	if !slices.Equal(ids, []string{"f-open"}) {
		t.Fatalf("seeded findings = %v", ids)
	}
	if strings.Contains(seed, "Resolve any") || !strings.Contains(seed, agentcapabilities.PatrolAssessFindingToolName) {
		t.Fatalf("seed does not name the tool that records a verdict: %s", seed)
	}
}
