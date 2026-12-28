package monitoring

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/platformsupport"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func TestAgentFleetDiagnosticsDetectsStaleAgentVersion(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-1",
		Hostname:        "pve-1",
		DisplayName:     "PVE 1",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.1.0",
	})

	diagnostics := monitor.GetAgentFleetDiagnostics("6.2.0", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-1")

	requireReasonCode(t, agent, "agent_version_stale")
	if agent.Status != AgentFleetStatusWarning {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusWarning)
	}
	if !hasSupportedRepair(agent, "copy_upgrade_command") {
		t.Fatalf("expected stale version diagnostic to expose the supported upgrade command action: %#v", agent.RepairActions)
	}
}

func TestAgentFleetDiagnosticsExposesCollectorRoleScopeExcess(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{
		ID:     "collector-token",
		Scopes: []string{config.ScopeAgentReport, config.ScopeAgentConfigRead, config.ScopeSettingsWrite},
		Metadata: map[string]string{
			auth.RuntimeRoleMetadataKey: auth.RuntimeRoleMonitoringCollector,
		},
	}}
	monitor.state.UpsertHost(models.Host{
		ID:           "collector-agent",
		Hostname:     "collector-node",
		Platform:     "linux",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.2.0",
		TokenID:      "collector-token",
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-collector-agent")
	requireReasonCode(t, agent, AgentFleetReasonCredentialScopeExcess)
	if agent.Status != AgentFleetStatusCritical {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusCritical)
	}
}

func TestAgentFleetDiagnosticsDetectsMissingAndExpiredCredentials(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-time.Hour)

	tests := []struct {
		name       string
		tokenID    string
		tokens     []config.APITokenRecord
		wantReason string
	}{
		{
			name:       "missing or revoked",
			tokenID:    "revoked-token",
			wantReason: AgentFleetReasonCredentialMissing,
		},
		{
			name:    "expired",
			tokenID: "expired-token",
			tokens: []config.APITokenRecord{{
				ID:        "expired-token",
				ExpiresAt: &expiredAt,
			}},
			wantReason: AgentFleetReasonCredentialExpired,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			monitor := newAgentFleetDoctorTestMonitor(t)
			monitor.config.APITokens = test.tokens
			monitor.state.UpsertHost(models.Host{
				ID:           "agent-auth",
				Hostname:     "auth-node",
				Platform:     "linux",
				Status:       "online",
				LastSeen:     now,
				AgentVersion: "6.2.0",
				TokenID:      test.tokenID,
			})

			agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-auth")
			requireReasonCode(t, agent, test.wantReason)
			if agent.Status != AgentFleetStatusCritical {
				t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusCritical)
			}
			// The verdict must name the credential it judged, or an operator
			// cannot map it onto the token list to spot a stale host row.
			foundJudgedID := false
			for _, reason := range agent.Reasons {
				if reason.Code != test.wantReason {
					continue
				}
				for _, evidence := range reason.Evidence {
					if evidence == "Credential id: "+test.tokenID {
						foundJudgedID = true
					}
				}
			}
			if !foundJudgedID {
				t.Fatalf("credential reason evidence does not name judged token id %q: %#v", test.tokenID, agent.Reasons)
			}
			if !hasSupportedRepair(agent, AgentFleetActionRepairAuthentication) {
				t.Fatalf("expected safe authentication repair action: %#v", agent.RepairActions)
			}
		})
	}
}

func TestAgentFleetDiagnosticsTreatsFreshlyUsedUnlistedCredentialAsRegistryStale(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	lastUsed := now.Add(-30 * time.Second)
	monitor := newAgentFleetDoctorTestMonitor(t)
	// The judged token is absent from the inventory, but the host row shows it
	// authenticated seconds ago (#1730). That contradiction means the server's
	// token registry view is stale, so the verdict must not read as a
	// credential outage and must not offer the repair-authentication loop.
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-auth",
		Hostname:        "auth-node",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now,
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
		TokenID:         "unlisted-token",
		TokenLastUsedAt: &lastUsed,
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-auth")
	reason := requireReasonCode(t, agent, AgentFleetReasonCredentialUnlisted)
	if reason.Severity != AgentFleetStatusWarning {
		t.Fatalf("severity = %q, want %q", reason.Severity, AgentFleetStatusWarning)
	}
	if agent.Status != AgentFleetStatusWarning {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusWarning)
	}
	for _, r := range agent.Reasons {
		if r.Code == AgentFleetReasonCredentialMissing {
			t.Fatalf("fresh authentication must suppress the missing-credential outage: %#v", agent.Reasons)
		}
	}
	for _, repair := range agent.RepairActions {
		if repair.Code == AgentFleetActionRepairAuthentication {
			t.Fatalf("registry-stale verdict must not offer repair authentication: %#v", agent.RepairActions)
		}
	}
}

func TestAgentFleetDiagnosticsKeepsMissingCredentialCriticalWhenUseIsStale(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	lastUsed := now.Add(-2 * time.Hour)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-auth",
		Hostname:        "auth-node",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now,
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
		TokenID:         "revoked-token",
		TokenLastUsedAt: &lastUsed,
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-auth")
	requireReasonCode(t, agent, AgentFleetReasonCredentialMissing)
	if agent.Status != AgentFleetStatusCritical {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusCritical)
	}
}

func TestAgentFleetDiagnosticsAcceptsActiveCredential(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{ID: "active-token"}}
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-auth",
		Hostname:     "auth-node",
		Platform:     "linux",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.2.0",
		TokenID:      "active-token",
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-auth")
	for _, reason := range agent.Reasons {
		if reason.Code == AgentFleetReasonCredentialMissing || reason.Code == AgentFleetReasonCredentialExpired {
			t.Fatalf("active credential produced repair reason: %#v", agent.Reasons)
		}
	}
}

func TestAgentFleetDiagnosticsRepairsCommandCredentialWithoutExecScope(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{
		ID: "report-only-token",
		Scopes: []string{
			config.ScopeAgentReport,
			config.ScopeAgentConfigRead,
		},
	}}
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-command-scope",
		Hostname:        "pve-command-scope",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now,
		AgentVersion:    "6.2.0",
		TokenID:         "report-only-token",
		CommandsEnabled: true,
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-command-scope")
	requireReasonCode(t, agent, AgentFleetReasonExecScopeMissing)
	if agent.Status != AgentFleetStatusCritical {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusCritical)
	}
	if !hasSupportedRepair(agent, AgentFleetActionRepairAuthentication) {
		t.Fatalf("expected command-scope mismatch to expose authentication repair: %#v", agent.RepairActions)
	}
}

func TestAgentFleetDiagnosticsAcceptsCommandCredentialWithExecScope(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{
		ID:     "command-token",
		Scopes: []string{config.ScopeAgentReport, config.ScopeAgentExec},
	}}
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-command-scope",
		Hostname:        "pve-command-scope",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now,
		AgentVersion:    "6.2.0",
		TokenID:         "command-token",
		CommandsEnabled: true,
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-command-scope")
	for _, reason := range agent.Reasons {
		if reason.Code == AgentFleetReasonExecScopeMissing {
			t.Fatalf("exec-scoped credential produced repair reason: %#v", agent.Reasons)
		}
	}
}

func TestAgentFleetDiagnosticsWarnsWhenMonitoringRuntimeHasExecCredential(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{
		ID:     "over-scoped-token",
		Scopes: []string{config.ScopeAgentReport, config.ScopeAgentExec},
	}}
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-monitoring-authority",
		Hostname:     "monitoring-node",
		Platform:     "linux",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.2.0",
		TokenID:      "over-scoped-token",
		AgentPrivilege: &models.AgentPrivilegeStatus{
			RunningAsRoot:    true,
			CommandAuthority: "monitoring-only",
		},
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-monitoring-authority")
	requireReasonCode(t, agent, AgentFleetReasonExecScopeExcess)
	if agent.Status != AgentFleetStatusWarning {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusWarning)
	}
	if agent.Privilege == nil || !agent.Privilege.CredentialKnown || !agent.Privilege.CredentialExec {
		t.Fatalf("credential authority was not projected into privilege diagnostics: %+v", agent.Privilege)
	}
}

