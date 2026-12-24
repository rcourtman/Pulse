package alerts

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// settled is drain for a synctest bubble, where the manager's own cleanup runs
// beside the test and may not race with a WaitGroup's Wait.
func settled(sent *dockerAlertMessages) (fired, resolved []Alert) {
	synctest.Wait()
	return sent.take()
}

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
			config := m.GetConfig()
			config.MaxAlertAgeDays = 1
			m.UpdateConfig(config)
			offline := brokenDockerHost()
			offline.Status = "offline"
			for range 30 {
				time.Sleep(time.Hour)
				m.HandleDockerHostOffline(offline)
				m.cleanupStaleMaps()
				m.Cleanup(24 * time.Hour)
			}
			if _, resolved := settled(sent); len(resolved) != 0 || len(m.GetActiveAlerts()) != 4 {
				t.Fatalf("a host silent for 30 hours closed %q, still open: %q", alertTypes(resolved), alertTypes(m.GetActiveAlerts()))
			}
			// It returns while a container is between two tries.
			back := brokenDockerHost()
			back.Containers[0].State, back.Containers[0].Health = "restarting", ""
			m.CheckDockerHost(back)
			m.cleanupStaleMaps()
			fired, resolved := settled(sent)
			if len(fired) != 0 || alertTypes(resolved) != "docker-host-offline" {
				t.Fatalf("when the host returned: fired %q, resolved %q", alertTypes(fired), alertTypes(resolved))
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
			for range 30 {
				time.Sleep(time.Hour)
				m.HandleHostOffline(host)
				m.cleanupStaleMaps()
			}
			if _, resolved := settled(sent); len(resolved) != 0 {
				t.Fatalf("an agent silent for 30 hours closed %q", alertTypes(resolved))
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
		fired, _ := settled(sent)
		time.Sleep(25 * time.Hour)
		m.cleanupStaleMaps()
		_, resolved := settled(sent)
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

// After a restart the first Proxmox readings arrive before any agent report.
// They may neither repeat an agent's alert nor call it recovered, because the
// agent may be alive and see the problem.
func TestNodeReadingsAfterRestartWaitForTheAgent(t *testing.T) {
	t.Parallel()
	for _, usage := range []float64{95, 20} {
		m, sent := newSilentAgentManager(t)
		host := silentAgentHost(95, false)
		host.LinkedNodeID = "pve-box"
		m.CheckHost(host)
		sent.drain(m)
		m.mu.Lock()
		m.hostTracker = newHostTracker() // what a restart forgets
		m.mu.Unlock()

		m.ExpectSilentHostAgent(host)
		m.CheckNode(silentAgentNode(usage))
		m.CheckHost(host)
		if fired, resolved := sent.drain(m); len(fired)+len(resolved) != 0 {
			t.Fatalf("node at %v%%: fired %q, resolved %q, want nothing", usage, alertTypes(fired), alertTypes(resolved))
		}

		// An agent that already reported is not silent.
		m.ExpectSilentHostAgent(host)
		if len(m.silentHostAgents) != 0 {
			t.Fatal("a reporting agent was taken for silent")
		}
	}
}

// Whether an alert was kept on purpose must survive a restart, or the first
// cleanup afterwards closes it.
func TestHeldAlertSurvivesARestart(t *testing.T) {
	t.Parallel()
	m, sent := dockerHostWentOffline(t)
	sent.drain(m)
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		alert.LastSeen = alert.LastSeen.Add(-48 * time.Hour)
	}
	m.mu.Unlock()
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	restarted := NewManagerWithDataDir(filepath.Dir(m.getAlertsDir()))
	t.Cleanup(restarted.Stop)
	restarted.cleanupStaleMaps()
	saved := restarted.GetActiveAlerts()
	if len(saved) != 3 { // the containers' alerts, the host's own was not held
		t.Fatalf("open after the restart = %q", alertTypes(saved))
	}
	for _, alert := range saved {
		if !alert.HeldAt.IsZero() {
			t.Errorf("%s exposes when it was held", alert.Type)
		}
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
			fired, resolved := settled(sent)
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

// The last try fails for another reason and Docker gives up.
func TestMemoryKillAlertClosesWhenTheContainerStopsForAnotherReason(t *testing.T) {
	t.Parallel()
	m, sent := newDockerMessageManager(t)
	m.CheckDockerHost(loopingContainer("exited", 2, 0, true))
	m.CheckDockerHost(loopingContainer("exited", 3, 0, false))
	if _, resolved := sent.drain(m); alertTypes(resolved) != "docker-container-oom-kill" {
		t.Fatalf("resolved %q, want the memory kill", alertTypes(resolved))
	}
}
