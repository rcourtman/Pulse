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