func TestAgentFleetDiagnosticsWarnsWhenCommandCapableRuntimeCannotBeReenabled(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{
		ID:     "monitoring-token",
		Scopes: []string{config.ScopeAgentReport, config.ScopeAgentConfigRead},
	}}
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-command-authority",
		Hostname:     "command-node",
		Platform:     "linux",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.2.0",
		TokenID:      "monitoring-token",
		AgentPrivilege: &models.AgentPrivilegeStatus{
			RunningAsRoot:    true,
			CommandAuthority: "command-capable",
		},
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-command-authority")
	reason := requireReasonCode(t, agent, AgentFleetReasonExecScopeMissing)
	if reason.Severity != AgentFleetStatusWarning || agent.Status != AgentFleetStatusWarning {
		t.Fatalf("reason/status = %q/%q, want warning/warning", reason.Severity, agent.Status)
	}
	if agent.Privilege == nil || !agent.Privilege.CredentialKnown || agent.Privilege.CredentialExec {
		t.Fatalf("credential authority was not projected into privilege diagnostics: %+v", agent.Privilege)
	}
}

func TestAgentFleetDiagnosticsDoesNotValidateSyntheticMockCredentials(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	mustSetMockEnabled(t, true)
	t.Cleanup(func() { mustSetMockEnabled(t, false) })
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.config.APITokens = []config.APITokenRecord{{ID: "synthetic-token"}}

	if inventory := monitor.agentFleetTokenInventory(now); inventory.known {
		t.Fatalf("mock token inventory = %+v, want deliberately unknown", inventory)
	}
}

func TestAgentFleetDiagnosticsBlocksGenericRepairForDuplicateHostInstallations(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	for _, host := range []models.Host{
		{
			ID:           "agent-primary",
			Hostname:     "pi",
			MachineID:    "machine-pi",
			Platform:     "linux",
			Status:       "online",
			LastSeen:     now,
			AgentVersion: "6.2.0-rc.11",
		},
		{
			ID:           "agent-legacy",
			Hostname:     "PI.local",
			MachineID:    "machine-pi",
			Platform:     "linux",
			Status:       "online",
			LastSeen:     now.Add(-time.Minute),
			AgentVersion: "6.2.0-rc.6",
		},
	} {
		monitor.state.UpsertHost(host)
	}

	for _, rowKey := range []string{"agent-agent-primary", "agent-agent-legacy"} {
		agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0-rc.11", now), rowKey)
		requireReasonCode(t, agent, AgentFleetReasonDuplicateInstallation)
		for _, repair := range agent.RepairActions {
			if (repair.Code == AgentFleetActionCopyUpgradeCommand || repair.Code == AgentFleetActionRepairAuthentication) && repair.Supported {
				t.Fatalf("duplicate installation offered unsafe generic repair: %#v", agent.RepairActions)
			}
		}
	}
}

func TestAgentFleetDiagnosticsSurfacesReportedUpdateModuleAndIdentityEvidence(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	checkedAt := now.Add(-time.Minute)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-identity",
		Hostname:        "windows-node",
		DisplayName:     "Windows Node",
		Platform:        "Microsoft Windows 11 Pro",
		OSName:          "Windows 11",
		OSVersion:       "24H2",
		KernelVersion:   "10.0.26100",
		Architecture:    "amd64",
		MachineID:       "raw-machine-id-must-not-leak",
		ReportIP:        "192.0.2.10",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
		NetworkInterfaces: []models.HostNetworkInterface{{
			Name:      "Ethernet",
			Addresses: []string{"192.0.2.10/24", "not-an-ip"},
		}},
		AgentUpdate: &models.AgentUpdateStatus{
			State:         "error",
			AutoUpdate:    true,
			LastCheckedAt: &checkedAt,
			LastError:     "download failed token=must-not-leak",
		},
		AgentModules: []models.AgentModuleStatus{{
			Name:      "docker",
			Enabled:   true,
			State:     "failed",
			LastError: "socket unavailable password=must-not-leak",
			UpdatedAt: checkedAt,
		}},
	})
	before := monitor.GetState()

	diagnostics := monitor.GetAgentFleetDiagnosticsForTarget("6.2.0-pro", "6.2.0", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-identity")
	requireReasonCode(t, agent, AgentFleetReasonUpdateFailed)
	requireReasonCode(t, agent, AgentFleetReasonModuleFailed)

	if diagnostics.ServerVersion != "6.2.0-pro" || diagnostics.AgentUpdateTargetVersion != "6.2.0" {
		t.Fatalf("version identities = server %q target %q", diagnostics.ServerVersion, diagnostics.AgentUpdateTargetVersion)
	}
	if agent.ConnectionID != "agent:agent-identity" || agent.Platform != "windows" || agent.Architecture != "amd64" {
		t.Fatalf("canonical identity = %+v", agent)
	}
	if agent.MachineIDFingerprint == "" || strings.Contains(agent.MachineIDFingerprint, "raw-machine-id") {
		t.Fatalf("unsafe machine identity fingerprint %q", agent.MachineIDFingerprint)
	}
	if agent.ReportIP != "192.0.2.10" || !reflect.DeepEqual(agent.InterfaceAddresses, []string{"192.0.2.10/24"}) {
		t.Fatalf("safe IP evidence = report %q interfaces %#v", agent.ReportIP, agent.InterfaceAddresses)
	}
	if agent.AgentUpdate == nil || agent.AgentUpdate.LastCheckedAt == nil || strings.Contains(agent.AgentUpdate.LastError, "must-not-leak") {
		t.Fatalf("update evidence was missing or unsafe: %+v", agent.AgentUpdate)
	}
	if len(agent.AgentModules) != 1 || strings.Contains(agent.AgentModules[0].LastError, "must-not-leak") {
		t.Fatalf("module evidence was missing or unsafe: %+v", agent.AgentModules)
	}
	if after := monitor.GetState(); !reflect.DeepEqual(before, after) {
		t.Fatal("fleet diagnostics mutated monitor state")
	}
}

func TestAgentFleetDiagnosticsSurfacesTypedPrivilegeHelperDegradation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 31, 11, 30, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-safe-profile",
		Hostname:        "pve-safe",
		DisplayName:     "PVE Safe",
		Platform:        "linux",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.4.2",
		AgentModules: []models.AgentModuleStatus{{
			Name:      agentshost.ModuleNameTypedPrivilegeHelper,
			Enabled:   true,
			State:     "degraded",
			LastError: "container.inventory: helper provider unavailable token=must-not-leak",
			UpdatedAt: now.Add(-time.Minute),
		}},
	})

	diagnostics := monitor.GetAgentFleetDiagnosticsForTarget("6.4.2", "6.4.2", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-safe-profile")
	requireReasonCode(t, agent, AgentFleetReasonPrivilegeHelperDegraded)
	if agent.Status != AgentFleetStatusWarning {
		t.Fatalf("status = %q, want warning", agent.Status)
	}
	if len(agent.AgentModules) != 1 || agent.AgentModules[0].Name != agentshost.ModuleNameTypedPrivilegeHelper {
		t.Fatalf("helper module evidence = %+v", agent.AgentModules)
	}
	if strings.Contains(agent.AgentModules[0].LastError, "must-not-leak") {
		t.Fatalf("helper module error was not redacted: %q", agent.AgentModules[0].LastError)
	}
	if !strings.Contains(agent.AgentModules[0].LastError, "container.inventory") {
		t.Fatalf("container helper operation missing from redacted evidence: %q", agent.AgentModules[0].LastError)
	}
	found := false
	for _, reason := range agent.Reasons {
		if reason.Code != AgentFleetReasonPrivilegeHelperDegraded {
			continue
		}
		found = true
		if !strings.Contains(reason.Message, "omitted without widening collector privilege") {
			t.Fatalf("helper degradation message = %q", reason.Message)
		}
		for _, evidence := range reason.Evidence {
			if strings.Contains(evidence, "must-not-leak") {
				t.Fatalf("helper reason evidence was not redacted: %#v", reason.Evidence)
			}
		}
	}
	if !found {
		t.Fatalf("helper degradation reason missing from %+v", agent.Reasons)
	}
}

