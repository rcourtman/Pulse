package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type updateInstallerFixture struct {
	installer *patrolUpdateInstaller
	agent     *fakeHostUpdateAgent
	store     unified.ResourceStore
	snapshot  PatrolActionPolicySnapshot
	licensed  bool
	plan      ai.PatrolUpdatePlan
}

func newUpdateInstallerFixture(t *testing.T, change func(*unified.Resource)) *updateInstallerFixture {
	t.Helper()
	now := time.Now().UTC()
	resource := hostUpdateActionResource(now)
	if change != nil {
		change(&resource)
	}
	h := NewResourceHandlers(&config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{resource}})
	f := &updateInstallerFixture{
		// The mode in which Patrol itself may change nothing.
		snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "monitor"},
		licensed: true,
		plan:     ai.PatrolUpdatePlan{ResourceID: "agent:host-1", StartMinute: 180, EndMinute: 300, Timezone: "UTC", CreatedBy: "sam"},
		agent: &fakeHostUpdateAgent{connected: true, result: &agentexec.HostUpdateResultPayload{
			Success: true, MutationStarted: true, ExecutionPhase: agentexec.HostUpdatePhaseComplete,
			Before:        agentexec.HostPackageUpdateSnapshot{Supported: true, Manager: "apt", InventoryHash: testHostPackageInventoryHash, PendingCount: 3, CheckedAt: now.Add(-time.Second)},
			After:         agentexec.HostPackageUpdateSnapshot{Supported: true, Manager: "apt", InventoryHash: testHostPackageEmptyInventoryHash, CheckedAt: now},
			HealthChecked: true, PackageManagerHealthy: true, Verification: agentexec.HostUpdateVerificationVerified,
		}},
	}
	h.SetActionExecutor(newRoutedActionExecutor(h, newHostUpdateActionExecutor(h, f.agent)))
	store, err := h.getStore("default")
	if err != nil {
		t.Fatal(err)
	}
	f.store = store
	f.installer = &patrolUpdateInstaller{
		orgID: "default", resources: h,
		policy:   func(context.Context, string) (PatrolActionPolicySnapshot, error) { return f.snapshot, nil },
		licensed: func() bool { return f.licensed },
	}
	return f
}

func (f *updateInstallerFixture) install(allowed bool) (ai.PatrolUpdateRun, string) {
	planned := ""
	run := f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
		ID:      "patrol-update:test",
		Planned: func(actionID string) error { planned = actionID; return nil },
		Allowed: func(time.Time) bool { return allowed },
	})
	return run, planned
}

func TestPatrolUpdateScheduleInstallsThroughTheReviewedAction(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Waiting != 3 || status.Gap != "" || status.Blocked != "" {
		t.Fatalf("status = %+v", status)
	}
	run, planned := f.install(true)
	if run.State != ai.PatrolUpdateInstalled || run.ActionID == "" || run.ActionID != planned || len(f.agent.requests) != 1 {
		t.Fatalf("run = %+v, planned %q, %d requests", run, planned, len(f.agent.requests))
	}
	record, found, err := f.store.GetActionAudit(run.ActionID)
	if err != nil || !found {
		t.Fatalf("record: %v, %v", found, err)
	}
	if record.Origin == nil || record.Origin.Surface != patrolUpdateOriginSurface || len(record.Approvals) != 1 {
		t.Fatalf("record = %+v", record)
	}
	approval := record.Approvals[0]
	if approval.PolicyLease == nil || approval.PolicyLease.EffectiveAutonomyLevel != patrolUpdateAuthority || !strings.Contains(approval.Reason, "sam asked Patrol to keep this updated every day between 03:00 and 05:00") {
		t.Fatalf("approval = %+v", approval)
	}
}

