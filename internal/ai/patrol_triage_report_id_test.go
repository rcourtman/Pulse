package ai

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// The triage tables named resources without IDs, so a model filing a finding
// guessed one: "ct/gitea", "system-container/gitea", "node/pmxlab". The flag
// table and the inventory tables now carry each resource's canonical ID, and
// that ID is the one the report tool files under.
func TestPatrolTriageTablesCarryTheIDAFindingIsFiledUnder(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	stale := now.Add(-54 * time.Hour)
	snapshot := models.StateSnapshot{
		Nodes: []models.Node{{ID: "pve1-pmxlab", Name: "pmxlab", Instance: "pve1", Status: "online", Type: "node", LastSeen: now}},
		Containers: []models.Container{
			{ID: "pve1-pmxlab-111", VMID: 111, Name: "nextcloud", Node: "pmxlab", Instance: "pve1", Status: "running", Type: "lxc", LastSeen: now, LastBackup: stale},
			{ID: "pve1-pmxlab-112", VMID: 112, Name: "gitea", Node: "pmxlab", Instance: "pve1", Status: "running", Type: "lxc", LastSeen: now, LastBackup: stale},
		},
		Storage: []models.Storage{{ID: "pve1-pmxlab-local", Name: "local", Node: "pmxlab", Instance: "pve1", Type: "dir", Status: "available",
			Content: "backup", Enabled: true, Active: true, Total: 1000, Used: 500, LastSeen: now}},
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	state := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))

	var giteaID, nodeID string
	for _, r := range registry.List() {
		switch {
		case r.Type == unifiedresources.ResourceTypeSystemContainer && r.Name == "gitea":
			giteaID = r.ID
		case r.Type == unifiedresources.ResourceTypeAgent && r.Name == "pmxlab":
			nodeID = r.ID
		}
	}
	if giteaID == "" || nodeID == "" {
		t.Fatalf("registry lacks gitea or pmxlab: gitea=%q node=%q", giteaID, nodeID)
	}

	ps := NewPatrolService(nil, nil)
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	flags := formatTriageFlagsSection(triage)
	row := regexp.MustCompile(`(?m)^\| gitea \| (\S+) \| system-container \| [^|]*Backup`).FindStringSubmatch(flags)
	if row == nil {
		t.Fatalf("no gitea backup flag row with an ID:\n%s", flags)
	}
	if row[1] != giteaID {
		t.Fatalf("flag row ID = %q, want gitea's canonical ID %q", row[1], giteaID)
	}
	if summary := formatTriageFlagsSummary(triage); !strings.Contains(summary, "gitea ["+giteaID+"]") {
		t.Fatalf("the short form of the flags drops the ID:\n%s", summary)
	}

	cfg := DefaultPatrolConfig()
	inventory := ps.seedResourceInventoryState(state, nil, cfg, now, false, nil)
	for _, want := range []string{"| gitea | " + giteaID + " |", "| pmxlab | " + nodeID + " |"} {
		if !strings.Contains(inventory, want) {
			t.Fatalf("inventory lacks %q:\n%s", want, inventory)
		}
	}

	// The ID in the table is the one a finding is filed under, as given.
	adapter := newPatrolFindingCreatorAdapterState(ps, state)
	id, _, err := adapter.CreateFinding(tools.PatrolFindingInput{
		ResourceID: row[1], ResourceName: "gitea", ResourceType: "system-container",
		Key: "backup-stale", Severity: "warning", Category: "backup", Title: "gitea not backed up for 54h",
		Description: "d", Evidence: "e", Recommendation: "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ps.findings.Get(id); got == nil || got.ResourceID != giteaID {
		t.Fatalf("finding filed under %+v, want %s", got, giteaID)
	}

	// A flag whose reference names no resource shows no ID rather than a guess.
	unknown := formatTriageFlagsSection(&TriageResult{Flags: []TriageFlag{{ResourceID: "pve9", ResourceName: "pve9", ResourceType: "node",
		Category: "connectivity", Severity: "critical", Reason: "Instance disconnected"}}})
	if !strings.Contains(unknown, "| pve9 | — | node |") {
		t.Fatalf("an unresolved flag must show no ID:\n%s", unknown)
	}
}