func TestAgentFleetDiagnosticsTracksDockerOnlyHelperFailureAndRecovery(t *testing.T) {
	now := time.Now().UTC()
	monitor := newTestMonitor(t)
	complete := true
	baseReport := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{
			ID: "docker-only-agent", Version: "6.4.2", Type: "unified", IntervalSeconds: 30,
			Modules: []agentshost.ModuleStatus{{
				Name: agentshost.ModuleNameTypedPrivilegeHelper, Enabled: true, State: "running", UpdatedAt: now,
			}},
		},
		Host: agentsdocker.HostInfo{
			Hostname: "docker-only", Name: "Docker Only", MachineID: "machine-docker-only",
			Runtime: "docker", CollectionMode: agentsdocker.CollectionModeTypedHelperSummary,
		},
		Containers:        []agentsdocker.Container{{ID: "container-1", Name: "app", State: "running"}},
		InventoryComplete: &complete,
		Timestamp:         now,
		SequenceID:        agentshost.FormatReportSequenceID("docker-only-stream", 1),
	}
	if _, err := monitor.ApplyDockerReport(baseReport, nil); err != nil {
		t.Fatalf("apply complete Docker-only report: %v", err)
	}

	incomplete := false
	degradedReport := baseReport
	degradedReport.InventoryComplete = &incomplete
	degradedReport.Containers = []agentsdocker.Container{{ID: "must-be-ignored", Name: "contradictory"}}
	degradedReport.Agent.Modules = []agentshost.ModuleStatus{{
		Name: agentshost.ModuleNameTypedPrivilegeHelper, Enabled: true, State: "degraded",
		LastError: "container.inventory: helper provider unavailable token=must-not-leak", UpdatedAt: now.Add(time.Second),
	}}
	degradedReport.Timestamp = now.Add(time.Second)
	degradedReport.SequenceID = agentshost.FormatReportSequenceID("docker-only-stream", 2)
	hostMetricCount := len(monitor.metricsHistory.GetGuestMetrics("dockerHost:docker-only-agent", "cpu", time.Hour))
	containerMetricCount := len(monitor.metricsHistory.GetGuestMetrics("docker:docker-only-agent/container/container-1", "cpu", time.Hour))
	activeAlertCount := len(monitor.alertManager.GetActiveAlerts())
	degradedHost, err := monitor.ApplyDockerReport(degradedReport, nil)
	if err != nil {
		t.Fatalf("apply degraded Docker-only status report: %v", err)
	}
	if len(degradedHost.Containers) != 1 || degradedHost.Containers[0].ID != "container-1" {
		t.Fatalf("incomplete helper status replaced last complete inventory: %+v", degradedHost.Containers)
	}
	if got := len(monitor.metricsHistory.GetGuestMetrics("dockerHost:docker-only-agent", "cpu", time.Hour)); got != hostMetricCount {
		t.Fatalf("incomplete helper status wrote host metrics: before=%d after=%d", hostMetricCount, got)
	}
	if got := len(monitor.metricsHistory.GetGuestMetrics("docker:docker-only-agent/container/container-1", "cpu", time.Hour)); got != containerMetricCount {
		t.Fatalf("incomplete helper status wrote container metrics: before=%d after=%d", containerMetricCount, got)
	}
	if got := len(monitor.alertManager.GetActiveAlerts()); got != activeAlertCount {
		t.Fatalf("incomplete helper status advanced alert state: before=%d after=%d", activeAlertCount, got)
	}

	diagnostics := monitor.GetAgentFleetDiagnosticsForTarget("6.4.2", "6.4.2", now.Add(2*time.Second))
	agent := requireAgentDiagnostic(t, diagnostics, "agent-docker-only-agent")
	requireReasonCode(t, agent, AgentFleetReasonPrivilegeHelperDegraded)
	if len(agent.AgentModules) != 1 || agent.AgentModules[0].State != "degraded" ||
		!strings.Contains(agent.AgentModules[0].LastError, "container.inventory") ||
		strings.Contains(agent.AgentModules[0].LastError, "must-not-leak") {
		t.Fatalf("Docker-only helper diagnostic = %+v", agent.AgentModules)
	}
	if !slices.Contains(agent.Types, "docker") || slices.Contains(agent.Types, "host") {
		t.Fatalf("Docker-only diagnostic types = %#v", agent.Types)
	}

	if staleHost, err := monitor.ApplyDockerReport(baseReport, nil); err != nil {
		t.Fatalf("replay stale buffered complete report: %v", err)
	} else if len(staleHost.AgentModules) != 1 || staleHost.AgentModules[0].State != "degraded" {
		t.Fatalf("stale buffered complete report replaced degradation: %+v", staleHost.AgentModules)
	}

	degradedAgain := degradedReport
	degradedAgain.Timestamp = now.Add(2 * time.Second)
	degradedAgain.SequenceID = agentshost.FormatReportSequenceID("docker-only-stream", 3)
	if _, err := monitor.ApplyDockerReport(degradedAgain, nil); err != nil {
		t.Fatalf("apply repeated incomplete helper status: %v", err)
	}
	if got := len(monitor.metricsHistory.GetGuestMetrics("dockerHost:docker-only-agent", "cpu", time.Hour)); got != hostMetricCount {
		t.Fatalf("repeated incomplete helper statuses wrote host metrics: before=%d after=%d", hostMetricCount, got)
	}
	if got := len(monitor.alertManager.GetActiveAlerts()); got != activeAlertCount {
		t.Fatalf("repeated incomplete helper statuses advanced alert state: before=%d after=%d", activeAlertCount, got)
	}

	recoveredReport := baseReport
	recoveredReport.Containers = []agentsdocker.Container{{ID: "container-2", Name: "app-v2", State: "running"}}
	recoveredReport.Agent.Modules = []agentshost.ModuleStatus{{
		Name: agentshost.ModuleNameTypedPrivilegeHelper, Enabled: true, State: "running", UpdatedAt: now.Add(4 * time.Second),
	}}
	recoveredReport.Timestamp = now.Add(4 * time.Second)
	recoveredReport.SequenceID = agentshost.FormatReportSequenceID("docker-only-stream", 4)
	if _, err := monitor.ApplyDockerReport(recoveredReport, nil); err != nil {
		t.Fatalf("apply recovered Docker-only report: %v", err)
	}
	diagnostics = monitor.GetAgentFleetDiagnosticsForTarget("6.4.2", "6.4.2", now.Add(4*time.Second))
	agent = requireAgentDiagnostic(t, diagnostics, "agent-docker-only-agent")
	for _, reason := range agent.Reasons {
		if reason.Code == AgentFleetReasonPrivilegeHelperDegraded {
			t.Fatalf("helper degradation survived complete recovery: %+v", agent.Reasons)
		}
	}
	if len(agent.AgentModules) != 1 || agent.AgentModules[0].State != "running" || agent.AgentModules[0].LastError != "" {
		t.Fatalf("Docker-only helper recovery = %+v", agent.AgentModules)
	}
	if staleHost, err := monitor.ApplyDockerReport(baseReport, nil); err != nil {
		t.Fatalf("replay stale complete report after recovery: %v", err)
	} else if len(staleHost.Containers) != 1 || staleHost.Containers[0].ID != "container-2" ||
		len(staleHost.AgentModules) != 1 || staleHost.AgentModules[0].State != "running" {
		t.Fatalf("stale complete report replaced recovered state: containers=%+v modules=%+v", staleHost.Containers, staleHost.AgentModules)
	}
}

