package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A Kubernetes node often is a Proxmox VM with an agent inside. A node that
// isn't ready is a warning about the machine, not a reason to drop what its
// agent still reports.
func TestNodeThatIsNotReadyKeepsItsAgentReadings(t *testing.T) {
	now := time.Now().UTC()
	guestID := makeGuestID("pve-a", "node1", 105)
	for _, tc := range []struct {
		name       string
		agentAge   time.Duration
		machine    unifiedresources.ResourceStatus
		wantStatus string
	}{
		{name: "agent answers", machine: unifiedresources.StatusWarning, wantStatus: "online"},
		{name: "agent went quiet", agentAge: time.Hour, machine: unifiedresources.StatusOffline, wantStatus: "offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := unifiedresources.NewRegistry(nil)
			registry.IngestSnapshot(models.StateSnapshot{
				VMs: []models.VM{{ID: guestID, Instance: "pve-a", Node: "node1", VMID: 105, Name: "worker-3", Status: "running", LastSeen: now}},
				Hosts: []models.Host{{
					ID: "h1", Hostname: "worker-3", MachineID: "m1", LinkedVMID: guestID, Status: "online",
					LastSeen: now.Add(-tc.agentAge), IntervalSeconds: 30,
					Memory: models.Memory{Total: 8 << 30, Used: 2 << 30, Free: 6 << 30, Usage: 25},
				}},
				KubernetesClusters: []models.KubernetesCluster{{
					ID: "c1", Name: "prod", Status: "online", LastSeen: now, IntervalSeconds: 30,
					Nodes: []models.KubernetesNode{{UID: "u1", Name: "worker-3", MachineID: "m1"}},
				}},
			})
			registry.MarkStale(now, nil)
			hosts := registry.Hosts()
			if len(hosts) != 1 || hosts[0].Status() != tc.machine {
				t.Fatalf("want one machine, %s: got %v", tc.machine, hosts)
			}
			if got := hostFromReadStateView(hosts[0]).Status; got != tc.wantStatus {
				t.Errorf("agent status = %q, want %q", got, tc.wantStatus)
			}
			mon := &Monitor{state: models.NewState(), resourceStore: unifiedresources.NewMonitorAdapter(registry)}
			_, linked := mon.previousGuestContextForInstance("pve-a").hostAgentsByVMID[guestID]
			if linked != (tc.wantStatus == "online") {
				t.Errorf("agent readings used for its VM = %v", linked)
			}
		})
	}
}
