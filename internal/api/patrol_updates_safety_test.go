package api

import (
	"context"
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

// A schedule approves every update it installs, so setting one asks the same
// of a caller as approving one update.
func TestPatrolUpdateScheduleNeedsSomebodyWhoMayApprove(t *testing.T) {
	router := &Router{config: &config.Config{}, authorizer: allowActionAuthorityAuthorizer{}, orgAccess: NewAuthorizationChecker(nil)}
	send := func(method string, token *config.APITokenRecord) int {
		request := httptest.NewRequest(method, "/api/ai/patrol/updates", nil)
		request = request.WithContext(context.WithValue(actionAuthorityContext(token), OrgIDContextKey, "default"))
		response := httptest.NewRecorder()
		router.requirePatrolUpdateAuthority(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })(response, request)
		return response.Code
	}
	nobodys := &config.APITokenRecord{ID: "nobody", OrgID: "default", Scopes: []string{config.ScopeAIExecute}}
	sams := ownerBoundActionToken("sam", "sam", config.ScopeAIExecute)
	reader := ownerBoundActionToken("reader", "sam", config.ScopeMonitoringRead)
	for _, method := range []string{http.MethodPut, http.MethodPost} {
		if code := send(method, nobodys); code != http.StatusForbidden {
			t.Errorf("%s with a token that belongs to nobody: %d", method, code)
		}
		if code := send(method, reader); code != http.StatusForbidden {
			t.Errorf("%s with a token that may not run actions: %d", method, code)
		}
		if code := send(method, sams); code != http.StatusNoContent {
			t.Errorf("%s with sam's token: %d", method, code)
		}
	}
	if code := send(http.MethodDelete, nobodys); code != http.StatusNoContent {
		t.Errorf("taking a schedule away: %d", code)
	}

	router.authorizer = fixedActionAuthorityAuthorizer(false)
	if code := send(http.MethodPut, sams); code != http.StatusForbidden {
		t.Errorf("a person who may not approve: %d", code)
	}
}

func patrolGuestFixture(t *testing.T, uid string) *updateInstallerFixture {
	t.Helper()
	f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
		updates := resource.Agent.PackageUpdates
		resource.Type, resource.Agent, resource.Name = unified.ResourceTypeSystemContainer, nil, "pihole"
		resource.Sources = []unified.DataSource{unified.SourceProxmox}
		resource.SourceStatus = map[unified.DataSource]unified.SourceStatus{unified.SourceProxmox: {Status: "online", LastSeen: resource.LastSeen}}
		resource.Proxmox = &unified.ProxmoxData{VMID: 105, GuestUID: uid, NodeName: "node", Instance: "pve", RuntimeStatus: "running", PackageUpdates: updates, PackageUpdateAgentID: "agent-1"}
	})
	h := f.installer.resources
	h.SetActionExecutor(newRoutedActionExecutor(h, newHostUpdateActionExecutor(h, supportingHostUpdateAgent{f.agent, agentexec.HostPackageUpdateSupport{Ready: true, Containers: true}})))
	return f
}

// Proxmox gives the ID of a deleted guest to the next one.
func TestPatrolUpdateScheduleDoesNotPassToAnotherGuest(t *testing.T) {
	for name, test := range map[string]struct {
		machine ai.PatrolUpdateMachine
		uid     string
		state   ai.PatrolUpdateState
	}{
		"the same guest":              {ai.PatrolUpdateMachine{GuestUID: "u1", Name: "pihole"}, "u1", ai.PatrolUpdateInstalled},
		"renamed":                     {ai.PatrolUpdateMachine{GuestUID: "u1", Name: "dns"}, "u1", ai.PatrolUpdateInstalled},
		"another guest":               {ai.PatrolUpdateMachine{GuestUID: "u1", Name: "pihole"}, "u2", ai.PatrolUpdateSkipped},
		"another name, no lasting ID": {ai.PatrolUpdateMachine{Name: "dns"}, "", ai.PatrolUpdateSkipped},
		"saved before Pulse kept it":  {ai.PatrolUpdateMachine{}, "u1", ai.PatrolUpdateInstalled},
	} {
		t.Run(name, func(t *testing.T) {
			f := patrolGuestFixture(t, test.uid)
			f.plan.Machine = test.machine
			if status := f.installer.UpdateStatus(t.Context(), "agent:host-1"); status.Machine.Name != "pihole" || status.Machine.GuestUID != test.uid {
				t.Fatalf("machine = %+v", status.Machine)
			}
			if run, _ := f.install(true); run.State != test.state || (len(f.agent.requests) == 1) != (test.state == ai.PatrolUpdateInstalled) {
				t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
			}
		})
	}
}

func TestPatrolUpdatesStopForASuspendedOrganization(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.installer.open = func() bool { return false }
	if run, _ := f.install(true); run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("suspended: %+v", run)
	}
	f = newUpdateInstallerFixture(t, nil)
	f.installer.open = func() bool { return true }
	if run, _ := f.install(true); run.State != ai.PatrolUpdateInstalled {
		t.Fatalf("active: %+v", run)
	}

	persistence := config.NewMultiTenantPersistence(t.TempDir())
	router := &Router{multiTenant: persistence}
	for id, test := range map[string]struct {
		status models.OrgStatus
		open   bool
	}{
		"active": {models.OrgStatusActive, true}, "unset": {"", true},
		"suspended": {models.OrgStatusSuspended, false}, "leaving": {models.OrgStatusPendingDeletion, false},
	} {
		if _, err := persistence.GetPersistence(id); err != nil {
			t.Fatal(err)
		}
		if err := persistence.SaveOrganization(&models.Organization{ID: id, Status: test.status}); err != nil {
			t.Fatal(err)
		}
		if router.organizationOpen(id) != test.open {
			t.Errorf("%s: open = %v", id, !test.open)
		}
	}
	if !router.organizationOpen("default") {
		t.Error("the default organization can't be suspended")
	}
}

