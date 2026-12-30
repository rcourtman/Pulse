package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Someone who installs updates by hand has to see what they could go back to.
func TestContract_ActionReviewShowsTheLastBackupOfAGuest(t *testing.T) {
	made := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	guest := func(id string, kind unified.ResourceType, vmid int, backup time.Time) unified.Resource {
		return unified.Resource{
			ID: id, Type: kind, Name: id, LastSeen: time.Now(), Status: unified.StatusOnline,
			Sources: []unified.DataSource{unified.SourceProxmox},
			Proxmox: &unified.ProxmoxData{SourceID: id, Instance: "lab", NodeName: "node", VMID: vmid, LastBackup: backup},
		}
	}
	agent := func(id, vm string) unified.Resource {
		return unified.Resource{
			ID: id, Type: unified.ResourceTypeAgent, Name: id, LastSeen: time.Now(), Status: unified.StatusOnline,
			Sources:  []unified.DataSource{unified.SourceAgent},
			Identity: unified.ResourceIdentity{MachineID: id, Hostnames: []string{id}},
			Agent:    &unified.AgentData{AgentID: id, Hostname: id, LinkedVMID: vm},
		}
	}
	registry := unified.NewRegistry(nil)
	registry.IngestResources([]unified.Resource{
		guest("backed-up", unified.ResourceTypeSystemContainer, 101, made),
		guest("never", unified.ResourceTypeSystemContainer, 102, time.Time{}),
		guest("vm-one", unified.ResourceTypeVM, 103, made),
		guest("vm-two", unified.ResourceTypeVM, 104, made),
		agent("inside-one", "vm-one"),
		agent("inside-two", "vm-two"),
		agent("also-two", "vm-two"),
		agent("plain", ""),
	})
	project := func(id, capability string, state unified.ActionState) *actionGuestBackup {
		t.Helper()
		projection := projectActionAudit(unified.ActionAuditRecord{
			State: state, Request: unified.ActionRequest{ResourceID: id, CapabilityName: capability},
		}, registry)
		if projection.Resource == nil {
			t.Fatalf("%s is not among the resources", id)
		}
		return projection.Resource.GuestBackup
	}

	for _, id := range []string{"backed-up", "inside-one"} {
		if backup := project(id, hostPackageUpdateCapability, unified.ActionStatePending); backup == nil || !backup.LastAt.Equal(made) {
			t.Errorf("%s: %+v", id, backup)
		}
	}
	never := project("never", hostPackageUpdateCapability, unified.ActionStatePending)
	if never == nil || !never.LastAt.IsZero() {
		t.Fatalf("a guest without a backup: %+v", never)
	}
	if wire, err := json.Marshal(actionResourcePresentation{GuestBackup: never}); err != nil || !strings.Contains(string(wire), `"guestBackup":{}`) {
		t.Fatalf("wire = %s, %v", wire, err)
	}
	// Two agents claim the second VM, so its backup may be of another machine.
	for _, id := range []string{"also-two", "plain"} {
		if backup := project(id, hostPackageUpdateCapability, unified.ActionStatePending); backup != nil {
			t.Errorf("%s: %+v", id, backup)
		}
	}
	if backup := project("backed-up", hostPackageUpdateCapability, unified.ActionStateCompleted); backup != nil {
		t.Errorf("after the update: %+v", backup)
	}
	if backup := project("backed-up", hostPackageCheckCapability, unified.ActionStatePending); backup != nil {
		t.Errorf("a check changes nothing: %+v", backup)
	}
}

func TestActionBackupRequiresUniqueAgentEvenOffline(t *testing.T) {
	for _, first := range []unified.ResourceStatus{unified.StatusOnline, unified.StatusOffline} {
		registry := unified.NewRegistry(nil)
		agent := func(id string, status unified.ResourceStatus) unified.Resource {
			return unified.Resource{ID: id, Type: unified.ResourceTypeAgent, Name: id, Status: status, LastSeen: time.Now(), Identity: unified.ResourceIdentity{MachineID: id}, Sources: []unified.DataSource{unified.SourceAgent}, Agent: &unified.AgentData{AgentID: id, Hostname: id, LinkedVMID: "vm"}}
		}
		vm := unified.Resource{ID: "vm", Name: "vm", Type: unified.ResourceTypeVM, Sources: []unified.DataSource{unified.SourceProxmox}, Proxmox: &unified.ProxmoxData{SourceID: "vm", VMID: 120, LastBackup: time.Now()}}
		registry.IngestResources([]unified.Resource{vm, agent("one", first), agent("two", unified.StatusOffline)})
		for _, id := range []string{"one", "two"} {
			got := projectActionAudit(unified.ActionAuditRecord{State: unified.ActionStatePending, Request: unified.ActionRequest{ResourceID: id, CapabilityName: hostPackageUpdateCapability}}, registry)
			if got.Resource == nil || got.Resource.GuestBackup != nil {
				t.Errorf("%s %s: %+v", first, id, got.Resource)
			}
		}
		if agents := newPatrolUpdateRegistry(registry).agentsInside(vm); len(agents) != 1 || first == unified.StatusOnline && agents[0].ID != "one" {
			t.Errorf("dispatch selection: %+v", agents)
		}
	}
}
