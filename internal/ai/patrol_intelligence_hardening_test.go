package ai

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type delayedGuestProber struct {
	mu        sync.Mutex
	agents    []agentexec.ConnectedAgent
	delay     time.Duration
	probedIPs map[string][]string
	finished  chan struct{}
}

func (p *delayedGuestProber) GetConnectedAgents() []agentexec.ConnectedAgent {
	return p.agents
}

func (p *delayedGuestProber) PingGuests(ctx context.Context, agentID string, ips []string) (map[string]PingResult, error) {
	p.mu.Lock()
	if p.probedIPs == nil {
		p.probedIPs = make(map[string][]string)
	}
	p.probedIPs[agentID] = append(p.probedIPs[agentID], ips...)
	p.mu.Unlock()

	if p.delay > 0 {
		// Deliberately outlive ctx cancellation to reproduce the late-worker race.
		time.Sleep(p.delay)
	}
	results := make(map[string]PingResult, len(ips))
	for _, ip := range ips {
		results[ip] = PingResult{Reachable: true}
	}
	if p.finished != nil {
		select {
		case p.finished <- struct{}{}:
		default:
		}
	}
	return results, nil
}

func TestGatherGuestIntelligence_CancellationHasNoDataRace(t *testing.T) {
	t.Parallel()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{
			{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online"},
		},
		VMs: []models.VM{
			{ID: "pve1:node1:100", VMID: 100, Name: "app-100", Node: "node1", Instance: "pve1", Status: "running", IPAddresses: []string{"10.0.0.100"}},
			{ID: "pve1:node1:101", VMID: 101, Name: "app-101", Node: "node1", Instance: "pve1", Status: "running", IPAddresses: []string{"10.0.0.101"}},
		},
	})

	finished := make(chan struct{}, 1)
	prober := &delayedGuestProber{
		agents:   []agentexec.ConnectedAgent{{AgentID: "agent-node1", Hostname: "node1"}},
		delay:    60 * time.Millisecond,
		finished: finished,
	}

	ps := NewPatrolService(nil, nil)
	ps.SetReadState(registry)
	ps.SetGuestProber(prober)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()

	intel := ps.gatherGuestIntelligence(ctx)
	// Immediately read every returned entry while the delayed probe worker is still running.
	for id, gi := range intel {
		if gi.Reachable != nil {
			t.Fatalf("expected timed-out guest %s to have nil Reachable, got %v", id, *gi.Reachable)
		}
	}

	// Wait for the late worker to finish and verify it did NOT mutate the returned snapshot.
	<-finished
	for id, gi := range intel {
		if gi.Reachable != nil {
			t.Fatalf("late worker mutated returned guest %s after cancellation", id)
		}
	}
}

func TestGatherGuestIntelligenceForScope_OnlyProbesInScopeGuests(t *testing.T) {
	t.Parallel()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{
			{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online"},
			{ID: "pve1-node2", Name: "node2", Instance: "pve1", Status: "online"},
		},
		VMs: []models.VM{
			{ID: "pve1:node1:100", VMID: 100, Name: "vm-100", Node: "node1", Instance: "pve1", Status: "running", IPAddresses: []string{"10.0.0.100"}},
			{ID: "pve1:node2:200", VMID: 200, Name: "vm-200", Node: "node2", Instance: "pve1", Status: "running", IPAddresses: []string{"10.0.0.200"}},
		},
	})

	newProber := func() *delayedGuestProber {
		return &delayedGuestProber{
			agents: []agentexec.ConnectedAgent{
				{AgentID: "agent-node1", Hostname: "node1"},
				{AgentID: "agent-node2", Hostname: "node2"},
			},
		}
	}

	ps := NewPatrolService(nil, nil)
	ps.SetReadState(registry)

	// 1. VM-scoped run probes ONLY vm-100 on node1.
	p1 := newProber()
	ps.SetGuestProber(p1)
	intel := ps.gatherGuestIntelligenceForScope(context.Background(), patrolRuntimeState{}, &PatrolScope{
		ResourceIDs: []string{"pve1:node1:100"},
	})
	if len(intel) != 1 || intel["pve1:node1:100"] == nil {
		t.Fatalf("expected only pve1:node1:100 in scoped intel, got %+v", intel)
	}
	if len(p1.probedIPs["agent-node1"]) != 1 || p1.probedIPs["agent-node1"][0] != "10.0.0.100" {
		t.Fatalf("expected only 10.0.0.100 probed on node1, got %+v", p1.probedIPs)
	}
	if len(p1.probedIPs["agent-node2"]) != 0 {
		t.Fatalf("expected node2 not to be probed on node1 VM scope, got %+v", p1.probedIPs)
	}

	// 2. Docker-scoped run (no matching VMs/containers) performs zero guest probes.
	p2 := newProber()
	ps.SetGuestProber(p2)
	intelDocker := ps.gatherGuestIntelligenceForScope(context.Background(), patrolRuntimeState{}, &PatrolScope{
		ResourceTypes: []string{"docker"},
	})
	if len(intelDocker) != 0 {
		t.Fatalf("expected empty guest intel for docker-only scope, got %+v", intelDocker)
	}
	if len(p2.probedIPs) != 0 {
		t.Fatalf("expected zero ping probes for docker-only scope, got %+v", p2.probedIPs)
	}

	// 3. Whole-estate run (nil scope) still probes both VMs.
	p3 := newProber()
	ps.SetGuestProber(p3)
	intelAll := ps.gatherGuestIntelligenceForScope(context.Background(), patrolRuntimeState{}, nil)
	if len(intelAll) != 2 {
		t.Fatalf("expected both guests in unscoped intel, got %+v", intelAll)
	}
	if len(p3.probedIPs["agent-node1"]) != 1 || len(p3.probedIPs["agent-node2"]) != 1 {
		t.Fatalf("expected both nodes probed on unscoped run, got %+v", p3.probedIPs)
	}
}
