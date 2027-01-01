package alerts

import (
	"fmt"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// The alert is already visible when the analysis callback gets its copy, so
// someone can be acknowledging it at that moment. The race detector reports
// any read of the live alert outside the manager lock.
func TestDockerHostOfflineCallbackCopyDoesNotRaceWithAcknowledge(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.SetAlertForAICallback(func(*Alert) {})

	const hosts = 30
	ids := make([]string, hosts)
	for i := range ids {
		ids[i] = fmt.Sprintf("docker%d", i)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			for _, id := range ids {
				select {
				case <-stop:
					return
				default:
				}
				alertID := canonicalConnectivityStateID(DockerHostResourceID(id))
				if m.AcknowledgeAlert(alertID, "admin") == nil {
					_ = m.UnacknowledgeAlert(alertID)
				}
			}
		}
	}()
	for _, id := range ids {
		for range 3 { // The third missed report raises the alert.
			m.HandleDockerHostOffline(models.DockerHost{ID: id, DisplayName: id})
		}
	}
	close(stop)
	<-stopped
	for _, id := range ids {
		if !testHasActiveAlert(t, m, canonicalConnectivityStateID(DockerHostResourceID(id))) {
			t.Fatalf("host %s raised no offline alert", id)
		}
	}
}
