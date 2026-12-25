package monitoring

import (
	"encoding/json"
	"testing"
	"time"

	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestReportsCarryWhatTheAgentCouldNotRead(t *testing.T) {
	m := newTestMonitor(t)
	dockerReport := agentsdocker.Report{
		Timestamp:        time.Now().UTC(),
		Agent:            agentsdocker.AgentInfo{ID: "unread-agent", IntervalSeconds: 30},
		Host:             agentsdocker.HostInfo{Hostname: "unread-docker", Swarm: &agentsdocker.SwarmInfo{NodeID: "n", LocalState: "active"}},
		UnreadContainers: []string{"c1"},
	}
	dockerReport.Host.Swarm.ServicesUnavailable = true
	host, err := m.ApplyDockerReport(dockerReport, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(host.UnreadContainers) != 1 || !host.ServicesUnavailable {
		t.Fatalf("docker host = unread %v, services unavailable %v", host.UnreadContainers, host.ServicesUnavailable)
	}

	hostReport := agentshost.Report{
		Timestamp:         time.Now().UTC(),
		Agent:             agentshost.AgentInfo{ID: "unread-host-agent", IntervalSeconds: 30},
		Host:              agentshost.HostInfo{ID: "unread-host", Hostname: "tower"},
		UnraidUnavailable: true,
	}
	machine, err := m.ApplyHostReport(hostReport, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !machine.UnraidUnavailable {
		t.Fatal("the failed Unraid read was dropped")
	}

	// Reports that read everything stay byte for byte what older servers know.
	for _, report := range []any{agentsdocker.Report{Host: agentsdocker.HostInfo{Swarm: &agentsdocker.SwarmInfo{}}}, agentshost.Report{}} {
		wire, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(wire, &fields); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"unreadContainers", "unraidUnavailable"} {
			if _, sent := fields[name]; sent {
				t.Fatalf("%s sent when nothing failed", name)
			}
		}
	}
}