func TestPatrolTriageSkipsRoutineDockerImageUpdatesAndPreservesContainerReportIDs(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	snapshot := models.StateSnapshot{
		DockerHosts: []models.DockerHost{
			{
				ID:       "docker-host-a",
				Hostname: "host-a",
				Status:   "online",
				LastSeen: now,
				Containers: []models.DockerContainer{
					{ID: "cid-proxy-a", Name: "proxy-container", State: "running", Status: "Up 2 days"},
					{ID: "cid-db-a", Name: "db-container-1", State: "running", Status: "Up 2 days"},
				},
			},
			{
				ID:       "docker-host-b",
				Hostname: "host-b",
				Status:   "online",
				LastSeen: now,
				Containers: []models.DockerContainer{
					{ID: "cid-proxy-b", Name: "proxy-container", State: "running", Status: "Up 2 days"},
				},
			},
		},
		ActiveAlerts: []models.Alert{
			{
				ResourceID:   "docker:docker-host-a/cid-db-a",
				ResourceName: "db-container-1",
				Type:         "docker-container-update",
				Level:        "warning",
				Message:      "Docker container 'db-container-1' has an image update available for 36 hours",
			},
			{
				ResourceID:   "docker:docker-host-a/cid-proxy-a",
				ResourceName: "proxy-container",
				Type:         "docker-container-update",
				Level:        "warning",
				Message:      "Docker container 'proxy-container' has an image update available for 36 hours",
			},
			{
				ResourceID:   "docker:docker-host-b/cid-proxy-b",
				ResourceName: "proxy-container",
				Type:         "imageUpdateAvail",
				Level:        "warning",
				Message:      "Docker container 'proxy-container' has an image update available for 36 hours",
			},
		},
	}

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	state := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))

	ps := NewPatrolService(nil, nil)
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	if !triage.IsQuiet || len(triage.Flags) != 0 {
		t.Fatalf("routine Docker image-update alerts must not create Patrol triage flags, got IsQuiet=%t flags=%+v", triage.IsQuiet, triage.Flags)
	}

	// seedHealthAndAlertsState must also omit routine image-update advisories from "# Active Alerts"
	// (including on quiet runs where Patrol still invokes the LLM with full seed context).
	quietHealthSeed := ps.seedHealthAndAlertsState(state, nil, nil, ps.GetConfig(), now)
	if strings.Contains(quietHealthSeed, "# Active Alerts") || strings.Contains(quietHealthSeed, "image update available") {
		t.Fatalf("routine Docker image-update alerts leaked into seedHealthAndAlertsState:\n%s", quietHealthSeed)
	}

	// Real operational alerts on same-named containers across multiple Docker hosts
	// must stay flagged with distinct canonical app-container ReportIDs (never "—")
	// and canonical app-container type (not docker-host).
	snapshot.ActiveAlerts = append(snapshot.ActiveAlerts,
		models.Alert{
			ResourceID:   "docker:docker-host-a/cid-proxy-a",
			ResourceName: "proxy-container",
			Type:         "docker-container-state",
			Level:        "critical",
			Message:      "Docker container 'proxy-container' is unhealthy",
		},
		models.Alert{
			ResourceID:   "docker:docker-host-b/cid-proxy-b",
			ResourceName: "proxy-container",
			Type:         "docker-container-state",
			Level:        "critical",
			Message:      "Docker container 'proxy-container' is unhealthy",
		},
	)
	stateWithFaults := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))
	triageWithFaults := ps.runDeterministicTriageState(context.Background(), stateWithFaults, nil, nil)
	if len(triageWithFaults.Flags) != 2 {
		t.Fatalf("expected 2 operational container alert flags (excluding image updates), got %d: %+v", len(triageWithFaults.Flags), triageWithFaults.Flags)
	}
	seenReportIDs := map[string]bool{}
	for _, flag := range triageWithFaults.Flags {
		if flag.ResourceType != "app-container" {
			t.Fatalf("container alert ResourceType = %q, want app-container (%+v)", flag.ResourceType, flag)
		}
		if flag.ReportID == "" {
			t.Fatalf("container alert lost canonical ReportID: %+v", flag)
		}
		seenReportIDs[flag.ReportID] = true
	}
	if len(seenReportIDs) != 2 {
		t.Fatalf("same-named containers across hosts collided on ReportID: %+v", triageWithFaults.Flags)
	}
	rendered := formatTriageFlagsSection(triageWithFaults)
	if strings.Contains(rendered, "| — |") {
		t.Fatalf("container alert table emitted blank Resource ID:\n%s", rendered)
	}
	if strings.Contains(rendered, "image update available") {
		t.Fatalf("routine image update alert leaked into Flagged Resources:\n%s", rendered)
	}

	faultHealthSeed := ps.seedHealthAndAlertsState(stateWithFaults, nil, nil, ps.GetConfig(), now)
	if !strings.Contains(faultHealthSeed, "# Active Alerts") || !strings.Contains(faultHealthSeed, "proxy-container") {
		t.Fatalf("operational container alerts missing from seedHealthAndAlertsState:\n%s", faultHealthSeed)
	}
	if strings.Contains(faultHealthSeed, "image update available") {
		t.Fatalf("routine image update alert leaked into seedHealthAndAlertsState alongside real alerts:\n%s", faultHealthSeed)
	}

	// Alert-driven scoped patrol must also ignore routine image-update advisories.
	ps.eventTriggerConfig.AlertTriggersEnabled = true
	ps.adHocTrigger = make(chan *alerts.Alert, 2)
	ps.TriggerPatrolForAlert(&alerts.Alert{
		ID:         "update-alert-1",
		Type:       "docker-container-update",
		ResourceID: "docker:docker-host-a/cid-proxy-a",
	})
	if len(ps.adHocTrigger) != 0 {
		t.Fatalf("routine docker-container-update alert unexpectedly queued scoped patrol")
	}
	ps.TriggerPatrolForAlert(&alerts.Alert{
		ID:         "state-alert-1",
		Type:       "docker-container-state",
		ResourceID: "docker:docker-host-a/cid-proxy-a",
	})
	if len(ps.adHocTrigger) != 1 {
		t.Fatalf("operational docker-container-state alert failed to queue scoped patrol")
	}
}