// A least-privilege install is an intentional hardening profile: the doctor
// must surface the reported privilege descriptively and must not degrade the
// agent's health status on that evidence alone.
func TestAgentFleetDiagnosticsSurfacesPrivilegeProfileWithoutDegradingHealth(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-least-priv",
		Hostname:        "pve-node",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
		AgentPrivilege: &models.AgentPrivilegeStatus{
			RunningAsRoot:    false,
			ServiceUser:      "pulse-agent",
			CommandAuthority: "monitoring-only",
			TypedHelper:      true,
			SmartctlHelper:   true,
			PctHelper:        false,
		},
	})

	diagnostics := monitor.GetAgentFleetDiagnosticsForTarget("6.2.0", "6.2.0", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-least-priv")

	if agent.Privilege == nil {
		t.Fatal("privilege profile missing from diagnostics")
	}
	if agent.Privilege.RunningAsRoot || agent.Privilege.ServiceUser != "pulse-agent" ||
		agent.Privilege.CommandAuthority != "monitoring-only" ||
		!agent.Privilege.TypedHelper ||
		!agent.Privilege.SmartctlHelper || agent.Privilege.PctHelper {
		t.Fatalf("privilege profile = %+v", agent.Privilege)
	}
	if agent.Status != AgentFleetStatusHealthy {
		t.Fatalf("least-privilege agent status = %q, want healthy; reasons = %+v", agent.Status, agent.Reasons)
	}
	for _, reason := range agent.Reasons {
		if strings.Contains(strings.ToLower(reason.Message), "privilege") {
			t.Fatalf("privilege surfaced as a health reason: %+v", reason)
		}
	}
}

func TestAgentFleetDiagnosticsUpdaterReasonCodes(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		version      string
		updaterState string
		wantReason   string
	}{
		{name: "disabled while behind", version: "6.1.0", updaterState: "disabled", wantReason: AgentFleetReasonUpdateDisabled},
		{name: "failed", version: "6.2.0", updaterState: "error", wantReason: AgentFleetReasonUpdateFailed},
		{name: "unknown state", version: "6.2.0", updaterState: "paused-by-policy", wantReason: AgentFleetReasonUpdateStateUnknown},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			monitor := newAgentFleetDoctorTestMonitor(t)
			monitor.state.UpsertHost(models.Host{
				ID:           "agent-1",
				Hostname:     "node-1",
				Platform:     "linux",
				Status:       "online",
				LastSeen:     now,
				AgentVersion: test.version,
				AgentUpdate:  &models.AgentUpdateStatus{State: test.updaterState},
			})

			agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-1")
			requireReasonCode(t, agent, test.wantReason)
		})
	}
}

func TestAgentFleetDiagnosticsWaitingForSpace(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID: "agent-1", Hostname: "node-1", Platform: "linux",
		Status: "online", LastSeen: now, AgentVersion: "6.1.0",
		AgentUpdate: &models.AgentUpdateStatus{
			State: "waiting-for-space", AutoUpdate: true,
			LastError: "not enough disk space in /opt (need 43 MiB, have 10 MiB)",
		},
	})

	for _, target := range []string{"6.2.0", "6.1.0", "6.0.0"} {
		agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics(target, now), "agent-agent-1")
		waiting := false
		for _, reason := range agent.Reasons {
			switch reason.Code {
			case "agent_update_waiting_for_space":
				waiting = true
				if reason.Severity != AgentFleetStatusWarning || !strings.Contains(strings.Join(reason.Evidence, " "), "43 MiB") {
					t.Fatalf("missing space requirement: %+v", reason)
				}
			case "agent_version_stale", AgentFleetReasonUpdateFailed, AgentFleetReasonUpdateStateUnknown:
				t.Fatalf("misleading repair for target %s: %+v", target, reason)
			}
		}
		if waiting != (target == "6.2.0") {
			t.Fatalf("waiting for space with target %s: %t", target, waiting)
		}
		for _, repair := range agent.RepairActions {
			if repair.Code == AgentFleetActionCopyUpgradeCommand {
				t.Fatalf("unexpected update command while waiting: %+v", repair)
			}
		}
	}
}

func TestAgentFleetDiagnosticsDoesNotOfferUpgradeCommandForUnknownPlatform(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-unknown-platform",
		Hostname:     "unknown-node",
		Platform:     "plan9",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.1.0",
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-unknown-platform")
	requireReasonCode(t, agent, AgentFleetReasonUpdatePlatformUnknown)
	repair := requireRepairCode(t, agent, AgentFleetActionCopyUpgradeCommand)
	if repair.Supported || repair.Platform != "" || repair.Mode != AgentFleetRepairModeHandoff {
		t.Fatalf("unsafe platform repair = %+v", repair)
	}
}

func TestAgentFleetDiagnosticsOffersUpgradeCommandForLegacyLinuxDistro(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 23, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-mageia",
		Hostname:     "mageia-node",
		Platform:     "mageia",
		OSName:       "Mageia",
		Architecture: "x86_64",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.1.0-rc.4",
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.1.1", now), "agent-agent-mageia")
	repair := requireRepairCode(t, agent, AgentFleetActionCopyUpgradeCommand)
	if !repair.Supported || repair.Platform != platformsupport.RuntimePlatformLinux {
		t.Fatalf("Mageia upgrade repair = %+v, want supported Linux repair", repair)
	}
	if agent.Platform != platformsupport.RuntimePlatformLinux {
		t.Fatalf("Mageia diagnostic platform = %q, want linux", agent.Platform)
	}
}

func TestAgentFleetDiagnosticsDoesNotOfferUpgradeCommandForUnverifiedFreeBSDState(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:           "agent-pfsense",
		Hostname:     "firewall",
		Platform:     "pfSense",
		Status:       "online",
		LastSeen:     now,
		AgentVersion: "6.1.0",
	})

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-pfsense")
	requireReasonCode(t, agent, AgentFleetReasonUpdateStateUnverified)
	repair := requireRepairCode(t, agent, AgentFleetActionCopyUpgradeCommand)
	if repair.Supported || repair.Platform != platformsupport.RuntimePlatformFreeBSD {
		t.Fatalf("unverified FreeBSD repair = %+v", repair)
	}
}

func TestAgentFleetDiagnosticsDetectsMissingDockerTelemetryFromProfile(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-1",
		Hostname:        "docker-node",
		DisplayName:     "Docker Node",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
	})
	saveAgentFleetProfileState(t, monitor.persistence,
		[]models.AgentProfile{{
			ID:      "profile-docker",
			Name:    "Docker profile",
			Version: 2,
			Config: models.AgentConfigMap{
				"enable_docker": true,
			},
		}},
		[]models.AgentProfileAssignment{{
			AgentID:        "agent-1",
			ProfileID:      "profile-docker",
			ProfileVersion: 2,
			UpdatedAt:      now,
		}},
		[]models.ProfileDeploymentStatus{{
			AgentID:          "agent-1",
			ProfileID:        "profile-docker",
			AssignedVersion:  2,
			DeployedVersion:  2,
			DeploymentStatus: "deployed",
			LastDeployedAt:   now,
		}},
	)

	diagnostics := monitor.GetAgentFleetDiagnostics("6.2.0", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-1")
	reason := requireReasonCode(t, agent, "docker_expected_missing")

	if agent.Status != AgentFleetStatusCritical {
		t.Fatalf("status = %q, want %q", agent.Status, AgentFleetStatusCritical)
	}
	if !containsString(reason.Evidence, "Local causes can include missing Docker socket access, installing on the wrong host, or Docker mode being disabled") {
		t.Fatalf("missing Docker evidence should name unsupported local causes, got %#v", reason.Evidence)
	}
}