func TestPatrolUpdateScheduleRespectsEveryStop(t *testing.T) {
	lock := func(f *updateInstallerFixture) {
		if err := f.store.SetResourceOperatorState(unified.ResourceOperatorState{CanonicalID: "agent:host-1", NeverAutoRemediate: true, SetAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		change  func(*updateInstallerFixture)
		allowed bool
	}{
		"window closed":  {allowed: false},
		"emergency stop": {allowed: true, change: func(f *updateInstallerFixture) { f.snapshot.EmergencyStop = true }},
		"license ended":  {allowed: true, change: func(f *updateInstallerFixture) { f.licensed = false }},
		"resource lock":  {allowed: true, change: lock},
		"agent offline":  {allowed: true, change: func(f *updateInstallerFixture) { f.agent.connected = false }},
	} {
		f := newUpdateInstallerFixture(t, nil)
		if test.change != nil {
			test.change(f)
		}
		status := f.installer.UpdateStatus(context.Background(), "agent:host-1")
		if test.change != nil && status.Blocked == "" && !status.NeedsPro {
			t.Errorf("%s: the page would not say so: %+v", name, status)
		}
		run, _ := f.install(test.allowed)
		if run.State != ai.PatrolUpdateSkipped || run.Summary == "" || len(f.agent.requests) != 0 {
			t.Errorf("%s: run = %+v, %d requests", name, run, len(f.agent.requests))
		}
	}
}

func TestPatrolUpdateIsNotStartedWithoutItsRecord(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	run := f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
		ID: "patrol-update:test", Planned: func(string) error { return errors.New("disk full") },
		Allowed: func(time.Time) bool { return true },
	})
	if run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
	}
}

func TestPatrolUpdateThatLostItsAgentIsNotSentAgain(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.agent.result, f.agent.err = nil, errors.New("connection reset")
	run, planned := f.install(true)
	if run.State != ai.PatrolUpdateRunning {
		t.Fatalf("run = %+v", run)
	}
	run = f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
		ID: "patrol-update:test", ActionID: planned, Allowed: func(time.Time) bool { return false },
	})
	if run.State != ai.PatrolUpdateRunning || len(f.agent.requests) != 1 {
		t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
	}
}

func TestPatrolUpdateReportsAPartialUpdateAsFailed(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.agent.result.Success = false
	f.agent.result.Verification = agentexec.HostUpdateVerificationInconclusive
	if run, _ := f.install(true); run.State != ai.PatrolUpdateFailed {
		t.Fatalf("run = %+v", run)
	}
}

func TestPatrolUpdateTargets(t *testing.T) {
	container := func(change func(*unified.DockerData)) unified.Resource {
		docker := &unified.DockerData{UpdateStatus: &unified.DockerUpdateStatusMeta{UpdateAvailable: true}}
		if change != nil {
			change(docker)
		}
		return unified.Resource{Type: unified.ResourceTypeAppContainer, Docker: docker}
	}
	target, gap := patrolContainerUpdateTarget(container(nil))
	if gap != "" || target.waiting() != 1 || target.capability != "update" {
		t.Fatalf("plain container: %+v, %q", target, gap)
	}
	for name, change := range map[string]func(*unified.DockerData){
		"compose file": func(d *unified.DockerData) { d.ComposeSourceRegistered = true },
		"not checked":  func(d *unified.DockerData) { d.UpdateStatus = nil },
		"check failed": func(d *unified.DockerData) { d.UpdateStatus.Error = "unauthorized" },
	} {
		if _, gap := patrolContainerUpdateTarget(container(change)); gap == "" {
			t.Errorf("%s: no reason given", name)
		}
	}
	machine := hostUpdateActionResource(time.Now())
	machine.Agent.CommandsEnabled = false
	if _, gap := patrolMachineUpdateTarget(machine); !strings.Contains(gap, "Commands are not enabled") {
		t.Errorf("commands off: %q", gap)
	}
	machine = hostUpdateActionResource(time.Now())
	machine.Agent.PackageUpdates.Manager = "dnf"
	if _, gap := patrolMachineUpdateTarget(machine); !strings.Contains(gap, "APT") {
		t.Errorf("another package manager: %q", gap)
	}
}