func TestPatrolStopsWhenThePackageManagerNeedsRepair(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.agent.result.PackageManagerHealthy = false
	f.agent.result.RecoveryRequired = true
	f.agent.result.Verification = agentexec.HostUpdateVerificationInconclusive
	f.agent.result.ExecutionPhase = agentexec.HostUpdatePhaseVerify
	if run, _ := f.install(true); run.State != ai.PatrolUpdateFailed || !strings.Contains(run.Summary, "may need repair") {
		t.Fatalf("run = %+v", run)
	}
}

// A Proxmox product in a guest needs a full upgrade as much as one on hardware.
func TestPatrolLeavesProxmoxSoftwareInGuestsAlone(t *testing.T) {
	now := time.Now()
	build := func(change func(*unified.Resource)) *patrolUpdateRegistry {
		agent := hostUpdateActionResource(now)
		agent.ID, agent.Status = "agent-inside", unified.StatusOnline
		agent.Agent.LinkedVMID = "vm-100"
		change(&agent)
		registry := unified.NewRegistry(nil)
		registry.IngestResources([]unified.Resource{
			{ID: "vm-100", Type: unified.ResourceTypeVM, Name: "backup", LastSeen: now, Status: unified.StatusOnline, Sources: []unified.DataSource{unified.SourceProxmox}, Proxmox: &unified.ProxmoxData{VMID: 100, Instance: "pve", NodeName: "node"}},
			agent,
		})
		return newPatrolUpdateRegistry(registry)
	}
	installer := &patrolUpdateInstaller{}
	if _, gap := installer.target(build(func(*unified.Resource) {}), "vm-100"); gap != "" {
		t.Fatalf("an ordinary guest: %q", gap)
	}
	for name, change := range map[string]func(*unified.Resource){
		"backup server": func(r *unified.Resource) { r.PBS = &unified.PBSData{} },
		"mail gateway":  func(r *unified.Resource) { r.PMG = &unified.PMGData{} },
		"nested node":   func(r *unified.Resource) { r.Agent.OSName = "Proxmox VE" },
		"one that is not connected": func(r *unified.Resource) {
			r.Agent.PackageUpdates.Packages = []unified.AgentPackageUpdate{{Name: "proxmox-backup-server"}}
		},
	} {
		if _, gap := installer.target(build(change), "vm-100"); gap != patrolProxmoxGuestGap {
			t.Errorf("%s: %q", name, gap)
		}
	}
}

func TestPatrolRefusesABackupRuleItCannotKeep(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	handler, _ := newWatchHandler(t)
	handler.GetAIService(t.Context()).GetPatrolService().SetUpdateInstaller(f.installer)
	response := httptest.NewRecorder()
	handler.HandlePatrolUpdates(response, httptest.NewRequest(http.MethodPut, "/api/ai/patrol/updates",
		strings.NewReader(`{"resource_id":"agent:host-1","days":[],"start_minute":180,"end_minute":300,"timezone":"UTC","backup_days":7}`)))
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "backups") {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
}

// Every image update gives a container a new ID. A lock somebody set has to
// hold on that one too, or the schedule that came along installs anyway.
func TestPatrolUpdatesRespectTheLockOfARecreatedContainer(t *testing.T) {
	recreated := func(carry bool) (*updateInstallerFixture, *fakeDockerActionAgentCommander) {
		f := newUpdateInstallerFixture(t, func(resource *unified.Resource) {
			*resource = dockerContainerUpdateActionResource("app-container:radarr-2", "docker", time.Now().UTC())
			resource.Capabilities[len(resource.Capabilities)-1].AutoAuthorization = unified.AutoAuthorizeLowRisk
		})
		agent := &fakeDockerActionAgentCommander{}
		h := f.installer.resources
		h.SetActionExecutor(newRoutedActionExecutor(h, newDockerContainerActionExecutor(h, agent)))
		f.plan.ResourceID = "app-container:radarr-2"
		if err := f.store.SetResourceOperatorState(unified.ResourceOperatorState{CanonicalID: "app-container:radarr-1", NeverAutoRemediate: true, SetAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		locks := patrolChangeLocks{orgID: "default", resources: h}
		if locked, err := locks.Locked(); err != nil || len(locked) != 1 || locked[0] != "app-container:radarr-1" {
			t.Fatalf("locked = %v, %v", locked, err)
		}
		if carry {
			if err := locks.Carry("app-container:radarr-1", "app-container:radarr-2", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		return f, agent
	}
	f, agent := recreated(false)
	if run, _ := f.install(true); len(agent.typedUpdateCalls) != 1 {
		t.Fatalf("without a lock nothing holds it back: %+v", run)
	}
	f, agent = recreated(true)
	if status := f.installer.UpdateStatus(t.Context(), f.plan.ResourceID); !strings.Contains(status.Blocked, "never be changed automatically") {
		t.Fatalf("status = %+v", status)
	}
	if run, _ := f.install(true); run.State != ai.PatrolUpdateSkipped || len(agent.typedUpdateCalls) != 0 {
		t.Fatalf("run = %+v, %d requests", run, len(agent.typedUpdateCalls))
	}
}
