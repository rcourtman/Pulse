package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func reenrollBlockTestReport(agentID string, at time.Time) agentsdocker.Report {
	return agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{
			ID:              agentID,
			Version:         "6.4.1",
			Type:            "unified",
			IntervalSeconds: 30,
		},
		Host: agentsdocker.HostInfo{
			Hostname:  "alpine-docker",
			MachineID: "machine-alpine-docker",
			TotalCPU:  4,
		},
		Containers: []agentsdocker.Container{
			{ID: "container-" + agentID, Name: "portainer"},
		},
		Timestamp: at,
	}
}

// Removing a Docker host blocks its reports, but a token minted after the
// removal is explicit re-enroll intent and must clear the block — the same
// rule host agents follow (#1581). Before this rule the re-enrolled host was
// rejected until a server restart happened to wipe the in-memory block, which
// read as "Docker tab missing until reboot" (#1728). The block must also
// survive a restart via the persisted store, so the restart itself never
// becomes the thing that lifts it.
func TestDockerRemovalBlockClearsOnFreshTokenReenroll(t *testing.T) {
	monitor := newTestMonitor(t)
	base := time.Now().UTC().Add(-2 * time.Hour)

	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: base}
	host, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", base.Add(time.Minute)), oldToken)
	if err != nil {
		t.Fatalf("initial report: %v", err)
	}

	if _, err := monitor.RemoveDockerHost(host.ID); err != nil {
		t.Fatalf("remove docker host: %v", err)
	}

	// The still-running old agent keeps presenting its pre-removal token and
	// stays blocked.
	if _, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", base.Add(2*time.Minute)), oldToken); err == nil {
		t.Fatal("expected pre-removal token report to stay blocked")
	}

	// Simulate a server restart: the in-memory map resets while the persisted
	// entry remains. The block must hold.
	monitor.mu.Lock()
	monitor.removedDockerHosts = make(map[string]time.Time)
	monitor.mu.Unlock()
	if _, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", base.Add(3*time.Minute)), oldToken); err == nil {
		t.Fatal("expected persisted removal block to survive restart")
	}

	// A token minted after removal clears the block and the report lands.
	freshToken := &config.APITokenRecord{ID: "token-new", CreatedAt: time.Now().UTC()}
	reenrolled, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", base.Add(4*time.Minute)), freshToken)
	if err != nil {
		t.Fatalf("fresh-token re-enroll rejected: %v", err)
	}

	hosts := monitor.state.GetDockerHosts()
	if len(hosts) != 1 || hosts[0].ID != reenrolled.ID {
		ids := make([]string, 0, len(hosts))
		for _, h := range hosts {
			ids = append(ids, h.ID)
		}
		t.Fatalf("expected exactly the re-enrolled host in state, got %v", ids)
	}

	monitor.mu.RLock()
	_, stillBlockedInMemory := monitor.removedDockerHosts[host.ID]
	monitor.mu.RUnlock()
	if stillBlockedInMemory {
		t.Fatal("expected in-memory removal block to be cleared by fresh-token re-enroll")
	}
	for _, entry := range monitor.state.GetRemovedDockerHosts() {
		if entry.ID == host.ID {
			t.Fatal("expected persisted removal block to be cleared by fresh-token re-enroll")
		}
	}
}

// The order docs/UNIFIED_AGENT.md gives for switching an agent that already
// reports the whole machine to Docker only: remove the machine, create a new
// token, reinstall. Changing the options alone leaves the machine to go
// offline, and a token created before the removal stays blocked.
func TestSwitchToDockerOnlyNeedsRemovalThenFreshToken(t *testing.T) {
	monitor := newTestMonitor(t)
	monitor.config = &config.Config{}
	monitor.hostTokenBindings = make(map[string]string)
	monitor.removedHostAgents = make(map[string]time.Time)
	base := time.Now().UTC().Add(-time.Hour)
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: base}
	earlierToken := &config.APITokenRecord{ID: "token-earlier", CreatedAt: base}

	host, err := monitor.ApplyHostReport(hostRemovalLifecycleReport(
		"machine-alpine-docker", "machine-alpine-docker", "agent-alpine", "alpine-docker", "linux", time.Now().UTC(),
	), oldToken)
	if err != nil {
		t.Fatalf("host report: %v", err)
	}
	if _, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", time.Now().UTC()), oldToken); err != nil {
		t.Fatalf("docker report: %v", err)
	}

	later := time.Now().Add(time.Hour)
	monitor.evaluateHostAgents(later)
	if hosts := monitor.state.GetHosts(); len(hosts) != 1 || hosts[0].Status != "offline" {
		t.Fatalf("hosts after the machine stopped reporting = %+v, want one offline", hosts)
	}

	if _, err := monitor.RemoveHostAgent(host.ID); err != nil {
		t.Fatalf("remove machine: %v", err)
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 0 {
		t.Fatalf("Docker hosts after removing the machine = %+v, want none", hosts)
	}
	for _, token := range []*config.APITokenRecord{oldToken, earlierToken} {
		if _, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", time.Now().UTC()), token); err == nil {
			t.Fatalf("report with %s was accepted, want it blocked", token.ID)
		}
	}

	freshToken := &config.APITokenRecord{ID: "token-new", CreatedAt: time.Now().UTC().Add(time.Second)}
	if _, err := monitor.ApplyDockerReport(reenrollBlockTestReport("agent-alpine", time.Now().UTC()), freshToken); err != nil {
		t.Fatalf("docker report with a new token: %v", err)
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 {
		t.Fatalf("Docker hosts after reinstalling = %+v, want one", hosts)
	}
	if hosts := monitor.state.GetHosts(); len(hosts) != 0 {
		t.Fatalf("hosts after reinstalling Docker-only = %+v, want none", hosts)
	}
}
