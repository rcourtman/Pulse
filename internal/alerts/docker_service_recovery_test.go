package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func checkSwarmService(t *testing.T, m *Manager, service models.DockerService) []string {
	t.Helper()
	service.ID, service.Name = "web", "web"
	m.CheckDockerHost(models.DockerHost{ID: "swarm", DisplayName: "Swarm", Hostname: "swarm", Services: []models.DockerService{service}})
	var messages []string
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == "docker-service-health" {
			messages = append(messages, alert.Message)
		}
	}
	return messages
}

func TestSwarmServiceMissingTasksAlertClosesWhileUpdateIsPaused(t *testing.T) {
	m := newTestManager(t)
	m.config.DockerDefaults.ServiceWarnGapPct, m.config.DockerDefaults.ServiceCritGapPct = 10, 50
	paused := &models.DockerServiceUpdate{State: "paused"}
	open := checkSwarmService(t, m, models.DockerService{DesiredTasks: 3, RunningTasks: 1, UpdateStatus: paused})
	if len(open) != 1 || open[0] != "Docker service 'web' is running 1 of 3 desired tasks" {
		t.Fatalf("alerts = %q", open)
	}
	open = checkSwarmService(t, m, models.DockerService{DesiredTasks: 3, RunningTasks: 3, UpdateStatus: paused})
	if len(open) != 1 || open[0] != "Docker service 'web' update paused" {
		t.Fatalf("alerts after recovery = %q", open)
	}
	open = checkSwarmService(t, m, models.DockerService{DesiredTasks: 3, RunningTasks: 1, UpdateStatus: &models.DockerServiceUpdate{State: "completed"}})
	if len(open) != 1 || open[0] != "Docker service 'web' is running 1 of 3 desired tasks" {
		t.Fatalf("alerts after the update finished = %q", open)
	}
	if open = checkSwarmService(t, m, models.DockerService{DesiredTasks: 3, RunningTasks: 3}); len(open) != 0 {
		t.Fatalf("alerts when healthy = %q", open)
	}
}

func TestFinishedSwarmJobDoesNotAlert(t *testing.T) {
	m := newTestManager(t)
	m.config.DockerDefaults.ServiceWarnGapPct, m.config.DockerDefaults.ServiceCritGapPct = 10, 50
	for _, mode := range []string{"replicated-job", "global-job"} {
		if open := checkSwarmService(t, m, models.DockerService{Mode: mode, DesiredTasks: 3, CompletedTasks: 3}); len(open) != 0 {
			t.Fatalf("finished %s = %q", mode, open)
		}
	}
	open := checkSwarmService(t, m, models.DockerService{Mode: "replicated-job", DesiredTasks: 3, CompletedTasks: 1})
	if len(open) != 1 || open[0] != "Docker job 'web' has 1 of 3 tasks running or finished" {
		t.Fatalf("job short of tasks = %q", open)
	}
}