func TestPatrolUpdateScheduleRequests(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	handler, _ := newWatchHandler(t)
	patrol := handler.GetAIService(t.Context()).GetPatrolService()
	patrol.SetUpdateInstaller(f.installer)
	send := func(method, query, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.HandlePatrolUpdates(response, httptest.NewRequest(method, "/api/ai/patrol/updates"+query, strings.NewReader(body)))
		return response
	}
	const good = `{"resource_id":"agent:host-1","days":["sun"],"start_minute":180,"end_minute":300,"timezone":"Europe/London","backup_days":0}`

	f.licensed = false
	if response := send(http.MethodPut, "", good); response.Code != http.StatusPaymentRequired {
		t.Fatalf("without Pro: %d %s", response.Code, response.Body)
	}
	f.licensed = true
	if response := send(http.MethodPut, "", strings.Replace(good, "agent:host-1", "gone", 1)); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing resource: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodPut, "", strings.Replace(good, "Europe/London", "Mars", 1)); response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "time zone") {
		t.Fatalf("wrong time zone: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodPut, "", good); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"revision":1`) {
		t.Fatalf("saved: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodPut, "", good); response.Code != http.StatusConflict {
		t.Fatalf("outdated page: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodGet, "?resource_id=agent:host-1", ""); !strings.Contains(response.Body.String(), `"waiting":3`) || !strings.Contains(response.Body.String(), `"days":["sun"]`) {
		t.Fatalf("read: %s", response.Body)
	}
	if response := send(http.MethodDelete, "?resource_id=agent:host-1", ""); response.Code != http.StatusNoContent {
		t.Fatalf("removed: %d", response.Code)
	}
	if response := send(http.MethodGet, "?resource_id=agent:host-1", ""); strings.Contains(response.Body.String(), `"plan"`) {
		t.Fatalf("after removal: %s", response.Body)
	}
}

// supportingHostUpdateAgent also reports, like the real server, what the live
// session said about installing package updates.
type supportingHostUpdateAgent struct {
	*fakeHostUpdateAgent
	support agentexec.HostPackageUpdateSupport
}

func (a supportingHostUpdateAgent) HostPackageUpdateSupportForOrganization(string, string) agentexec.HostPackageUpdateSupport {
	return a.support
}

func TestPatrolUpdateNeedsAnAgentThatCanInstall(t *testing.T) {
	for name, test := range map[string]struct {
		support agentexec.HostPackageUpdateSupport
		says    string
	}{
		"ready":          {support: agentexec.HostPackageUpdateSupport{Ready: true}},
		"older agent":    {says: "too old"},
		"no systemd":     {support: agentexec.HostPackageUpdateSupport{Unavailable: agentexec.ProxmoxGuestStartUnavailableNotSystemdService}, says: "systemd service"},
		"no containment": {support: agentexec.HostPackageUpdateSupport{Unavailable: agentexec.ProxmoxGuestStartUnavailableContainment}, says: "protected environment"},
	} {
		f := newUpdateInstallerFixture(t, nil)
		h := f.installer.resources
		h.SetActionExecutor(newRoutedActionExecutor(h, newHostUpdateActionExecutor(h, supportingHostUpdateAgent{f.agent, test.support})))
		status := f.installer.UpdateStatus(context.Background(), "agent:host-1")
		run, _ := f.install(true)
		if test.says == "" {
			if status.Blocked != "" || run.State != ai.PatrolUpdateInstalled {
				t.Errorf("%s: status = %+v, run = %+v", name, status, run)
			}
			continue
		}
		if !strings.Contains(status.Blocked, test.says) || run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
			t.Errorf("%s: status = %+v, run = %+v, %d requests", name, status, run, len(f.agent.requests))
		}
	}
}

func TestPatrolUpdateSaysPlainlyWhyNothingChanged(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	before := f.agent.result.Before
	f.agent.result = &agentexec.HostUpdateResultPayload{
		ExecutionPhase: agentexec.HostUpdatePhaseRefresh, Before: before, After: before, HealthChecked: true, PackageManagerHealthy: true,
		Verification: agentexec.HostUpdateVerificationInconclusive,
		ReasonCode:   agentexec.ActionRefusalPackageIndexRefreshFailed, Error: "package index refresh failed",
	}
	run, _ := f.install(true)
	if run.State != ai.PatrolUpdateSkipped || !strings.Contains(run.Summary, "couldn't refresh its package lists") || strings.Contains(run.Summary, "phase=") {
		t.Fatalf("run = %+v", run)
	}
}

func TestPatrolUpdateSaysHowToAllowUpdateChecks(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		resource.Agent.PackageUpdates, resource.Agent.APTCheckState = nil, "disabled"
	})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); !strings.Contains(status.Gap, "Package update checks (APT)") {
		t.Fatalf("status = %+v", status)
	}
}
