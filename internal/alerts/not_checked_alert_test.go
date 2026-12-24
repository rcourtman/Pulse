package alerts

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// The hourly cleanup closes alerts nothing has checked for a day. An alert of a
// host known to be silent is not one of them, however long the silence lasts.
func TestAlertsOfSilentHostsOutliveTheStaleCleanup(t *testing.T) {
	t.Parallel()
	t.Run("docker host", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			m, sent := dockerHostWentOffline(t)
			defer m.Stop()
			sent.drain(m)
			offline := brokenDockerHost()
			offline.Status = "offline"
			for range 50 {
				time.Sleep(time.Hour)
				m.HandleDockerHostOffline(offline)
				m.cleanupStaleMaps()
			}
			if _, resolved := sent.drain(m); len(resolved) != 0 {
				t.Fatalf("a host silent for two days closed %q", alertTypes(resolved))
			}
			m.CheckDockerHost(brokenDockerHost())
			if fired, _ := sent.drain(m); len(fired) != 0 {
				t.Fatalf("known problems were announced again: %q", alertTypes(fired))
			}
		})
	})
	t.Run("agent", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			m, sent := newSilentAgentManager(t)
			defer m.Stop()
			host := silentAgentHost(95, true)
			agentWentSilent(t, m, sent, host, everySilentAgentProblem)
			for range 50 {
				time.Sleep(time.Hour)
				m.HandleHostOffline(host)
				m.cleanupStaleMaps()
			}
			if _, resolved := sent.drain(m); len(resolved) != 0 {
				t.Fatalf("an agent silent for two days closed %q", alertTypes(resolved))
			}
		})
	})
}

func TestStaleCleanupDoesNotCallAnAlertRecovered(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, sent := newDockerMessageManager(t)
		defer m.Stop()
		m.CheckDockerHost(brokenDockerHost())
		m.CheckDockerHost(brokenDockerHost())
		fired, _ := sent.drain(m)
		time.Sleep(25 * time.Hour)
		m.cleanupStaleMaps()
		_, resolved := sent.drain(m)
		if len(fired) == 0 || len(resolved) != len(fired) {
			t.Fatalf("closed %d of %d alerts", len(resolved), len(fired))
		}
		for _, alert := range resolved {
			if alert.Resolution == nil || alert.Resolution.Reason != AlertResolutionNotChecked || alert.Resolution.Summary() == "" {
				t.Errorf("%s closed as %+v", alert.Type, alert.Resolution)
			}
		}
	})
}

// After a restart the first Proxmox readings arrive before Pulse has noticed
// that the agent is still dead.
func TestFirstNodeReadingAfterRestartDoesNotRepeatASilentAgentsAlerts(t *testing.T) {
	t.Parallel()
	m, sent := newSilentAgentManager(t)
	host := silentAgentHost(95, false)
	host.LinkedNodeID = "pve-box"
	m.CheckHost(host)
	sent.drain(m)
	m.mu.Lock()
	m.hostTracker = newHostTracker() // what a restart forgets
	m.mu.Unlock()

	m.ExpectSilentHostAgent(host)
	m.CheckNode(silentAgentNode(95))
	if fired, resolved := sent.drain(m); len(fired)+len(resolved) != 0 {
		t.Fatalf("fired %q, resolved %q, want nothing", alertTypes(fired), alertTypes(resolved))
	}
}

func loopingContainer(state string, restarts int, uptime int64, oom bool) models.DockerHost {
	started := time.Now()
	return models.DockerHost{ID: "vm", Hostname: "vm", DisplayName: "vm", Containers: []models.DockerContainer{{
		ID: "ccc", Name: "api", State: state, Status: state, RestartCount: restarts, UptimeSeconds: uptime, StartedAt: &started, OOMKilled: &oom,
	}}}
}

// Restarting or recreating a container sets Docker's count back to zero. A loop
// that goes on after that is still a loop.
func TestRestartLoopSurvivesAResetRestartCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, sent := newDockerMessageManager(t)
		defer m.Stop()
		for round := range 2 {
			for restarts := range 20 {
				m.CheckDockerHost(loopingContainer("running", restarts, 5, false))
				time.Sleep(30 * time.Second)
			}
			fired, resolved := sent.drain(m)
			if want := 1 - round; len(fired) != want || len(resolved) != 0 {
				t.Fatalf("round %d: fired %q, resolved %q", round, alertTypes(fired), alertTypes(resolved))
			}
		}
	})
}

func TestContainerKilledForMemoryOnEveryTryIsNotResolvedBetweenThem(t *testing.T) {
	t.Parallel()
	m, sent := newDockerMessageManager(t)
	for restarts := range 4 {
		m.CheckDockerHost(loopingContainer("exited", restarts, 0, true))
		m.CheckDockerHost(loopingContainer("restarting", restarts, 0, true))
		m.CheckDockerHost(loopingContainer("running", restarts+1, 5, false))
	}
	fired, resolved := sent.drain(m)
	oom := 0
	for _, alert := range fired {
		if alert.Type == "docker-container-oom-kill" {
			oom++
		}
	}
	if oom != 1 || len(resolved) != 0 {
		t.Fatalf("fired %q, resolved %q, want one memory kill and no recovery", alertTypes(fired), alertTypes(resolved))
	}
	m.CheckDockerHost(loopingContainer("running", 4, 301, false))
	// The restart loop alert waits for a whole window without a restart.
	if _, resolved := sent.drain(m); alertTypes(resolved) != "docker-container-oom-kill docker-container-state" {
		t.Fatalf("resolved %q once it stayed up", alertTypes(resolved))
	}
}
