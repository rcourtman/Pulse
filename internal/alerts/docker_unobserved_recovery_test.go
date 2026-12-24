package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type dockerAlertMessages struct {
	mu       sync.Mutex
	fired    []Alert
	resolved []Alert
}

func (r *dockerAlertMessages) take() (fired, resolved []Alert) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fired, resolved = r.fired, r.resolved
	r.fired, r.resolved = nil, nil
	return fired, resolved
}

func newDockerMessageManager(t *testing.T) (*Manager, *dockerAlertMessages) {
	t.Helper()
	m := newTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	config.ActivationState = ActivationActive
	config.FlappingEnabled = false
	m.UpdateConfig(config)
	sent := &dockerAlertMessages{}
	m.SetAlertCallback(func(a *Alert) {
		sent.mu.Lock()
		sent.fired = append(sent.fired, *a)
		sent.mu.Unlock()
	})
	m.SetResolvedAlertCallback(func(r *ResolvedAlert) {
		sent.mu.Lock()
		sent.resolved = append(sent.resolved, *r.Alert)
		sent.mu.Unlock()
	})
	return m, sent
}

// drain waits for the callbacks already started before it reads what was sent.
func (r *dockerAlertMessages) drain(m *Manager) (fired, resolved []Alert) {
	m.callbackWG.Wait()
	return r.take()
}

func brokenDockerHost() models.DockerHost {
	started := time.Now()
	return models.DockerHost{
		ID: "vm", Hostname: "vm", DisplayName: "vm", Status: "online",
		Containers: []models.DockerContainer{
			{ID: "aaa", Name: "web", State: "running", Status: "Up 2 hours (unhealthy)", Health: "unhealthy", StartedAt: &started, UptimeSeconds: 7200},
			{ID: "bbb", Name: "worker", State: "exited", Status: "Exited (1) 2 minutes ago", ExitCode: 1, StartedAt: &started},
			{ID: "ccc", Name: "api", State: "restarting", Status: "Restarting (1) 2 seconds ago", ExitCode: 1, StartedAt: &started},
		},
	}
}

func healthyDockerHost() models.DockerHost {
	host := brokenDockerHost()
	for i := range host.Containers {
		c := &host.Containers[i]
		c.State, c.Status, c.Health, c.ExitCode, c.UptimeSeconds = "running", "Up 2 hours", "", 0, 7200
	}
	return host
}

func dockerHostWentOffline(t *testing.T) (*Manager, *dockerAlertMessages) {
	t.Helper()
	m, sent := newDockerMessageManager(t)
	for range 3 {
		m.CheckDockerHost(brokenDockerHost())
	}
	if fired, _ := sent.drain(m); len(fired) != 3 {
		t.Fatalf("alerts sent for the broken containers = %d, want 3: %+v", len(fired), fired)
	}
	offline := brokenDockerHost()
	offline.Status = "offline"
	for range 4 {
		m.HandleDockerHostOffline(offline)
	}
	return m, sent
}

func TestDockerHostOfflineKeepsContainerAlertsOpen(t *testing.T) {
	t.Parallel()
	offline := func(t *testing.T) (*Manager, *dockerAlertMessages) {
		m, sent := dockerHostWentOffline(t)
		fired, resolved := sent.drain(m)
		if len(fired) != 1 || fired[0].Type != "docker-host-offline" {
			t.Fatalf("alerts sent when the host went offline = %+v, want only the host's", fired)
		}
		if len(resolved) != 0 {
			t.Fatalf("a silent host sent %d recoveries for its containers: %+v", len(resolved), resolved)
		}
		if active := m.GetActiveAlerts(); len(active) != 4 {
			t.Fatalf("active alerts = %d, want the host's and its 3 containers'", len(active))
		}
		return m, sent
	}

	t.Run("still broken when it returns", func(t *testing.T) {
		t.Parallel()
		m, sent := offline(t)
		m.CheckDockerHost(brokenDockerHost())
		m.CheckDockerHost(brokenDockerHost())
		fired, resolved := sent.drain(m)
		if len(fired) != 0 {
			t.Fatalf("known problems were announced again: %+v", fired)
		}
		if len(resolved) != 1 || resolved[0].Type != "docker-host-offline" {
			t.Fatalf("recoveries = %+v, want only the host's", resolved)
		}
	})

	t.Run("recovered when it returns", func(t *testing.T) {
		t.Parallel()
		m, sent := offline(t)
		m.CheckDockerHost(healthyDockerHost())
		if _, resolved := sent.drain(m); len(resolved) != 4 {
			t.Fatalf("recoveries = %d, want the host's and its 3 containers': %+v", len(resolved), resolved)
		}
		if active := m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("alerts left open: %+v", active)
		}
	})

	t.Run("removed for good", func(t *testing.T) {
		t.Parallel()
		m, sent := offline(t)
		m.HandleDockerHostRemoved(brokenDockerHost())
		_, resolved := sent.drain(m)
		if len(resolved) != 4 {
			t.Fatalf("closes = %d, want 4 so that every incident closes: %+v", len(resolved), resolved)
		}
		for _, alert := range resolved {
			if alert.Resolution.Summary() == "" {
				t.Errorf("%s of a removed host closed as a recovery", alert.Type)
			}
		}
		if active := m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("alerts left open: %+v", active)
		}
	})
}

