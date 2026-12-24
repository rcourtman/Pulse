package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Docker resets a container's restart count when it is started by hand or by a
// Docker restart. A crash loop after that must alert like any other.
func TestDockerRestartLoopAlertsAfterRestartCountReset(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	host := models.DockerHost{ID: "host-1", DisplayName: "nas", Hostname: "nas"}
	report := func(restarts int) {
		host.Containers = []models.DockerContainer{{
			ID: "c1", Name: "web", State: "running", Status: "Up 2 seconds", RestartCount: restarts,
		}}
		m.CheckDockerHost(host)
	}
	const alertID = "docker-container-restart-loop-docker:host-1/c1"

	report(40)
	report(0) // docker restart web
	if _, active := testLookupActiveAlert(t, m, alertID); active {
		t.Fatal("a manual restart alone raised a restart loop alert")
	}
	report(2)
	report(5)
	if _, active := testLookupActiveAlert(t, m, alertID); !active {
		t.Fatal("five restarts within the window after a count reset raised no restart loop alert")
	}
}
