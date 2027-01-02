package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A container hovering at the warning level used to send an alert and a
// recovery on every crossing, because the recovery point 5 points lower was
// never applied.
func TestContainerHoveringAtItsMemoryLimitWarningSendsOneAlert(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		resourceGapConfigure(m, func(config *AlertConfig) {
			config.DockerDefaults.Memory = HysteresisThreshold{}
			config.DockerDefaults.MemoryWarnPct, config.DockerDefaults.MemoryCriticalPct = 90, 95
		})
		report := func(percent int64) {
			m.CheckDockerHost(resourceGapDockerHost("h", models.DockerContainer{ID: "c", Name: "db", State: "running", MemoryUsage: percent, MemoryLimit: 100}))
		}
		const alert = "docker-container-memory-limit warning docker:h/c"
		for range 3 {
			report(91)
			time.Sleep(7 * time.Minute)
			report(89)
			time.Sleep(7 * time.Minute)
		}
		// It then stays just below the warning for longer than the cleanup of
		// alerts nothing checks allows.
		resourceGapDayPasses(m)
		report(86)
		m.cleanupStaleMaps()
		fired, resolved := inbox.take()
		expectResourceGap(t, "sent", fired, alert)
		expectResourceGap(t, "resolved above the recovery point", resolved)

		report(85)
		_, resolved = inbox.take()
		expectResourceGap(t, "resolved at the recovery point", resolved, alert)
	})
}