func TestDiagnoseProfileCapabilityDriftOnlyRequiresPVEProfilesToLinkToNodes(t *testing.T) {
	t.Parallel()
	host := models.Host{ID: "agent-1", Hostname: "pbs01"}
	subject := agentFleetSubject{host: &host}

	for _, test := range []struct {
		name         string
		proxmoxType  interface{}
		pbsInstances []models.PBSInstance
		wantReason   bool
	}{
		{name: "PBS", proxmoxType: "pbs", wantReason: false},
		{
			name:        "auto detected PBS",
			proxmoxType: "auto",
			pbsInstances: []models.PBSInstance{{
				Name: "pbs01",
				Host: "https://192.168.1.121:8007",
			}},
			wantReason: false,
		},
		{
			name:        "missing type on known PBS host",
			proxmoxType: nil,
			pbsInstances: []models.PBSInstance{{
				Name: "pbs01",
				Host: "https://192.168.1.121:8007",
			}},
			wantReason: false,
		},
		{name: "auto without PBS match", proxmoxType: "auto", wantReason: true},
		{name: "PVE", proxmoxType: "pve", wantReason: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			profileConfig := models.AgentConfigMap{"enable_proxmox": true}
			if test.proxmoxType != nil {
				profileConfig["proxmox_type"] = test.proxmoxType
			}
			reasons := diagnoseProfileCapabilityDrift(
				subject,
				models.StateSnapshot{PBSInstances: test.pbsInstances},
				models.AgentProfile{Config: profileConfig},
				newAgentFleetIdentityIndex(models.StateSnapshot{}),
			)

			found := false
			for _, reason := range reasons {
				if reason.Code == "proxmox_profile_unlinked" {
					found = true
				}
			}
			if found != test.wantReason {
				t.Fatalf("proxmox_profile_unlinked present = %v, want %v; reasons = %#v", found, test.wantReason, reasons)
			}
		})
	}
}

func TestAgentFleetDiagnosticsDetectsProfileVersionDrift(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-1",
		Hostname:        "profile-node",
		DisplayName:     "Profile Node",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
	})
	saveAgentFleetProfileState(t, monitor.persistence,
		[]models.AgentProfile{{
			ID:      "profile-current",
			Name:    "Current profile",
			Version: 4,
			Config:  models.AgentConfigMap{},
		}},
		[]models.AgentProfileAssignment{{
			AgentID:        "agent-1",
			ProfileID:      "profile-current",
			ProfileVersion: 4,
			UpdatedAt:      now,
		}},
		[]models.ProfileDeploymentStatus{{
			AgentID:          "agent-1",
			ProfileID:        "profile-current",
			AssignedVersion:  4,
			DeployedVersion:  2,
			DeploymentStatus: "deployed",
			LastDeployedAt:   now.Add(-10 * time.Minute),
		}},
	)

	diagnostics := monitor.GetAgentFleetDiagnostics("6.2.0", now)
	agent := requireAgentDiagnostic(t, diagnostics, "agent-agent-1")
	reason := requireReasonCode(t, agent, "profile_version_drift")

	if agent.ProfileVersion != 4 || agent.DeployedProfileVersion != 2 {
		t.Fatalf("profile versions = assigned %d deployed %d, want assigned 4 deployed 2", agent.ProfileVersion, agent.DeployedProfileVersion)
	}
	if reason.Message != "The agent has profile version 2, but version 4 is assigned." {
		t.Fatalf("reason message = %q", reason.Message)
	}
}

func TestAgentFleetDiagnosticsDoesNotRequireLegacyProfileDeploymentAcknowledgement(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.state.UpsertHost(models.Host{
		ID:              "agent-1",
		Hostname:        "profile-node",
		Status:          "online",
		LastSeen:        now.Add(-30 * time.Second),
		IntervalSeconds: 30,
		AgentVersion:    "6.2.0",
	})
	saveAgentFleetProfileState(t, monitor.persistence,
		[]models.AgentProfile{{
			ID:      "profile-current",
			Name:    "Current profile",
			Version: 4,
			Config:  models.AgentConfigMap{},
		}},
		[]models.AgentProfileAssignment{{
			AgentID:        "agent-1",
			ProfileID:      "profile-current",
			ProfileVersion: 4,
			UpdatedAt:      now,
		}},
		nil,
	)

	agent := requireAgentDiagnostic(t, monitor.GetAgentFleetDiagnostics("6.2.0", now), "agent-agent-1")
	if agent.Status != AgentFleetStatusHealthy {
		t.Fatalf("status = %q, want %q; reasons = %#v", agent.Status, AgentFleetStatusHealthy, agent.Reasons)
	}
	if agent.ProfileVersion != 4 || agent.DeployedProfileVersion != 0 {
		t.Fatalf("profile versions = assigned %d deployed %d, want assigned 4 with no legacy deployment version", agent.ProfileVersion, agent.DeployedProfileVersion)
	}
	for _, reason := range agent.Reasons {
		if reason.Code == "profile_deployment_missing" {
			t.Fatalf("missing legacy deployment acknowledgement must not create attention: %#v", agent.Reasons)
		}
	}
}

func TestAgentFleetDiagnosticsRetainPlatformForRemovedAgents(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 22, 12, 0, 0, 0, time.UTC)
	monitor := newAgentFleetDoctorTestMonitor(t)
	monitor.removedDockerHosts = make(map[string]time.Time)
	monitor.dockerTokenBindings = make(map[string]string)
	monitor.dockerCommands = make(map[string]*dockerHostCommand)
	monitor.dockerCommandIndex = make(map[string]string)

	monitor.state.UpsertHost(models.Host{
		ID:       "removed-windows",
		Hostname: "win-node",
		Platform: "Microsoft Windows Server 2022",
		Status:   "online",
		LastSeen: now.Add(-time.Minute),
	})
	monitor.state.UpsertHost(models.Host{
		ID:       "removed-unknown",
		Hostname: "mystery-node",
		Platform: "BeOS",
		Status:   "online",
		LastSeen: now.Add(-time.Minute),
	})
	monitor.state.UpsertDockerHost(models.DockerHost{
		ID:       "removed-docker",
		Hostname: "docker-node",
		OS:       "Ubuntu 22.04",
		Status:   "online",
		LastSeen: now.Add(-time.Minute),
	})

	for _, hostID := range []string{"removed-windows", "removed-unknown"} {
		if _, err := monitor.RemoveHostAgent(hostID); err != nil {
			t.Fatalf("RemoveHostAgent(%s): %v", hostID, err)
		}
	}
	if _, err := monitor.RemoveDockerHost("removed-docker"); err != nil {
		t.Fatalf("RemoveDockerHost: %v", err)
	}
	monitor.state.AddRemovedKubernetesCluster(models.RemovedKubernetesCluster{
		ID:        "removed-k8s",
		Name:      "cluster",
		RemovedAt: now,
	})

	diagnostics := monitor.GetAgentFleetDiagnostics("6.2.0", now)
	tests := []struct {
		rowKey       string
		wantPlatform string
	}{
		{rowKey: "removed-host-removed-windows", wantPlatform: platformsupport.RuntimePlatformWindows},
		{rowKey: "removed-host-removed-unknown", wantPlatform: ""},
		{rowKey: "removed-docker-removed-docker", wantPlatform: platformsupport.RuntimePlatformLinux},
		{rowKey: "removed-k8s-removed-k8s", wantPlatform: ""},
	}
	for _, test := range tests {
		agent := requireAgentDiagnostic(t, diagnostics, test.rowKey)
		if agent.Status != AgentFleetStatusRemoved {
			t.Fatalf("%s status = %q, want %q", test.rowKey, agent.Status, AgentFleetStatusRemoved)
		}
		if agent.Platform != test.wantPlatform {
			t.Fatalf("%s platform = %q, want %q", test.rowKey, agent.Platform, test.wantPlatform)
		}
	}
}

