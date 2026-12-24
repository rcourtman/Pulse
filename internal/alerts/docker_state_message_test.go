package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestDockerContainerStateAlertWording(t *testing.T) {
	oom := true
	started := time.Now().Add(-time.Minute)
	tests := []struct {
		name      string
		container models.DockerContainer
		message   string
		summary   string
	}{
		{
			name:      "exited",
			container: models.DockerContainer{State: "exited", Status: "Exited (137) 4 minutes ago", ExitCode: 137},
			message:   "Docker container 'app' exited with code 137",
			summary:   "Exited with code 137",
		},
		{
			name:      "paused",
			container: models.DockerContainer{State: "paused", Status: "Up 4 minutes (Paused)"},
			message:   "Docker container 'app' is paused",
			summary:   "Paused",
		},
		{
			name:      "restarting",
			container: models.DockerContainer{State: "restarting", Status: "Restarting (3) 1 second ago", ExitCode: 3, StartedAt: &started},
			message:   "Docker container 'app' is restarting after exiting with code 3",
			summary:   "Restarting after exiting with code 3",
		},
		{
			name:      "restarting after an OOM kill",
			container: models.DockerContainer{State: "restarting", Status: "Restarting (137) 1 second ago", ExitCode: 137, OOMKilled: &oom},
			message:   "Docker container 'app' is restarting after running out of memory",
			summary:   "Restarting after running out of memory",
		},
		{
			name:      "created",
			container: models.DockerContainer{State: "created", Status: "Created"},
			message:   "Docker container 'app' was created but has not started",
			summary:   "Created but has not started",
		},
		{
			name:      "state changed while the agent read it",
			container: models.DockerContainer{State: "restarting", ExitCode: 3, StartedAt: &started},
			message:   "Docker container 'app' is restarting after exiting with code 3",
			summary:   "Restarting after exiting with code 3",
		},
		{
			name:      "details could not be read",
			container: models.DockerContainer{State: "restarting", Status: "Restarting (137) 5 seconds ago"},
			message:   "Docker container 'app' is restarting",
			summary:   "Restarting",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManager(t)
			tt.container.ID, tt.container.Name = "app", "app"
			host := models.DockerHost{ID: "host", DisplayName: "docker", Hostname: "docker", Containers: []models.DockerContainer{tt.container}}
			m.CheckDockerHost(host)
			m.CheckDockerHost(host)
			for _, alert := range m.GetActiveAlerts() {
				if alert.Type != "docker-container-state" {
					continue
				}
				if alert.Message != tt.message || alert.Summary != tt.summary {
					t.Fatalf("got %q / %q, want %q / %q", alert.Message, alert.Summary, tt.message, tt.summary)
				}
				return
			}
			t.Fatal("expected a container state alert")
		})
	}
}