// A crash-looping container is "running" for a moment on every turn. A report
// that catches it there is not a recovery.
func TestCrashLoopingContainerAlertStaysOpen(t *testing.T) {
	t.Parallel()
	m, sent := newDockerMessageManager(t)
	started := time.Now()
	report := func(state string, restarts int, uptime int64) {
		m.CheckDockerHost(models.DockerHost{ID: "vm", Hostname: "vm", DisplayName: "vm", Containers: []models.DockerContainer{{
			ID: "ccc", Name: "api", State: state, Status: state, RestartCount: restarts, UptimeSeconds: uptime, StartedAt: &started,
		}}})
	}
	report("restarting", 1, 0)
	report("restarting", 2, 0)
	if fired, _ := sent.drain(m); len(fired) != 1 || fired[0].Type != "docker-container-state" {
		t.Fatalf("sent = %+v, want one state alert", fired)
	}
	report("running", 3, 2)
	report("restarting", 3, 0)
	report("running", 4, 20)
	report("restarting", 4, 0)
	fired, resolved := sent.drain(m)
	if len(resolved) != 0 {
		t.Fatalf("a crash loop was sent as resolved %d times: %+v", len(resolved), resolved)
	}
	if len(fired) != 0 {
		t.Fatalf("the same crash loop was announced again: %+v", fired)
	}

	// It stays up.
	report("running", 5, 301)
	if _, resolved := sent.drain(m); len(resolved) != 1 || resolved[0].Type != "docker-container-state" {
		t.Fatalf("recoveries = %+v, want the state alert's", resolved)
	}
}

// Someone who fixes the container restarts it by hand, which sets Docker's
// restart count back to 0. That recovery is not delayed.
func TestContainerRestartedByHandRecoversAtOnce(t *testing.T) {
	t.Parallel()
	m, sent := newDockerMessageManager(t)
	started := time.Now()
	host := brokenDockerHost()
	host.Containers = host.Containers[2:]
	host.Containers[0].RestartCount = 6
	m.CheckDockerHost(host)
	m.CheckDockerHost(host)
	sent.drain(m)
	c := &host.Containers[0]
	c.State, c.RestartCount, c.UptimeSeconds, c.StartedAt = "running", 0, 3, &started
	m.CheckDockerHost(host)
	if _, resolved := sent.drain(m); len(resolved) != 1 {
		t.Fatalf("recoveries = %+v, want 1", resolved)
	}
}

// Docker waits up to a minute between restarts, so a long loop slows to about
// the alert's own limit. The alert closes once a whole window passes without a
// restart, not when one count dips to the limit.
func TestRestartLoopAlertClosesAfterAWindowWithoutRestarts(t *testing.T) {
	t.Parallel()
	started := time.Now()
	report := func(m *Manager, restarts int) {
		m.CheckDockerHost(models.DockerHost{ID: "vm", Hostname: "vm", DisplayName: "vm", Containers: []models.DockerContainer{{
			ID: "ccc", Name: "api", State: "running", Status: "Up", RestartCount: restarts, UptimeSeconds: 5, StartedAt: &started,
		}}})
	}
	age := func(m *Manager, by time.Duration) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, record := range m.dockerRestartTracking {
			record.trackedSince = record.trackedSince.Add(-by)
			for i := range record.increases {
				record.increases[i].at = record.increases[i].at.Add(-by)
			}
		}
	}
	looping := func(t *testing.T) (*Manager, *dockerAlertMessages) {
		m, sent := newDockerMessageManager(t)
		report(m, 0)
		report(m, 4)
		if fired, _ := sent.drain(m); len(fired) != 1 || fired[0].Type != "docker-container-restart-loop" {
			t.Fatalf("sent = %+v, want one restart loop alert", fired)
		}
		return m, sent
	}

	t.Run("a slower loop is still a loop", func(t *testing.T) {
		t.Parallel()
		m, sent := looping(t)
		age(m, 4*time.Minute)
		report(m, 6)
		age(m, 2*time.Minute)
		report(m, 7) // 3 restarts in the window: at the limit, not over it
		if fired, resolved := sent.drain(m); len(resolved) != 0 || len(fired) != 0 {
			t.Fatalf("a rising restart count sent fired=%+v resolved=%+v", fired, resolved)
		}
		age(m, 6*time.Minute)
		report(m, 7)
		if _, resolved := sent.drain(m); len(resolved) != 1 {
			t.Fatalf("recoveries after a quiet window = %+v, want 1", resolved)
		}
	})

	t.Run("lost tracking is not a quiet window", func(t *testing.T) {
		t.Parallel()
		m, sent := looping(t)
		m.mu.Lock()
		m.dockerRestartTracking = make(map[string]*dockerRestartRecord) // as after a Pulse restart
		m.mu.Unlock()
		report(m, 6)
		report(m, 6)
		report(m, 7)
		if _, resolved := sent.drain(m); len(resolved) != 0 {
			t.Fatalf("a restarted Pulse sent %+v while the count was rising", resolved)
		}
	})

	t.Run("restarts during the host's silence are not one burst", func(t *testing.T) {
		t.Parallel()
		m, sent := newDockerMessageManager(t)
		report(m, 0)
		report(m, 1)
		for range 3 {
			m.HandleDockerHostOffline(models.DockerHost{ID: "vm", Hostname: "vm", DisplayName: "vm"})
		}
		sent.drain(m)
		report(m, 9)
		report(m, 9)
		if fired, _ := sent.drain(m); len(fired) != 0 {
			t.Fatalf("sent = %+v for restarts nobody timed", fired)
		}
	})
}