func newAgentFleetDoctorTestMonitor(t *testing.T) *Monitor {
	t.Helper()
	return &Monitor{
		state:       models.NewState(),
		persistence: config.NewConfigPersistence(t.TempDir()),
		config:      &config.Config{},
	}
}

func saveAgentFleetProfileState(
	t *testing.T,
	persistence *config.ConfigPersistence,
	profiles []models.AgentProfile,
	assignments []models.AgentProfileAssignment,
	deployments []models.ProfileDeploymentStatus,
) {
	t.Helper()
	if err := persistence.SaveAgentProfiles(profiles); err != nil {
		t.Fatalf("SaveAgentProfiles: %v", err)
	}
	if err := persistence.SaveAgentProfileAssignments(assignments); err != nil {
		t.Fatalf("SaveAgentProfileAssignments: %v", err)
	}
	if err := persistence.SaveProfileDeploymentStatus(deployments); err != nil {
		t.Fatalf("SaveProfileDeploymentStatus: %v", err)
	}
}

func requireAgentDiagnostic(t *testing.T, diagnostics AgentFleetDiagnostics, rowKey string) AgentFleetAgentDiagnostic {
	t.Helper()
	for _, agent := range diagnostics.Agents {
		if agent.RowKey == rowKey {
			return agent
		}
	}
	t.Fatalf("diagnostic row %q not found in %#v", rowKey, diagnostics.Agents)
	return AgentFleetAgentDiagnostic{}
}

func requireReasonCode(t *testing.T, agent AgentFleetAgentDiagnostic, code string) AgentFleetDiagnosticReason {
	t.Helper()
	for _, reason := range agent.Reasons {
		if reason.Code == code {
			return reason
		}
	}
	t.Fatalf("reason %q not found in %#v", code, agent.Reasons)
	return AgentFleetDiagnosticReason{}
}

func hasSupportedRepair(agent AgentFleetAgentDiagnostic, code string) bool {
	for _, repair := range agent.RepairActions {
		if repair.Code == code && repair.Supported {
			return true
		}
	}
	return false
}

func requireRepairCode(t *testing.T, agent AgentFleetAgentDiagnostic, code string) AgentFleetDiagnosticRepair {
	t.Helper()
	for _, repair := range agent.RepairActions {
		if repair.Code == code {
			return repair
		}
	}
	t.Fatalf("repair %q not found in %#v", code, agent.RepairActions)
	return AgentFleetDiagnosticRepair{}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// A tenant org's agent install tokens live in the instance inventory. Agent
// Doctor counts the ones bound to that org as live credentials, and no other
// org's or instance-wide token.
func TestAgentFleetTokenInventoryIncludesInstanceTokensBoundToTenant(t *testing.T) {
	t.Parallel()
	const orgID = "t-CLIENT0004"
	monitor := &Monitor{config: &config.Config{}, orgID: orgID}
	monitor.SetInstanceAPITokenInventory(&config.Config{APITokens: []config.APITokenRecord{
		{ID: "client-agent", OrgID: orgID},
		{ID: "other-client", OrgID: "t-OTHER"},
		{ID: "shared", OrgIDs: []string{orgID, "t-OTHER"}},
		{ID: "instance-admin", OrgID: "default"},
	}}, nil)

	inventory := monitor.agentFleetTokenInventory(time.Now())
	if _, ok := inventory.active["client-agent"]; !ok {
		t.Fatalf("tenant agent credential missing from Agent Doctor inventory: %+v", inventory.active)
	}
	for _, id := range []string{"other-client", "shared", "instance-admin"} {
		if _, ok := inventory.active[id]; ok {
			t.Fatalf("Agent Doctor inventory for %s includes %s", orgID, id)
		}
	}
}

func TestAgentFleetDiagnosticsJoinedStreamOutagesAndRecoveryBothOrders(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 1, 30, 0, 0, time.UTC)

	for _, mode := range []string{"alias-join", "direct-match"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			makeMonitor := func(host models.Host, docker models.DockerHost) *Monitor {
				monitor := newAgentFleetDoctorTestMonitor(t)
				monitor.config.APITokens = []config.APITokenRecord{{
					ID:        "grant-1",
					CreatedAt: now.Add(-24 * time.Hour),
					Scopes:    []string{config.ScopeAgentReport, config.ScopeAgentExec},
				}}
				monitor.state.UpsertHost(host)
				monitor.state.UpsertDockerHost(docker)
				return monitor
			}

			baseHost := models.Host{
				ID:              "enrolled-host-1",
				AgentReportedID: "explicit-agent-1",
				Hostname:        "docker-box.local",
				DisplayName:     "Docker Box",
				Platform:        "linux",
				Status:          "online",
				LastSeen:        now.Add(-15 * time.Second),
				IntervalSeconds: 30,
				AgentVersion:    "6.12.0",
				MachineID:       "machine-1",
				TokenID:         "grant-1",
			}
			dockerID := "explicit-agent-1"
			if mode == "direct-match" {
				dockerID = baseHost.ID
			}
			baseDocker := models.DockerHost{
				ID:              dockerID,
				AgentID:         "explicit-agent-1",
				Hostname:        "docker-box.local",
				DisplayName:     "Docker Box",
				OS:              "Debian GNU/Linux 13",
				Status:          "online",
				LastSeen:        now.Add(-15 * time.Second),
				IntervalSeconds: 30,
				AgentVersion:    "6.11.0",
				MachineID:       "machine-1",
				TokenID:         "grant-1",
				TokenCreatedAt:  now.Add(-24 * time.Hour),
			}

			// 1. Both online: one Doctor update target owned by the enrolled host, healthy.
			monitor := makeMonitor(baseHost, baseDocker)
			diag := monitor.GetAgentFleetDiagnostics("6.12.0", now)
			if len(diag.Agents) != 1 {
				t.Fatalf("want 1 joined Agent Doctor target, got %d: %+v", len(diag.Agents), diag.Agents)
			}
			agent := requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			if agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 || agent.Version != "6.12.0" {
				t.Fatalf("healthy joined agent = status %q version %q reasons %+v", agent.Status, agent.Version, agent.Reasons)
			}

			// 2. Host online, Docker offline (within 5m stale floor, after Docker lease expiry).
			dockerOffline := baseDocker
			dockerOffline.Status = "offline"
			dockerOffline.LastSeen = now.Add(-2 * time.Minute)
			monitor.state.UpsertDockerHost(dockerOffline)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			if len(diag.Agents) != 1 {
				t.Fatalf("offline Docker split the target into %d rows", len(diag.Agents))
			}
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			notOnline := requireReasonCode(t, agent, "agent_status_not_online")
			if agent.Status != AgentFleetStatusWarning || !containsString(notOnline.Evidence, "Telemetry stream: docker") || !containsString(notOnline.Evidence, "Docker host ID: "+dockerID) {
				t.Fatalf("Docker offline diagnostic = status %q reason %+v", agent.Status, notOnline)
			}

			// 3. Host online, Docker stale (> 5m) and offline: critical disconnected reason.
			dockerStale := baseDocker
			dockerStale.Status = "offline"
			dockerStale.LastSeen = now.Add(-10 * time.Minute)
			monitor.state.UpsertDockerHost(dockerStale)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			if len(diag.Agents) != 1 {
				t.Fatalf("stale Docker split the target into %d rows", len(diag.Agents))
			}
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			disconnected := requireReasonCode(t, agent, "agent_disconnected")
			if agent.Status != AgentFleetStatusCritical || !strings.Contains(disconnected.Message, "Docker telemetry") || !containsString(disconnected.Evidence, "Telemetry stream: docker") {
				t.Fatalf("Docker stale diagnostic = status %q reason %+v", agent.Status, disconnected)
			}

			// 4. Docker recovers: returns to healthy with zero reasons.
			monitor.state.UpsertDockerHost(baseDocker)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			if len(diag.Agents) != 1 || agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 {
				t.Fatalf("Docker recovery did not clear outage: count=%d status=%q reasons=%+v", len(diag.Agents), agent.Status, agent.Reasons)
			}

			// 5. Reverse order: Docker online, Host stale and offline -> critical host outage, still one target.
			hostStale := baseHost
			hostStale.Status = "offline"
			hostStale.LastSeen = now.Add(-10 * time.Minute)
			monitor.state.UpsertHost(hostStale)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			if len(diag.Agents) != 1 {
				t.Fatalf("host outage split the target into %d rows", len(diag.Agents))
			}
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			hostDisconnected := requireReasonCode(t, agent, "agent_disconnected")
			requireReasonCode(t, agent, "agent_status_not_online")
			if agent.Status != AgentFleetStatusCritical || strings.Contains(hostDisconnected.Message, "Docker telemetry") {
				t.Fatalf("host outage diagnostic = status %q reason %+v", agent.Status, hostDisconnected)
			}

			// 6. Both stale/offline: single agent_disconnected and agent_status_not_online (no duplicate codes).
			monitor.state.UpsertDockerHost(dockerStale)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			seenCodes := make(map[string]int)
			for _, reason := range agent.Reasons {
				seenCodes[reason.Code]++
				if seenCodes[reason.Code] > 1 {
					t.Fatalf("duplicate reason code %q in %+v", reason.Code, agent.Reasons)
				}
			}

			// 7. Host recovers while Docker still stale -> Docker outage remains visible; then both recover -> healthy.
			monitor.state.UpsertHost(baseHost)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			disconnected = requireReasonCode(t, agent, "agent_disconnected")
			if agent.Status != AgentFleetStatusCritical || !containsString(disconnected.Evidence, "Telemetry stream: docker") {
				t.Fatalf("host recovery hid ongoing Docker outage: status=%q reasons=%+v", agent.Status, agent.Reasons)
			}

			monitor.state.UpsertDockerHost(baseDocker)
			diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
			agent = requireAgentDiagnostic(t, diag, "agent-"+baseHost.ID)
			if len(diag.Agents) != 1 || agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 {
				t.Fatalf("full recovery did not clear outage: status=%q reasons=%+v", agent.Status, agent.Reasons)
			}
		})
	}
}

