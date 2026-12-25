package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A VM and the agent inside it are one machine. Maintenance set on the agent
// holds the VM's Proxmox alerts, and no other VM's.
func TestMaintenanceOnAGuestsAgentHoldsItsPowerOffAlert(t *testing.T) {
	guest := func(vmid int) string { return makeGuestID("lab", "pve1", vmid) }
	vm := func(vmid int, name string) models.VM {
		return models.VM{ID: guest(vmid), VMID: vmid, Name: name, Node: "pve1", Instance: "lab", Type: "qemu", Status: "running"}
	}
	host := func(id, name, link string) models.Host {
		return models.Host{ID: id, Hostname: name, Status: "online", LastSeen: time.Now(), LinkedVMID: link}
	}
	for _, tc := range []struct {
		name   string
		scope  unifiedresources.MaintenanceScope
		ended  bool
		second bool
		held   bool
	}{
		{name: "this resource only", scope: unifiedresources.MaintenanceScopeResource, held: true},
		{name: "and descendants", scope: unifiedresources.MaintenanceScopeResourceAndDescendants, held: true},
		{name: "window over", scope: unifiedresources.MaintenanceScopeResource, ended: true},
		{name: "two agents claim the VM", scope: unifiedresources.MaintenanceScopeResource, second: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts := []models.Host{host("nas-agent", "nas", guest(100)), host("db-agent", "db", guest(101))}
			if tc.second {
				hosts = append(hosts, host("copy-agent", "copy", guest(100)))
			}
			store := unifiedresources.NewMemoryStore()
			registry := unifiedresources.NewRegistry(store)
			registry.IngestSnapshot(models.StateSnapshot{VMs: []models.VM{vm(100, "nas"), vm(101, "db")}, Hosts: hosts})
			adapter := unifiedresources.NewMonitorAdapter(registry)
			agentID := ""
			for _, view := range adapter.Hosts() {
				if view.Hostname() == "nas" {
					agentID = view.ID()
				}
			}
			start, end := time.Now().Add(-2*time.Hour).UTC(), time.Now().Add(time.Hour).UTC()
			if tc.ended {
				end = time.Now().Add(-time.Hour).UTC()
			}
			if err := store.SetResourceOperatorState(unifiedresources.ResourceOperatorState{
				CanonicalID: agentID, MaintenanceStartAt: &start, MaintenanceEndAt: &end, MaintenanceScope: tc.scope,
			}); err != nil {
				t.Fatal(err)
			}
			manager := alerts.NewManagerWithDataDir(t.TempDir())
			t.Cleanup(manager.Stop)
			monitor := &Monitor{alertManager: manager}
			monitor.installOperatorIntentResolver(adapter)
			reason := func(vmid int) string {
				preview, err := manager.PreviewIntentPolicy(alerts.AlertIntentPolicyPreviewRequest{
					ResourceID: guest(vmid), ResourceType: "vm", Signal: string(alerts.AlertIntentSignalOffline), ConditionActive: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				return preview.Reason
			}
			if held := reason(100) == "operator_maintenance"; held != tc.held {
				t.Fatalf("power-off alert held = %t, want %t", held, tc.held)
			}
			if reason(101) == "operator_maintenance" {
				t.Fatal("another VM's alert was held")
			}
		})
	}
}
