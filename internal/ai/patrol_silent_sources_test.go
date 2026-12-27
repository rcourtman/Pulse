package ai

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type outageRig struct {
	t      *testing.T
	state  models.StateSnapshot
	prompt string
}

// newOutageRig has a cluster of two nodes with twelve guests each, last heard
// from at the given time.
func newOutageRig(t *testing.T, seen time.Time) *outageRig {
	t.Helper()
	now := time.Now().UTC()
	rig := &outageRig{t: t, state: models.StateSnapshot{LastUpdate: now, ConnectionHealth: map[string]bool{"home": true, "office": true}}}
	for n := 1; n <= 2; n++ {
		node := fmt.Sprintf("pve%d", n)
		rig.state.Nodes = append(rig.state.Nodes, models.Node{
			ID: "home-" + node, Name: node, Instance: "home", ClusterName: "home", IsClusterMember: true,
			Status: "online", ConnectionHealth: "healthy", LastSeen: seen,
		})
		for g := 0; g < 12; g++ {
			vmid := n*100 + g
			rig.state.VMs = append(rig.state.VMs, models.VM{
				ID: fmt.Sprintf("home:%s:%d", node, vmid), VMID: vmid, Name: fmt.Sprintf("guest%d", vmid), Node: node, Instance: "home",
				Type: "qemu", Status: "running", LastBackup: now.Add(-time.Hour), LastSeen: seen,
			})
		}
	}
	return rig
}

func (r *outageRig) run(scope *PatrolScope) PatrolRunRecord {
	r.t.Helper()
	service := NewService(config.NewConfigPersistence(r.t.TempDir()), nil)
	service.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	service.provider = &mockProvider{}
	service.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(_ context.Context, request PatrolExecuteRequest, _ ChatStreamCallback) (*PatrolStreamResponse, error) {
			r.prompt = request.Prompt
			return &PatrolStreamResponse{Content: "Nothing to add."}, nil
		},
	})
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(r.state)
	patrol := NewPatrolService(service, &mockStateProvider{state: r.state})
	patrol.SetReadState(unifiedresources.NewMonitorAdapter(registry))
	patrol.SetUnifiedResourceProvider(unifiedresources.NewUnifiedAIAdapter(registry))
	patrol.SetConfig(PatrolConfig{Enabled: true, Interval: 10 * time.Minute, AnalyzeNodes: true, AnalyzeGuests: true})
	if scope == nil {
		patrol.runPatrol(context.Background())
	} else {
		scope.NoStream = true
		patrol.runScopedPatrol(context.Background(), *scope)
	}
	runs := patrol.runHistoryStore.GetRecent(1)
	if len(runs) != 1 || r.prompt == "" {
		r.t.Fatalf("no run was made: %+v", runs)
	}
	return runs[0]
}

func (r *outageRig) wantPrompt(says bool, texts ...string) {
	r.t.Helper()
	for _, text := range texts {
		if strings.Contains(r.prompt, text) != says {
			r.t.Errorf("prompt has %q = %t, want %t:\n%s", text, !says, says, r.prompt)
		}
	}
}

func TestPatrolRunIsToldWhichReadingsAreOld(t *testing.T) {
	fresh := newOutageRig(t, time.Now().UTC())
	fresh.run(nil)
	fresh.wantPrompt(false, "# No Fresh Data", "Disconnected:")

	lost := newOutageRig(t, time.Now().UTC().Add(-25*time.Minute))
	lost.state.ConnectionHealth["home"] = false
	lost.run(nil)
	lost.wantPrompt(true, "# No Fresh Data", "- agent (2), last report 25m ago: pve1, pve2", "- vm (24), last report 25m ago: guest100,", " and 14 more", "Disconnected: home")

	// A check of one guest is told the same about that guest, and that the
	// connection it is read through is down.
	scope := PatrolScope{ResourceIDs: []string{"home:pve1:100"}, Depth: PatrolDepthNormal, Reason: TriggerReasonManual, Context: "Manual request"}
	lost.run(&scope)
	lost.wantPrompt(true, "- vm (1), last report 25m ago: guest100\n", "Disconnected: home\nConnected: 0/1", "| home | — | node | Connectivity | critical | Instance disconnected |")
	lost.wantPrompt(false, "office", "guest101", "(home, home:pve1:100")
}

// Proxmox reports the guests of a dead node as unknown, which isn't stopped.
func TestPatrolRunDoesNotCallTheGuestsOfADeadNodeStopped(t *testing.T) {
	rig := newOutageRig(t, time.Now().UTC())
	rig.state.Nodes[1].Status, rig.state.Nodes[1].ConnectionHealth = "offline", "error"
	for i := range rig.state.VMs {
		if vm := &rig.state.VMs[i]; vm.Node == "pve2" {
			vm.Status, vm.LastSeen = "unknown", vm.LastSeen.Add(-10*time.Minute)
		}
	}
	rig.state.VMs[0].Status = "stopped"
	rig.run(nil)
	rig.wantPrompt(true, "Guests: 11 running, 1 stopped, 12 unknown", "- vm (12), last report 10m ago: guest200,")
}

func TestFullPatrolRunIsNotHealthyWhileAnAlertFires(t *testing.T) {
	rig := newOutageRig(t, time.Now().UTC())
	rig.state.ActiveAlerts = []models.Alert{{
		ID: "node-offline-home-pve2", Type: "offline", Level: "critical", ResourceID: "home-pve2", ResourceName: "pve2",
		Message: "Node 'pve2' is offline", StartTime: time.Now().Add(-9 * time.Minute),
	}}
	run := rig.run(nil)
	if run.FindingsSummary == "All healthy" || !strings.Contains(run.AIAnalysis+run.FindingsSummary, "alert still active") {
		t.Errorf("a run while a node is offline is summed up as %q:\n%s", run.FindingsSummary, run.AIAnalysis)
	}

	rig.state.ActiveAlerts = nil
	if run := rig.run(nil); run.FindingsSummary != "All healthy" {
		t.Errorf("without an alert: %q", run.FindingsSummary)
	}
}
