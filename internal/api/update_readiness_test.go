package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
)

func TestRouterUpdateReadinessConfigSnapshotUsesCanonicalRuntimeTokens(t *testing.T) {
	token, err := config.NewAPITokenRecord(
		"0123456789abcdef0123456789abcdef",
		"agent",
		[]string{config.ScopeAgentReport},
	)
	if err != nil {
		t.Fatalf("NewAPITokenRecord() error = %v", err)
	}

	configHandlers := &ConfigHandlers{}
	configHandlers.SetConfig(&config.Config{})
	r := &Router{
		config:         &config.Config{APITokens: []config.APITokenRecord{*token}},
		configHandlers: configHandlers,
	}

	snapshot := r.updateReadinessConfigSnapshot(context.Background())
	if snapshot == nil || len(snapshot.APITokens) != 1 {
		t.Fatalf("snapshot APITokens = %#v, want canonical runtime token", snapshot)
	}

	r.config.APITokens = nil
	if len(snapshot.APITokens) != 1 {
		t.Fatal("expected update readiness snapshot to be independent of later runtime mutations")
	}
}

func TestBuildUpdateReadiness_ActiveV5AgentWarnsForFirstHopTransport(t *testing.T) {
	now := time.Date(2026, 5, 28, 12, 0, 0, 0, time.UTC)
	record, err := config.NewAPITokenRecord("abcdef1234567890abcdef1234567890", "agent", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}

	readiness := buildUpdateReadiness(updateReadinessInputs{
		cfg: &config.Config{APITokens: []config.APITokenRecord{*record}},
		hosts: []models.Host{{
			ID:           "host-1",
			Hostname:     "host-1",
			LastSeen:     now.Add(-30 * time.Second),
			AgentVersion: "5.1.23",
			IsLegacy:     true,
		}},
		targetVersion: "v6.0.0",
		plan: updates.UpdatePlan{
			CanAutoUpdate:   true,
			RollbackSupport: true,
		},
		now: now,
	})

	if readiness.Status != updateReadinessAttention {
		t.Fatalf("readiness status = %q, want %q: %#v", readiness.Status, updateReadinessAttention, readiness)
	}
	if got := readiness.Checks[2].ID; got != "agent-migration-security" {
		t.Fatalf("check[2] id = %q, want agent-migration-security", got)
	}
	if !containsExactString(readiness.Checks[1].Details, "1 agent has a recent heartbeat.") {
		t.Fatalf("active agent missing from continuity check: %v", readiness.Checks[1])
	}
	if got := readiness.Checks[2].Status; got != updateReadinessCheckWarning {
		t.Fatalf("migration security status = %q, want warning", got)
	}
	if got := readiness.Checks[2].Summary; got != "v5 agents can auto-update to v6, but the first hop depends on trusted transport." {
		t.Fatalf("migration security summary = %q", got)
	}
	wantDetail := "Use HTTPS, or keep the Pulse-to-agent migration path on a trusted local network; v5 checksum validation alone does not protect plain HTTP from an on-path attacker."
	if !containsExactString(readiness.Checks[2].Details, wantDetail) {
		t.Fatalf("migration security details missing %q: %#v", wantDetail, readiness.Checks[2].Details)
	}
}