func TestAgentFleetDiagnosticsDockerAliasAlertParityAndReportOrder(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	token := &config.APITokenRecord{
		ID:        "grant-alias",
		CreatedAt: now.Add(-24 * time.Hour),
		Scopes:    []string{config.ScopeAgentReport, config.ScopeAgentExec},
	}

	// Verify both arrival orders (host-first and docker-first after continuity restore)
	// preserve one Doctor update target and mirror Docker offline alerting through recovery.
	for _, order := range []string{"host-first", "docker-first"} {
		t.Run(order, func(t *testing.T) {
			monitor := newTestMonitor(t)
			monitor.config = &config.Config{APITokens: []config.APITokenRecord{*token}}
			monitor.hostTokenBindings = make(map[string]string)
			monitor.hostReportOrders = make(map[string]hostReportOrder)
			monitor.hostContinuityStore = config.NewHostContinuityStore(t.TempDir(), nil)

			hostReport := issue1654Report(now)
			hostReport.Agent.Version = "6.12.0"
			hostReport.Agent.IntervalSeconds = 30
			dockerReport := agentsdocker.Report{
				Agent: agentsdocker.AgentInfo{
					ID: hostReport.Agent.ID, Version: "6.12.0", Type: "unified", IntervalSeconds: 30,
				},
				Host: agentsdocker.HostInfo{
					Hostname:  hostReport.Host.Hostname,
					Name:      hostReport.Host.Hostname,
					MachineID: hostReport.Host.MachineID,
					OS:        "Debian GNU/Linux 13",
					Runtime:   "docker",
				},
				Timestamp: now,
			}

			var host models.Host
			var dockerHost models.DockerHost
			var err error
			if order == "host-first" {
				host, err = monitor.ApplyHostReport(hostReport, token)
				if err != nil {
					t.Fatalf("ApplyHostReport: %v", err)
				}
				dockerHost, err = monitor.ApplyDockerReport(dockerReport, token)
				if err != nil {
					t.Fatalf("ApplyDockerReport: %v", err)
				}
			} else {
				// Seed enrolled host from continuity with a stale LastSeen, simulating a restart
				// where Docker arrives before the host stream recovers.
				host, err = monitor.ApplyHostReport(hostReport, token)
				if err != nil {
					t.Fatalf("seed ApplyHostReport: %v", err)
				}
				entry, ok := monitor.hostContinuityStore.Get(host.ID)
				if !ok {
					t.Fatal("missing host continuity entry")
				}
				entry.LastSeen = time.Now().UTC().Add(-6 * time.Minute)
				monitor.state.RemoveHost(host.ID)
				monitor.state.UpsertHost(hostFromContinuityEntry(entry))
				dockerHost, err = monitor.ApplyDockerReport(dockerReport, token)
				if err != nil {
					t.Fatalf("ApplyDockerReport: %v", err)
				}
				preHostDiag := monitor.GetAgentFleetDiagnostics("6.12.0", time.Now().UTC())
				if len(preHostDiag.Agents) != 1 {
					t.Fatalf("docker-first continuity split target into %d rows: %+v", len(preHostDiag.Agents), preHostDiag.Agents)
				}
				preHostAgent := requireAgentDiagnostic(t, preHostDiag, "agent-"+host.ID)
				if preHostAgent.Status != AgentFleetStatusCritical {
					t.Fatalf("stale continuity host with fresh Docker = %q, want critical; reasons=%+v", preHostAgent.Status, preHostAgent.Reasons)
				}
				requireReasonCode(t, preHostAgent, "agent_disconnected")

				if _, err := monitor.ApplyHostReport(hostReport, token); err != nil {
					t.Fatalf("re-ApplyHostReport: %v", err)
				}
			}

			if host.ID == dockerHost.ID {
				t.Fatalf("fixture must exercise alias join (host.ID=%q docker.ID=%q)", host.ID, dockerHost.ID)
			}

			// Simulate Docker going silent while host stays online and evaluateDockerAgents alerts
			// (canonical Docker offline connectivity requires 3 consecutive observations).
			silenceDockerHost(t, monitor, dockerHost.ID, 6*time.Minute)
			outageNow := time.Now().UTC()
			for range 3 {
				monitor.evaluateDockerAgents(outageNow)
			}

			hasDockerOfflineAlert := false
			for _, alert := range monitor.alertManager.GetActiveAlerts() {
				if alert.ResourceID == "docker:"+dockerHost.ID && alert.Type == "docker-host-offline" {
					hasDockerOfflineAlert = true
					break
				}
			}
			if !hasDockerOfflineAlert {
				t.Fatalf("expected active Docker offline alert for %q, got %+v", dockerHost.ID, monitor.alertManager.GetActiveAlerts())
			}

			diag := monitor.GetAgentFleetDiagnostics("6.12.0", outageNow)
			if len(diag.Agents) != 1 {
				t.Fatalf("want 1 Doctor target during Docker outage, got %d: %+v", len(diag.Agents), diag.Agents)
			}
			agent := requireAgentDiagnostic(t, diag, "agent-"+host.ID)
			if agent.Status != AgentFleetStatusCritical {
				t.Fatalf("Doctor status during Docker outage = %q, want critical; reasons=%+v", agent.Status, agent.Reasons)
			}
			disconnected := requireReasonCode(t, agent, "agent_disconnected")
			if !containsString(disconnected.Evidence, "Telemetry stream: docker") {
				t.Fatalf("expected Docker stream evidence in %+v", disconnected)
			}

			// Docker recovers: evaluateDockerAgents clears the offline alert and Doctor returns to healthy.
			recoveredDocker := dockerReport
			recoveredDocker.Timestamp = time.Now().UTC()
			if _, err := monitor.ApplyDockerReport(recoveredDocker, token); err != nil {
				t.Fatalf("ApplyDockerReport recovery: %v", err)
			}
			recoveryNow := time.Now().UTC()
			monitor.evaluateDockerAgents(recoveryNow)

			for _, alert := range monitor.alertManager.GetActiveAlerts() {
				if alert.ResourceID == "docker:"+dockerHost.ID && alert.Type == "docker-host-offline" {
					t.Fatalf("Docker offline alert did not clear on recovery: %+v", alert)
				}
			}

			diag = monitor.GetAgentFleetDiagnostics("6.12.0", recoveryNow)
			if len(diag.Agents) != 1 {
				t.Fatalf("want 1 Doctor target after recovery, got %d", len(diag.Agents))
			}
			agent = requireAgentDiagnostic(t, diag, "agent-"+host.ID)
			if agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 {
				t.Fatalf("Doctor did not recover to healthy: status=%q reasons=%+v", agent.Status, agent.Reasons)
			}
		})
	}
}

