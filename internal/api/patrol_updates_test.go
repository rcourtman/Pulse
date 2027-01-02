package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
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
	if run, _ := f.install(true); run.State != ai.PatrolUpdateFailed || !strings.Contains(run.Summary, "failed partway") {
		t.Fatalf("run = %+v", run)
	}
}

func TestPatrolDoesNotGuessWhatAnInterruptedAgentInstalled(t *testing.T) {
	record := unified.ActionAuditRecord{
		ID: "attempt", State: unified.ActionStateFailed,
		Request: unified.ActionRequest{CapabilityName: hostPackageUpdateCapability},
		Result:  actionlifecycle.StrandedDispatchResult("dispatch_evidence_interrupted", "The agent restarted.", false),
	}
	run := patrolUpdateRun(record, nil, false)
	if run.State != ai.PatrolUpdateFailed || run.ActionID != record.ID ||
		!strings.Contains(run.Summary, "can't tell") || !strings.Contains(run.Summary, "package history") {
		t.Fatalf("lost the distinction between a failed install and a lost result: %+v", run)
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
	machine.Status = unified.StatusOffline
	if target, gap := patrolMachineUpdateTarget(machine); target.fix != "" || !strings.Contains(gap, "isn't reporting") {
		t.Errorf("a machine that is off: %q, fix %q", gap, target.fix)
	}
	machine = hostUpdateActionResource(time.Now())
	machine.Sources, machine.Agent.CommandsEnabled = []unified.DataSource{unified.SourceVMware}, false
	if target, gap := patrolMachineUpdateTarget(machine); target.fix != "" || !strings.Contains(gap, "this kind of machine") {
		t.Errorf("a machine without a Pulse agent: %q, fix %q", gap, target.fix)
	}
	machine = hostUpdateActionResource(time.Now())
	machine.Agent.PackageUpdates.Manager = "dnf"
	if _, gap := patrolMachineUpdateTarget(machine); !strings.Contains(gap, "APT") {
		t.Errorf("another package manager: %q", gap)
	}
}

func TestPatrolUpdateScheduleRequests(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		resource.Agent.PackageUpdates.KeptBackCount = 2
	})
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAIConfig(*config.NewDefaultAIConfig()); err != nil {
		t.Fatal(err)
	}
	handler := newTestAISettingsHandler(&config.Config{DataPath: dir}, persistence, nil)
	handler.SetUnifiedResourceProvider(watchedContainerProvider{})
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
	if response := send(http.MethodGet, "?resource_id=agent:host-1", ""); !strings.Contains(response.Body.String(), `"waiting":3`) ||
		!strings.Contains(response.Body.String(), `"kept_back":2`) || !strings.Contains(response.Body.String(), `"days":["sun"]`) {
		t.Fatalf("read: %s", response.Body)
	}
	if response := send(http.MethodGet, "", ""); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"resources":[{"resource_id":"agent:host-1"`) || !strings.Contains(response.Body.String(), `"days":["sun"]`) {
		t.Fatalf("list: %d %s", response.Code, response.Body)
	}
	// Asking for the updates now needs the same page, and Pro.
	const ask = `{"resource_id":"agent:host-1","revision":1}`
	f.licensed = false
	if response := send(http.MethodPost, "", ask); response.Code != http.StatusPaymentRequired {
		t.Fatalf("now, without Pro: %d %s", response.Code, response.Body)
	}
	f.licensed = true
	if response := send(http.MethodPost, "", strings.Replace(ask, "1}", "7}", 1)); response.Code != http.StatusConflict {
		t.Fatalf("now, from an outdated page: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodPost, "", ask); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"due":true`) {
		t.Fatalf("now: %d %s", response.Code, response.Body)
	}
	first := strings.TrimSuffix(good, "}") + `,"revision":1,"first":true,"carry_on":true}`
	if response := send(http.MethodPut, "", first); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"first":true`) {
		t.Fatalf("the one that goes first: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodPost, "", strings.Replace(ask, "host-1", "host-2", 1)); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("now, without a schedule: %d %s", response.Code, response.Body)
	}
	// Stopping all changes withdraws what was asked for, and refuses more of it.
	stop := func(body string) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.HandlePatrolStop(response, httptest.NewRequest(http.MethodPut, "/api/ai/patrol/stop", strings.NewReader(body)))
		if response.Code != http.StatusOK {
			t.Fatalf("stop: %d %s", response.Code, response.Body)
		}
	}
	stop(`{"stopped":true}`)
	if response := send(http.MethodPost, "", ask); response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "stopped all changes") {
		t.Fatalf("now, while all changes are stopped: %d %s", response.Code, response.Body)
	}
	if response := send(http.MethodGet, "", ""); !strings.Contains(response.Body.String(), `"stopped":true`) {
		t.Fatalf("the list hides the stop: %s", response.Body)
	}
	stop(`{"stopped":false}`)
	if response := send(http.MethodGet, "?resource_id=agent:host-1", ""); strings.Contains(response.Body.String(), `"asked"`) {
		t.Fatalf("asked for before the stop, and still due after it: %s", response.Body)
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

func TestPatrolExplainsWhenAPTStoppedBeforeInstalling(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	before := f.agent.result.Before
	f.agent.result = &agentexec.HostUpdateResultPayload{
		ExecutionPhase: agentexec.HostUpdatePhasePreflight, Before: before, After: before,
		HealthChecked: true, PackageManagerHealthy: true, Verification: agentexec.HostUpdateVerificationInconclusive,
		ReasonCode: agentexec.ActionRefusalPackageInstallNotStarted, Error: "package installation did not start",
	}
	run, _ := f.install(true)
	if run.State != ai.PatrolUpdateSkipped || !strings.Contains(run.Summary, "APT stopped") ||
		!strings.Contains(run.Summary, "agent's log") || strings.Contains(run.Summary, "phase=") {
		t.Fatalf("run = %+v", run)
	}
}

func TestPatrolUpdateShowsWhenOnlyLocalListsWereChecked(t *testing.T) {
	f := newUpdateInstallerFixture(t, offerPackageCheck)
	status := f.installer.UpdateStatus(t.Context(), f.plan.ResourceID)
	data, err := json.Marshal(status)
	if err != nil || !strings.Contains(string(data), `"local_lists":true`) || !status.CanCheck {
		t.Fatalf("local package lists: %s, %v", data, err)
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

func TestPatrolUpdateNamesTheCauseOfAFailedRefresh(t *testing.T) {
	for code, want := range map[string]string{
		agentexec.ActionRefusalPackageRefreshDNS:         "DNS",
		agentexec.ActionRefusalPackageRefreshUnreachable: "couldn't connect",
		agentexec.ActionRefusalPackageRefreshRejected:    "refused the request",
		agentexec.ActionRefusalPackageRefreshUntrusted:   "signature",
		agentexec.ActionRefusalPackageRefreshDiskFull:    "disk is full",
	} {
		got := patrolUpdateRefusal(code, "phase=refresh")
		if !strings.Contains(got, want) || !strings.Contains(got, "couldn't refresh its package lists") || strings.Contains(got, "agent's log") {
			t.Errorf("%s: %q", code, got)
		}
	}
}

func TestPatrolUpdateSaysHowToAllowUpdateChecks(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		resource.Agent.PackageUpdates, resource.Agent.APTCheckState = nil, "disabled"
	})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Fix != ai.PatrolUpdateFixChecks || status.FixHostID != "agent:host-1" {
		t.Fatalf("status = %+v", status)
	}
}

func offerPackageCheck(resource *unified.Resource) {
	resource.Agent.PackageUpdates.PendingCount = 0
	resource.Agent.PackageUpdates.InventoryHash = testHostPackageEmptyInventoryHash
	resource.Capabilities[0].Name = hostPackageCheckCapability
}

func TestPatrolRequiresBackupPermissionAtDispatch(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.plan.BackupDays = 3
	run, action := f.install(true)
	if action == "" || run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("without a backup check: %+v, %d requests", run, len(f.agent.requests))
	}
}

func TestPatrolRechecksTheBackupAfterPlanning(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.plan.BackupDays = 3
	const failure = "Not installed, because the latest backup of this guest failed."
	planned := false
	run := f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
		ID:      "patrol-update:test",
		Planned: func(string) error { planned = true; return nil },
		Allowed: func(time.Time) bool { return true },
		BackupGap: func(_ context.Context, current ai.PatrolUpdateStatus, now time.Time) string {
			if !planned || current.ResourceID != f.plan.ResourceID || now.IsZero() {
				t.Fatal("check the current target at dispatch")
			}
			return failure
		},
	})
	if run.State != ai.PatrolUpdateSkipped || run.Summary != failure || len(f.agent.requests) != 0 {
		t.Fatalf("late failure: %+v, %d requests", run, len(f.agent.requests))
	}
}

func TestPatrolLooksForUpdatesWithoutInstallingThem(t *testing.T) {
	f := newUpdateInstallerFixture(t, offerPackageCheck)
	f.plan.BackupDays = 3 // Looking installs nothing and needs no backup.
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Waiting != 0 || !status.CanCheck || status.Blocked != "" {
		t.Fatalf("status = %+v", status)
	}
	old := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		offerPackageCheck(resource)
		resource.Agent.PackageUpdates.StaleLists = true
	})
	if status := old.installer.UpdateStatus(context.Background(), "agent:host-1"); !status.StaleLists || status.Gap != "" {
		t.Fatalf("status with old package lists = %+v", status)
	}
	found := f.agent.result.Before
	f.agent.result = &agentexec.HostUpdateResultPayload{
		ExecutionPhase: agentexec.HostUpdatePhaseRefresh, Before: found, After: found, HealthChecked: true, PackageManagerHealthy: true,
		Verification: agentexec.HostUpdateVerificationInconclusive,
		ReasonCode:   agentexec.ActionRefusalPackageInventoryChanged, Error: "package update inventory changed; replan required",
	}
	request := ai.PatrolUpdateRequest{ID: "patrol-update:look", CheckOnly: true, Planned: func(string) error { return nil }, Allowed: func(time.Time) bool { return true }}
	run := f.installer.InstallUpdates(context.Background(), f.plan, request)
	if run.State != ai.PatrolUpdateChecked || len(f.agent.requests) != 1 || f.agent.requests[0].ExpectedInventoryHash != testHostPackageEmptyInventoryHash {
		t.Fatalf("run = %+v, requests %+v", run, f.agent.requests)
	}
	record, _, err := f.store.GetActionAudit(run.ActionID)
	if err != nil || record.Request.CapabilityName != hostPackageCheckCapability || record.State != unified.ActionStateCompleted {
		t.Fatalf("record = %+v, %v", record, err)
	}
	if summary := unified.CanonicalActionResultV2(record).Execution.Summary; summary != "Package lists refreshed. 3 updates are waiting. Nothing was installed." {
		t.Fatalf("summary = %q", summary)
	}

	// A request to look never turns into an install, nor the other way around.
	f = newUpdateInstallerFixture(t, nil)
	if run := f.installer.InstallUpdates(context.Background(), f.plan, request); run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("looked where updates wait: %+v", run)
	}
	f = newUpdateInstallerFixture(t, offerPackageCheck)
	if run, _ := f.install(true); run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("installed where nothing waits: %+v", run)
	}
}

// The agent on a Proxmox node updates a container that has none of its own.
func TestPatrolUpdatesAContainerThroughItsNode(t *testing.T) {
	inside := func(resource *unified.Resource) {
		updates := resource.Agent.PackageUpdates
		updates.RebootRequired = true
		resource.Type, resource.Agent, resource.Name = unified.ResourceTypeSystemContainer, nil, "pihole"
		resource.Sources = []unified.DataSource{unified.SourceProxmox}
		resource.SourceStatus = map[unified.DataSource]unified.SourceStatus{unified.SourceProxmox: {Status: "online", LastSeen: resource.LastSeen}}
		resource.Proxmox = &unified.ProxmoxData{VMID: 105, NodeName: "node", Instance: "pve", RuntimeStatus: "running", PackageUpdates: updates, PackageUpdateAgentID: "agent-1"}
	}
	f := newUpdateInstallerFixture(t, inside)
	h := f.installer.resources
	support := func(support agentexec.HostPackageUpdateSupport) {
		h.SetActionExecutor(newRoutedActionExecutor(h, newHostUpdateActionExecutor(h, supportingHostUpdateAgent{f.agent, support})))
	}
	support(agentexec.HostPackageUpdateSupport{Ready: true})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Waiting != 3 || !status.Guest || !strings.Contains(status.Blocked, "too old") {
		t.Fatalf("an agent that can't reach into containers: %+v", status)
	}
	support(agentexec.HostPackageUpdateSupport{Ready: true, Containers: true})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); !status.RebootRequired {
		t.Fatalf("the container needs a restart: %+v", status)
	}
	run, _ := f.install(true)
	if run.State != ai.PatrolUpdateInstalled || len(f.agent.requests) != 1 || f.agent.requests[0].ContainerVMID != 105 || f.agent.agentID != "agent-1" {
		t.Fatalf("run = %+v, requests %+v to %q", run, f.agent.requests, f.agent.agentID)
	}
}

func TestPatrolSaysWhatAContainerNeedsForUpdates(t *testing.T) {
	container := unified.Resource{Type: unified.ResourceTypeSystemContainer, Proxmox: &unified.ProxmoxData{VMID: 105, NodeName: "node", Instance: "pve", RuntimeStatus: "running"}}
	for name, test := range map[string]struct {
		node *unified.AgentData
		says string
		fix  ai.PatrolUpdateFix
	}{
		"no agent on the node": {says: "Install the Pulse agent on its Proxmox machine", fix: ai.PatrolUpdateFixAgent},
		"commands off":         {node: &unified.AgentData{AgentID: "agent-1"}, says: "Commands are not enabled", fix: ai.PatrolUpdateFixCommands},
		"checks off":           {node: &unified.AgentData{AgentID: "agent-1", CommandsEnabled: true, APTCheckState: "disabled"}, says: "turned off on node", fix: ai.PatrolUpdateFixChecks},
		"both off":             {node: &unified.AgentData{AgentID: "agent-1", APTCheckState: "disabled"}, says: "turned off on node", fix: ai.PatrolUpdateFixChecks},
		"not reported":         {node: &unified.AgentData{AgentID: "agent-1", CommandsEnabled: true}, says: "Debian and Ubuntu"},
	} {
		registry := unified.NewRegistry(nil)
		if test.node != nil {
			registry.IngestResources([]unified.Resource{{
				ID: "agent:node", Type: unified.ResourceTypeAgent, Name: "node", LastSeen: time.Now(), Agent: test.node,
				Proxmox: &unified.ProxmoxData{NodeName: "node", Instance: "pve"},
			}})
		}
		target, gap := patrolGuestContainerUpdateTarget(newPatrolUpdateRegistry(registry), container)
		if !strings.Contains(gap, test.says) || target.fix != test.fix {
			t.Errorf("%s: %q, fix %q", name, gap, target.fix)
		}
		if onNode := test.fix == ai.PatrolUpdateFixCommands || test.fix == ai.PatrolUpdateFixChecks; onNode != (target.fixHostID != "") {
			t.Errorf("%s: fix on %q", name, target.fixHostID)
		}
	}
}

// The node's agent leaves its containers out when it isn't the pulse-agent
// service, and only its log used to say so.
func TestPatrolSaysWhenTheNodeAgentIsNotThePulseAgentService(t *testing.T) {
	container := unified.Resource{Type: unified.ResourceTypeSystemContainer, Proxmox: &unified.ProxmoxData{
		VMID: 105, NodeName: "node", Instance: "pve", RuntimeStatus: "running", PackageUpdateAgentID: "agent-1",
		PackageUpdates: &unified.AgentPackageUpdateMeta{Supported: true, Manager: "apt", Error: agentshost.APTInspectionNeedsService},
	}}
	if _, gap := patrolGuestContainerUpdateTarget(newPatrolUpdateRegistry(unified.NewRegistry(nil)), container); !strings.Contains(gap, "pulse-agent systemd service") {
		t.Errorf("gap = %q", gap)
	}
}

// A node whose status service has stopped calls every guest "unknown", so
// Patrol must not send somebody to start a container that is running.
func TestPatrolDoesNotCallAContainerStoppedWhenProxmoxCannotSay(t *testing.T) {
	for status, says := range map[string]string{
		"stopped": "once it is running",
		"unknown": "isn't saying whether it is running",
		"":        "isn't saying whether it is running",
	} {
		container := unified.Resource{Type: unified.ResourceTypeSystemContainer, Proxmox: &unified.ProxmoxData{VMID: 105, NodeName: "node", Instance: "pve", RuntimeStatus: status}}
		if _, gap := patrolGuestContainerUpdateTarget(newPatrolUpdateRegistry(unified.NewRegistry(nil)), container); !strings.Contains(gap, says) {
			t.Errorf("status %q: %q", status, gap)
		}
	}
}

// Proxmox warns against "apt-get upgrade" on its own machines, and that is what
// the agent runs.
func TestPatrolLeavesProxmoxMachinesAlone(t *testing.T) {
	for name, change := range map[string]func(*unified.Resource){
		"node with an agent": func(r *unified.Resource) { r.Proxmox = &unified.ProxmoxData{NodeName: "pve"} },
		"node without an agent": func(r *unified.Resource) {
			r.Sources, r.Agent, r.Proxmox = []unified.DataSource{unified.SourceProxmox}, nil, &unified.ProxmoxData{NodeName: "pve"}
		},
		"agent on an unconnected node": func(r *unified.Resource) { r.Agent.OSName = "Proxmox VE" },
		"backup server":                func(r *unified.Resource) { r.PBS = &unified.PBSData{} },
		"mail gateway":                 func(r *unified.Resource) { r.PMG = &unified.PMGData{} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newUpdateInstallerFixture(t, change)
			status := f.installer.UpdateStatus(context.Background(), "agent:host-1")
			if !strings.Contains(status.Gap, "Proxmox needs a full upgrade") || status.Fix != "" {
				t.Fatalf("status = %+v", status)
			}
			if run, _ := f.install(true); run.State != ai.PatrolUpdateSkipped || !strings.Contains(run.Summary, "Proxmox needs a full upgrade") {
				t.Fatalf("a schedule from before: %+v", run)
			}
		})
	}
}

func TestPatrolUpdatesTheMachineInsideAProxmoxGuest(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(r *unified.Resource) { r.Agent.LinkedVMID = "pve:100" })
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Gap != "" {
		t.Fatalf("status = %+v", status)
	}
}

// Pulse can hold a node and the agent on it as two resources. Patrol must see
// a Proxmox node under each of its IDs, and ask the agent for its containers.
func TestPatrolSeesANodeAndItsAgentAsOneMachine(t *testing.T) {
	registry := unified.NewRegistry(nil)
	now := time.Now()
	registry.IngestResources([]unified.Resource{
		{
			ID: "agent-node", Type: unified.ResourceTypeAgent, Name: "pvelab", LastSeen: now, Status: unified.StatusOnline,
			Sources: []unified.DataSource{unified.SourceProxmox}, Identity: unified.ResourceIdentity{Hostnames: []string{"pvelab"}},
			Proxmox: &unified.ProxmoxData{SourceID: "lab-pvelab", NodeName: "pvelab", Instance: "lab"},
		},
		{
			ID: "agent-inside", Type: unified.ResourceTypeAgent, Name: "pvelab", LastSeen: now, Status: unified.StatusOnline,
			Sources: []unified.DataSource{unified.SourceAgent}, Identity: unified.ResourceIdentity{MachineID: "machine-1", Hostnames: []string{"pvelab"}},
			Agent: &unified.AgentData{AgentID: "agent-1", Hostname: "pvelab"},
		},
	})
	if rows := registry.ListByType(unified.ResourceTypeAgent); len(rows) != 2 {
		t.Fatalf("the registry already joined them: %d", len(rows))
	}
	view := newPatrolUpdateRegistry(registry)
	if len(view.machines()) != 1 {
		t.Fatalf("machines = %+v", view.machines())
	}
	installer := &patrolUpdateInstaller{}
	for _, id := range []string{"agent-node", "agent-inside"} {
		target, gap := installer.target(view, id)
		if gap != patrolProxmoxMachineGap || target.fix != "" {
			t.Errorf("%s: %q, fix %q", id, gap, target.fix)
		}
	}
	container := unified.Resource{Type: unified.ResourceTypeSystemContainer, Proxmox: &unified.ProxmoxData{VMID: 111, NodeName: "pvelab", Instance: "lab", RuntimeStatus: "running"}}
	target, gap := patrolGuestContainerUpdateTarget(view, container)
	if target.fix != ai.PatrolUpdateFixCommands || target.fixHostID != view.machines()[0].ID {
		t.Fatalf("container: %q, fix %q on %q", gap, target.fix, target.fixHostID)
	}
}

func TestPatrolDoesNotTakeAFailedCheckForNothingWaiting(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		updates := resource.Agent.PackageUpdates
		updates.PendingCount, updates.Packages, updates.Error = 0, nil, agentshost.APTInspectionFailed
	})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); !strings.Contains(status.Gap, "The last check failed") {
		t.Fatalf("status = %+v", status)
	}
}

func TestPatrolUpdateWordsSuitWhatWasAsked(t *testing.T) {
	refused := &actionlifecycle.AvailabilityRefusedError{Readiness: unified.ResourceActionReadiness{
		ReasonCode: agentexec.ActionRefusalPackageInventoryChanged, Reason: "Refresh the plan before approving it.",
	}}
	for checkOnly, starts := range map[bool]string{false: "Not installed. ", true: "Patrol could not look for new updates. "} {
		run := patrolUpdateRun(unified.ActionAuditRecord{}, refused, checkOnly)
		if run.State != ai.PatrolUpdateSkipped || run.Summary != starts+patrolUpdateListChanged {
			t.Errorf("run = %+v", run)
		}
	}
}

// Something about a busy machine changes all the time, and Pulse then refuses
// the plan. That must not cost the whole night.
func TestPatrolPlansAgainWhenSomethingChanged(t *testing.T) {
	for name, test := range map[string]struct{ changes, plans, installs int }{
		"nothing":    {changes: 0, plans: 1, installs: 1},
		"twice":      {changes: 2, plans: 3, installs: 1},
		"every time": {changes: 99, plans: patrolUpdatePlanTries},
	} {
		t.Run(name, func(t *testing.T) {
			f := newUpdateInstallerFixture(t, nil)
			planned := []string{}
			run := f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
				ID: "patrol-update:test",
				Planned: func(actionID string) error {
					planned = append(planned, actionID)
					if len(planned) <= test.changes {
						now := time.Now().UTC()
						resource := hostUpdateActionResource(now)
						resource.Name = fmt.Sprintf("host-%d", len(planned)+1)
						f.installer.resources.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{resource}})
					}
					return nil
				},
				Allowed: func(time.Time) bool { return true },
			})
			if len(planned) != test.plans || len(f.agent.requests) != test.installs {
				t.Fatalf("%d plans and %d installs: %+v", len(planned), len(f.agent.requests), run)
			}
			if want := map[bool]ai.PatrolUpdateState{true: ai.PatrolUpdateInstalled, false: ai.PatrolUpdateSkipped}[test.installs > 0]; run.State != want {
				t.Fatalf("run = %+v", run)
			}
			if run.ActionID != planned[len(planned)-1] {
				t.Fatalf("the run names %s, not the last of %v", run.ActionID, planned)
			}
		})
	}
}

// Patrol looked at how the waiting updates went on other machines. What came in
// since then may be what went wrong there.
func TestPatrolInstallsOnlyWhatItLookedAt(t *testing.T) {
	waiting := func(names ...string) func(*unified.Resource) {
		return func(resource *unified.Resource) {
			for _, name := range names {
				resource.Agent.PackageUpdates.Packages = append(resource.Agent.PackageUpdates.Packages, unified.AgentPackageUpdate{Name: name, AvailableVersion: "2"})
			}
		}
	}
	f := newUpdateInstallerFixture(t, waiting("curl"))
	plans := 0
	run := f.installer.InstallUpdates(context.Background(), f.plan, ai.PatrolUpdateRequest{
		ID:       "patrol-update:test",
		Contents: f.installer.UpdateStatus(context.Background(), "agent:host-1").Contents(),
		Planned: func(string) error {
			plans++
			now := time.Now().UTC()
			resource := hostUpdateActionResource(now)
			waiting("curl", "nginx")(&resource)
			resource.Name = "renamed"
			f.installer.resources.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{resource}})
			return nil
		},
		Allowed: func(time.Time) bool { return true },
	})
	if run.State != ai.PatrolUpdateSkipped || !strings.Contains(run.Summary, patrolUpdateListChanged) || plans != 1 || len(f.agent.requests) != 0 {
		t.Fatalf("run = %+v after %d plans and %d installs", run, plans, len(f.agent.requests))
	}
}

// Patrol waits a moment for what passes, and writes down at once what doesn't.
func TestPatrolKnowsWhichRefusalsPass(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.agent.connected = false
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Blocked == "" || !status.Passing {
		t.Fatalf("agent away: %+v", status)
	}
	f = newUpdateInstallerFixture(t, nil)
	f.snapshot.EmergencyStop = true
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Blocked == "" || status.Passing {
		t.Fatalf("emergency stop: %+v", status)
	}
	for reason, passes := range map[string]bool{
		agentexec.ActionRefusalPackagePreflightTimedOut: true, agentexec.ActionRefusalPackageManagerBusy: true,
		agentexec.ActionRefusalPackageManagerUnhealthy: false, agentexec.ActionRefusalCapabilityUnavailable: false,
	} {
		if patrolUpdateRefusalPasses(reason) != passes {
			t.Errorf("%s: want %v", reason, passes)
		}
	}
}

func TestPatrolNamesTheImageToGoBackTo(t *testing.T) {
	const digest = "sha256:0123"
	for image, want := range map[string]string{
		"nginx:latest":              "nginx@" + digest,
		"nginx":                     "nginx@" + digest,
		"registry.lan:5000/app":     "registry.lan:5000/app@" + digest,
		"registry.lan:5000/app:2.1": "registry.lan:5000/app@" + digest,
		"ghcr.io/a/b:1@sha256:4567": "ghcr.io/a/b@" + digest,
		"sha256:89ab":               "",
		"":                          "",
	} {
		if got := patrolImageByDigest(image, digest); got != want {
			t.Errorf("%q: got %q, want %q", image, got, want)
		}
	}
	if got := patrolImageByDigest("nginx", ""); got != "" {
		t.Errorf("without a digest: %q", got)
	}
}

func TestPatrolOffersNoScheduleToAnAgentThatCannotInstall(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	support := agentexec.HostPackageUpdateSupport{Unavailable: agentexec.ProxmoxGuestStartUnavailableNotSystemdService}
	f.installer.support = func(string) agentexec.HostPackageUpdateSupport { return support }
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); !strings.Contains(status.Gap, "pulse-agent systemd service") {
		t.Fatalf("status = %+v", status)
	}
	// An agent that is away, or that can install, leaves no gap.
	for _, support = range []agentexec.HostPackageUpdateSupport{{}, {Ready: true}} {
		if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Gap != "" {
			t.Fatalf("%+v: status = %+v", support, status)
		}
	}
}

func TestPatrolDoesNotUpdateWhereAnInstallStoppedHalfway(t *testing.T) {
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		updates := resource.Agent.PackageUpdates
		updates.PendingCount, updates.Packages, updates.NeedsRepair = 0, nil, true
	})
	if status := f.installer.UpdateStatus(context.Background(), "agent:host-1"); status.Gap != ai.PatrolPackagesNeedRepair || status.CanCheck {
		t.Fatalf("status = %+v", status)
	}
}

func TestPatrolUpdateRegistryReadsGuestAgentsOncePerQuestion(t *testing.T) {
	registry := unified.NewRegistry(nil)
	agent := func(id, guest string, status unified.ResourceStatus) unified.Resource {
		return unified.Resource{ID: id, Type: unified.ResourceTypeAgent, Name: id, Status: status,
			Agent: &unified.AgentData{AgentID: id, LinkedVMID: guest}}
	}
	guest := func(id string) unified.Resource {
		return unified.Resource{ID: id, Type: unified.ResourceTypeVM, Name: id, Status: unified.StatusOnline}
	}
	registry.IngestResources([]unified.Resource{
		guest("vm-1"), guest("vm-2"), guest("vm-3"),
		agent("agent-1", "vm-1", unified.StatusOnline), agent("agent-2", "vm-2", unified.StatusOffline),
	})
	view := newPatrolUpdateRegistry(registry)
	if online, silent := view.linkedAgents(guest("vm-1")); len(online) != 1 || online[0].ID != "agent-1" || len(silent) != 0 {
		t.Fatalf("vm-1: online = %v, silent = %v", online, silent)
	}
	if online, silent := view.linkedAgents(guest("vm-2")); len(online) != 0 || len(silent) != 1 || silent[0].ID != "agent-2" {
		t.Fatalf("vm-2: online = %v, silent = %v", online, silent)
	}
	registry.IngestResources([]unified.Resource{agent("agent-3", "vm-3", unified.StatusOnline)})
	if online, _ := view.linkedAgents(guest("vm-3")); len(online) != 0 {
		t.Fatal("the agents were read again for every guest")
	}
	if online, _ := newPatrolUpdateRegistry(registry).linkedAgents(guest("vm-3")); len(online) != 1 {
		t.Fatal("a new question must see the new agent")
	}
}