func TestBuildUpdateReadiness_BlocksWhenAgentsHaveNoReportingToken(t *testing.T) {
	now := time.Date(2026, 5, 28, 12, 0, 0, 0, time.UTC)
	record, err := config.NewAPITokenRecord("abcdef1234567890abcdef1234567890", "settings", []string{config.ScopeSettingsRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}

	readiness := buildUpdateReadiness(updateReadinessInputs{
		cfg: &config.Config{APITokens: []config.APITokenRecord{*record}},
		hosts: []models.Host{{
			ID:           "host-1",
			Hostname:     "host-1",
			LastSeen:     now.Add(-30 * time.Second),
			AgentVersion: "6.0.0-rc.6",
		}},
		targetVersion: "v6.0.0",
		plan: updates.UpdatePlan{
			CanAutoUpdate:   true,
			RollbackSupport: true,
		},
		now: now,
	})

	if readiness.Status != updateReadinessBlocked {
		t.Fatalf("readiness status = %q, want %q: %#v", readiness.Status, updateReadinessBlocked, readiness)
	}
	if got := readiness.Checks[3].Status; got != updateReadinessCheckBlocked {
		t.Fatalf("agent token check status = %q, want blocked", got)
	}
}

func TestBuildUpdateReadiness_BlocksEphemeralDockerReplacement(t *testing.T) {
	now := time.Date(2026, 11, 21, 11, 0, 0, 0, time.UTC)

	readiness := buildUpdateReadiness(updateReadinessInputs{
		cfg:           &config.Config{DataPath: "/data"},
		targetVersion: "v6.10.0",
		plan: updates.UpdatePlan{
			CanAutoUpdate:   false,
			RollbackSupport: true,
		},
		now:            now,
		dockerDataRisk: updates.DockerDataContainerLayer,
		dataDir:        "/data",
	})

	if readiness.Status != updateReadinessBlocked {
		t.Fatalf("readiness status = %q, want %q: %#v", readiness.Status, updateReadinessBlocked, readiness)
	}
	if len(readiness.Checks) != 5 {
		t.Fatalf("len(checks) = %d, want 5: %#v", len(readiness.Checks), readiness.Checks)
	}
	check := readiness.Checks[4]
	if check.ID != "container-data-persistence" || check.Status != updateReadinessCheckBlocked {
		t.Fatalf("unexpected persistence check: %#v", check)
	}
	for _, dir := range []string{"/data", "/srv/pulse state"} {
		warning := check
		if dir != "/data" {
			warning = buildContainerPersistenceReadinessCheck(dir+"/.", updates.DockerDataContainerLayer)
		}
		details := strings.Join(warning.Details, " ")
		guard := strings.Index(details, "removes it on exit")
		copyDir := strings.Index(details, "copy everything in "+dir)
		mount := strings.Index(details, "Mount the copy at "+dir)
		verify := strings.Index(details, "same Pulse version")
		if guard < 0 || copyDir <= guard || mount <= copyDir || verify <= mount ||
			!strings.Contains(details, "hidden files") || !strings.Contains(warning.Summary, "configuration export") ||
			strings.Contains(details, "-v pulse-data:") {
			t.Fatalf("unsafe steps for data in %s: %v", dir, warning.Details)
		}
	}

	memory := buildContainerPersistenceReadinessCheck("/data", updates.DockerDataMemoryMount)
	details := strings.Join(memory.Details, " ")
	if !strings.Contains(details, "Leave this container running. /data is in memory.") ||
		!strings.Contains(details, "postpone the upgrade") || strings.Contains(details, "safely stopped") {
		t.Fatalf("unsafe steps for memory-backed storage: %v", memory.Details)
	}

	persistent := buildUpdateReadiness(updateReadinessInputs{
		cfg:           &config.Config{DataPath: "/data"},
		targetVersion: "v6.10.0",
		plan: updates.UpdatePlan{
			CanAutoUpdate:   false,
			RollbackSupport: true,
		},
		now:            now,
		dockerDataRisk: updates.DockerDataNoWarning,
		dataDir:        "/data",
	})
	if len(persistent.Checks) != 4 {
		t.Fatalf("len(checks) when persistent = %d, want 4", len(persistent.Checks))
	}
}

func TestBuildUpdateReadiness_ReplacesDockerCommandsUntilDataIsSafe(t *testing.T) {
	in := updateReadinessInputs{
		plan:    updates.UpdatePlan{Instructions: []string{"docker pull old", "replace container"}},
		dataDir: "/srv/pulse",
	}
	for _, risk := range []updates.DockerDataRisk{updates.DockerDataContainerLayer, updates.DockerDataMemoryMount} {
		in.dockerDataRisk = risk
		plan := planWithReadiness(in)
		instructions := strings.Join(plan.Instructions, " ")
		var advice string
		for _, check := range plan.Readiness.Checks {
			if check.ID == "server-update-path" {
				advice = strings.Join(check.Details, " ")
				break
			}
		}
		if strings.Contains(advice, "restart") || strings.Contains(advice, "generated update instructions") ||
			!strings.Contains(advice, "blocked checks") || !strings.Contains(advice, "backup") {
			t.Fatalf("manual path contradicts the storage block for risk %d: %q", risk, advice)
		}
		if plan.Readiness.Status != updateReadinessBlocked || strings.Contains(plan.Readiness.Summary, "can proceed") ||
			strings.Contains(instructions, "docker pull") || strings.Contains(instructions, "replace container") ||
			!strings.Contains(instructions, "Mount the copy at /srv/pulse") {
			t.Fatalf("unsafe plan for storage risk %d: %v, %q", risk, plan.Readiness, instructions)
		}
	}
	in.dockerDataRisk = updates.DockerDataNoWarning
	if plan := planWithReadiness(in); plan.Readiness.Status != updateReadinessAttention ||
		strings.Join(plan.Instructions, " ") != "docker pull old replace container" {
		t.Fatalf("persistent storage lost its manual plan: %#v", plan)
	}
}

func containsExactString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestBuildUpdateReadiness_WarnsOnStaleAgent(t *testing.T) {
	now := time.Date(2026, 5, 28, 12, 0, 0, 0, time.UTC)
	record, err := config.NewAPITokenRecord("abcdef1234567890abcdef1234567890", "agent", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}

	readiness := buildUpdateReadiness(updateReadinessInputs{
		cfg: &config.Config{APITokens: []config.APITokenRecord{*record}},
		hosts: []models.Host{{
			ID:              "host-1",
			Hostname:        "host-1",
			LastSeen:        now.Add(-5*time.Minute - time.Second),
			IntervalSeconds: 30,
			AgentVersion:    "6.0.0-rc.6",
		}},
		targetVersion: "v6.0.0",
		plan: updates.UpdatePlan{
			CanAutoUpdate:   true,
			RollbackSupport: true,
		},
		now: now,
	})

	if readiness.Status != updateReadinessAttention {
		t.Fatalf("readiness status = %q, want %q: %#v", readiness.Status, updateReadinessAttention, readiness)
	}
	if got := readiness.Checks[1].Status; got != updateReadinessCheckWarning {
		t.Fatalf("agent continuity check status = %q, want warning", got)
	}
}