func TestAgentFleetDiagnosticsDockerExclusionsHiddenDisabledHandover(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 1, 30, 0, 0, time.UTC)

	baseHost := func() models.Host {
		return models.Host{
			ID:              "enrolled-host-1",
			AgentReportedID: "explicit-agent-1",
			Hostname:        "nas.local",
			Platform:        "linux",
			Status:          "online",
			LastSeen:        now.Add(-15 * time.Second),
			IntervalSeconds: 30,
			AgentVersion:    "6.12.0",
			MachineID:       "machine-nas",
			TokenID:         "token-old",
		}
	}
	baseDocker := func() models.DockerHost {
		return models.DockerHost{
			ID:              "explicit-agent-1",
			AgentID:         "explicit-agent-1",
			Hostname:        "nas.local",
			Status:          "offline",
			LastSeen:        now.Add(-2 * time.Minute),
			IntervalSeconds: 30,
			AgentVersion:    "6.12.0",
			MachineID:       "machine-nas",
			TokenID:         "token-old",
			TokenCreatedAt:  now.Add(-24 * time.Hour),
		}
	}

	t.Run("hidden docker record is ignored", func(t *testing.T) {
		t.Parallel()
		monitor := newAgentFleetDoctorTestMonitor(t)
		monitor.config.APITokens = []config.APITokenRecord{{ID: "token-old"}}
		monitor.state.UpsertHost(baseHost())
		hidden := baseDocker()
		hidden.Hidden = true
		hidden.LastSeen = now.Add(-1 * time.Hour)
		monitor.state.UpsertDockerHost(hidden)

		diag := monitor.GetAgentFleetDiagnostics("6.12.0", now)
		if len(diag.Agents) != 1 {
			t.Fatalf("got %d rows, want 1", len(diag.Agents))
		}
		agent := requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		if agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 || slices.Contains(agent.Types, "docker") {
			t.Fatalf("hidden Docker host leaked into diagnostics: status=%q types=%v reasons=%+v", agent.Status, agent.Types, agent.Reasons)
		}
	})

	t.Run("disabled docker module suppresses stale docker outage unless docker ran later", func(t *testing.T) {
		t.Parallel()
		monitor := newAgentFleetDoctorTestMonitor(t)
		monitor.config.APITokens = []config.APITokenRecord{{ID: "token-old"}}
		host := baseHost()
		host.AgentModules = []models.AgentModuleStatus{{
			Name:      "docker",
			Enabled:   false,
			State:     "disabled",
			UpdatedAt: now.Add(-1 * time.Minute),
		}}
		monitor.state.UpsertHost(host)
		staleDocker := baseDocker()
		staleDocker.LastSeen = now.Add(-15 * time.Minute)
		monitor.state.UpsertDockerHost(staleDocker)

		diag := monitor.GetAgentFleetDiagnostics("6.12.0", now)
		agent := requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		if len(diag.Agents) != 1 || agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 {
			t.Fatalf("disabled Docker module produced unexpected outage: status=%q reasons=%+v", agent.Status, agent.Reasons)
		}

		// Negative control: Docker reported AFTER an old disabled timestamp, then went silent.
		host.AgentModules[0].UpdatedAt = now.Add(-30 * time.Minute)
		monitor.state.UpsertHost(host)
		diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
		agent = requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		requireReasonCode(t, agent, "agent_disconnected")
		if agent.Status != AgentFleetStatusCritical {
			t.Fatalf("stale disabled marker suppressed newer Docker outage: status=%q reasons=%+v", agent.Status, agent.Reasons)
		}
	})

	t.Run("docker awaiting handover suppresses false outage until grace expires and joins suffixed replacement", func(t *testing.T) {
		t.Parallel()
		window := dockerAgentHealthWindow(30)
		monitor := newAgentFleetDoctorTestMonitor(t)
		monitor.config.APITokens = []config.APITokenRecord{
			{ID: "token-old", CreatedAt: now.Add(-24 * time.Hour)},
			{ID: "token-new", CreatedAt: now.Add(-window)},
		}

		// Case A: Host still on old token with joined silent old Docker record while new Docker record reports.
		hostOld := baseHost()
		dockerOld := baseDocker()
		dockerOld.LastSeen = now.Add(-window - time.Second)
		dockerNew := dockerOld
		dockerNew.ID = "explicit-agent-1::token-new"
		dockerNew.TokenID = "token-new"
		dockerNew.TokenCreatedAt = now.Add(-window)
		dockerNew.Status = "online"
		dockerNew.LastSeen = now
		monitor.state.UpsertHost(hostOld)
		monitor.state.UpsertDockerHost(dockerOld)
		monitor.state.UpsertDockerHost(dockerNew)

		diag := monitor.GetAgentFleetDiagnostics("6.12.0", now)
		agent := requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		if diagnosticHasAnyReason(agent.Reasons, "agent_disconnected", "agent_status_not_online") {
			t.Fatalf("Docker awaiting handover raised false outage on joined host: %+v", agent.Reasons)
		}

		// Case B: Host already moved to new token; suffixed dockerNew alias-joins host as one healthy target,
		// while standalone dockerOld awaiting handover does not raise a connectivity outage.
		hostNew := hostOld
		hostNew.TokenID = "token-new"
		monitor.state.UpsertHost(hostNew)
		diag = monitor.GetAgentFleetDiagnostics("6.12.0", now)
		agent = requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		if !slices.Contains(agent.Types, "docker") || agent.Status != AgentFleetStatusHealthy || len(agent.Reasons) != 0 {
			t.Fatalf("reinstalled host did not join suffixed Docker replacement cleanly: types=%v status=%q reasons=%+v", agent.Types, agent.Status, agent.Reasons)
		}
		oldRow := requireAgentDiagnostic(t, diag, "agent-explicit-agent-1")
		if diagnosticHasAnyReason(oldRow.Reasons, "agent_disconnected", "agent_status_not_online") {
			t.Fatalf("standalone Docker record awaiting handover raised connectivity outage: %+v", oldRow.Reasons)
		}

		// Negative control: past handover grace window, a still-silent Docker record surfaces its outage.
		expiredNow := now.Add(4 * window)
		hostOld.LastSeen = expiredNow.Add(-15 * time.Second)
		monitor.state.UpsertHost(hostOld)
		diag = monitor.GetAgentFleetDiagnostics("6.12.0", expiredNow)
		agent = requireAgentDiagnostic(t, diag, "agent-enrolled-host-1")
		if !diagnosticHasAnyReason(agent.Reasons, "agent_disconnected", "agent_status_not_online") {
			t.Fatalf("expired handover window hid real Docker outage: %+v", agent.Reasons)
		}
	})
}
