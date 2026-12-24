package alerts

import (
	"path/filepath"
	"slices"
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
			config := m.GetConfig()
			config.MaxAlertAgeDays = 1
			// The host's own switch doesn't cover its containers.
			config.Overrides["vm"] = ThresholdConfig{Disabled: true}
			m.UpdateConfig(config)
			settled(sent) // closes the host's own alert
			offline := brokenDockerHost()
			offline.Status = "offline"
			for range 30 {
				time.Sleep(time.Hour)
				m.HandleDockerHostOffline(offline)
				m.cleanupStaleMaps()
				m.Cleanup(24 * time.Hour)
			}
			if _, resolved := settled(sent); len(resolved) != 0 || len(m.GetActiveAlerts()) != 3 {
				t.Fatalf("a host silent for 30 hours closed %q, still open: %q", alertTypes(resolved), alertTypes(m.GetActiveAlerts()))
			}
			// It returns while a container is between two tries.
			back := brokenDockerHost()
			back.Containers[0].State, back.Containers[0].Health = "restarting", ""
			m.CheckDockerHost(back)
			m.cleanupStaleMaps()
			fired, resolved := settled(sent)
			if len(fired)+len(resolved) != 0 {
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

// A container can spend days between two tries at every report. Its alerts were
// looked at each time, so the cleanup may not close them.
func TestAlertsOfAContainerSeenOnlyBetweenTriesStayOpen(t *testing.T) {
	t.Parallel()
	unhealthy := func(state, health string, uptime int64) models.DockerHost {
		host := loopingContainer(state, 1, uptime, false)
		host.Containers[0].Health = health
		return host
	}
	for name, test := range map[string]struct {
		alertType string
		open      []models.DockerHost
		between   func(report int) models.DockerHost
	}{
		"stopped": {"docker-container-state",
			[]models.DockerHost{loopingContainer("exited", 1, 0, false), loopingContainer("exited", 1, 0, false)},
			func(int) models.DockerHost { return loopingContainer("running", 1, 5, false) }},
		"unhealthy, restarting": {"docker-container-health",
			[]models.DockerHost{unhealthy("running", "unhealthy", 7200), unhealthy("running", "unhealthy", 7200)},
			func(int) models.DockerHost { return unhealthy("restarting", "", 0) }},
		"unhealthy, starting": {"docker-container-health",
			[]models.DockerHost{unhealthy("running", "unhealthy", 7200), unhealthy("running", "unhealthy", 7200)},
			func(int) models.DockerHost { return unhealthy("running", "starting", 5) }},
		"restart loop": {"docker-container-restart-loop",
			[]models.DockerHost{loopingContainer("running", 0, 5, false), loopingContainer("running", 9, 5, false)},
			func(report int) models.DockerHost { return loopingContainer("running", 10+report, 5, false) }},
		"killed for memory": {"docker-container-oom-kill",
			[]models.DockerHost{loopingContainer("exited", 1, 0, true)},
			func(int) models.DockerHost { return loopingContainer("running", 1, 5, false) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				m, sent := newDockerMessageManager(t)
				defer m.Stop()
				for _, host := range test.open {
					m.CheckDockerHost(host)
				}
				isOpen := func() bool {
					return slices.ContainsFunc(m.GetActiveAlerts(), func(alert Alert) bool { return alert.Type == test.alertType })
				}
				if !isOpen() {
					t.Fatalf("open = %q, want %s", alertTypes(m.GetActiveAlerts()), test.alertType)
				}
				for report := range 30 {
					time.Sleep(time.Hour)
					m.CheckDockerHost(test.between(report))
					m.cleanupStaleMaps()
				}
				if _, resolved := settled(sent); !isOpen() {
					t.Fatalf("closed %q", alertTypes(resolved))
				}
			})
		})
	}
}
