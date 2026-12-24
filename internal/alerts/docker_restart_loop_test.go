package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func reportRestartCounts(m *Manager, container models.DockerContainer, counts ...int) *Alert {
	host := models.DockerHost{ID: "loop-host", DisplayName: "docker", Hostname: "docker"}
	for _, count := range counts {
		container.RestartCount = count
		host.Containers = []models.DockerContainer{container}
		m.CheckDockerHost(host)
	}
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == "docker-container-restart-loop" {
			return &alert
		}
	}
	return nil
}

func TestDockerRestartLoopAfterCountReset(t *testing.T) {
	started := time.Now()
	running := models.DockerContainer{ID: "app", Name: "app", State: "running", Status: "Up 1 second", StartedAt: &started}

	t.Run("loop after a manual restart alerts below the old count", func(t *testing.T) {
		if alert := reportRestartCounts(newTestManager(t), running, 40, 0, 2, 5); alert == nil {
			t.Fatal("a container that restarted 5 times after a manual restart raised no restart loop alert")
		}
	})

	t.Run("a manual restart is not a loop", func(t *testing.T) {
		if alert := reportRestartCounts(newTestManager(t), running, 40, 0, 0); alert != nil {
			t.Fatalf("unexpected alert: %s", alert.Message)
		}
	})

	t.Run("a report without an inspected count is not a reset", func(t *testing.T) {
		m := newTestManager(t)
		if alert := reportRestartCounts(m, running, 40); alert != nil {
			t.Fatalf("unexpected alert: %s", alert.Message)
		}
		reportRestartCounts(m, models.DockerContainer{ID: "app", Name: "app", State: "restarting", Status: "Restarting"}, 0)
		if alert := reportRestartCounts(m, running, 40); alert != nil {
			t.Fatalf("unexpected alert: %s", alert.Message)
		}
	})
}
