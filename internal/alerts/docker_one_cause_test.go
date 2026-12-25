package alerts

import (
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func oneCauseManager(t *testing.T) *Manager {
	t.Helper()
	m := unreadSectionManager(t)
	m.mu.Lock()
	m.config.DockerDefaults.Memory = HysteresisThreshold{Trigger: 85, Clear: 80}
	m.config.DockerDefaults.MemoryWarnPct = 90
	m.config.DockerDefaults.MemoryCriticalPct = 95
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"memory": 0}}
	m.mu.Unlock()
	return m
}

func containerAtMemory(percent float64) models.DockerHost {
	return recreatedTestHost(models.DockerContainer{
		ID: "c", Name: "web", State: "running", MemoryPercent: percent, MemoryUsage: int64(percent * 10), MemoryLimit: 1000,
	})
}

func openAlertTypes(m *Manager) []string {
	var types []string
	for _, alert := range m.GetActiveAlerts() {
		types = append(types, alert.Type)
	}
	slices.Sort(types)
	return types
}

func TestContainerMemoryNearItsLimitRaisesOneAlert(t *testing.T) {
	const memory, limit = "memory", "docker-container-memory-limit"
	expect := func(t *testing.T, m *Manager, when string, want ...string) {
		t.Helper()
		if got := openAlertTypes(m); !slices.Equal(got, want) {
			t.Fatalf("%s: open alerts = %v, want %v", when, got, want)
		}
	}

	t.Run("memory alert first", func(t *testing.T) {
		m := oneCauseManager(t)
		m.CheckDockerHost(containerAtMemory(92))
		m.CheckDockerHost(containerAtMemory(97))
		expect(t, m, "at 97%", memory)
		if alert := unreadSectionAlert(t, m, memory); alert.Level != AlertLevelCritical {
			t.Fatalf("level = %s at 97%%, want critical", alert.Level)
		}
		m.CheckDockerHost(containerAtMemory(40))
		expect(t, m, "at 40%")
	})

	t.Run("limit alert first", func(t *testing.T) {
		m := oneCauseManager(t)
		m.mu.Lock()
		m.config.MetricTimeThresholds["all"]["memory"] = 300
		m.mu.Unlock()
		m.CheckDockerHost(containerAtMemory(92))
		expect(t, m, "while the memory alert waits", limit)
		m.mu.Lock()
		m.config.MetricTimeThresholds["all"]["memory"] = 0
		m.mu.Unlock()
		m.CheckDockerHost(containerAtMemory(93))
		expect(t, m, "after the wait", limit)
		m.CheckDockerHost(containerAtMemory(40))
		expect(t, m, "at 40%")
	})

	t.Run("memory alerts off", func(t *testing.T) {
		m := oneCauseManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.Memory = HysteresisThreshold{}
		m.mu.Unlock()
		m.CheckDockerHost(containerAtMemory(92))
		expect(t, m, "at 92%", limit)
	})

	t.Run("limit is the more severe one", func(t *testing.T) {
		m := oneCauseManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.Memory = HysteresisThreshold{Trigger: 89, Clear: 80}
		m.mu.Unlock()
		m.CheckDockerHost(containerAtMemory(92))
		expect(t, m, "at 92%", memory)
		m.CheckDockerHost(containerAtMemory(96))
		expect(t, m, "at 96%", limit, memory)
	})
}

func TestContainerKilledForMemoryRaisesOneAlert(t *testing.T) {
	m := oneCauseManager(t)
	killed := true
	host := recreatedTestHost(models.DockerContainer{ID: "c", Name: "web", State: "exited", ExitCode: 137, OOMKilled: &killed})
	for range 3 {
		m.CheckDockerHost(host)
	}
	if got := openAlertTypes(m); !slices.Equal(got, []string{"docker-container-oom-kill"}) {
		t.Fatalf("open alerts = %v, want only the memory kill", got)
	}
}

func TestStoppedContainerIsNotReportedAsRecovered(t *testing.T) {
	m := oneCauseManager(t)
	host := containerAtMemory(92)
	host.Containers[0].Health = "unhealthy"
	m.CheckDockerHost(host)
	if got := openAlertTypes(m); len(got) != 2 {
		t.Fatalf("setup alerts = %v", got)
	}
	host.Containers[0].State, host.Containers[0].ExitCode = "exited", 1
	m.CheckDockerHost(host)
	m.CheckDockerHost(host)
	if got := openAlertTypes(m); !slices.Equal(got, []string{"docker-container-state"}) {
		t.Fatalf("open alerts = %v, want only the stop", got)
	}
	closed := m.GetRecentlyResolved()
	if len(closed) != 2 {
		t.Fatalf("closed = %+v", closed)
	}
	for _, alert := range closed {
		if alert.Resolution == nil || alert.Resolution.Reason != string(AlertResolutionContainerStopped) {
			t.Fatalf("%s closed as %+v, want %s", alert.Type, alert.Resolution, AlertResolutionContainerStopped)
		}
	}
}
