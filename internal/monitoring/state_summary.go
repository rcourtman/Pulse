package monitoring

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// StateSummaryInputs returns the same alert and freshness inputs as GetState
// without copying the live inventory. The summary gets resources separately
// from the canonical registry.
func (m *Monitor) StateSummaryInputs() ([]models.Alert, time.Time) {
	if m == nil {
		return nil, time.Time{}
	}
	if mock.IsMockEnabled() {
		// Keep the demo fixture and its lazy alert initialization.
		snapshot := m.GetState()
		return snapshot.ActiveAlerts, snapshot.LastUpdate
	}

	m.mu.RLock()
	state := m.state
	m.mu.RUnlock()
	if state == nil {
		return nil, time.Time{}
	}
	if m.alertManager == nil {
		return state.GetActiveAlertsAndLastUpdate()
	}
	lastUpdate := state.GetLastUpdate()
	// As in GetState, live alerts can lead the last state projection.
	return m.activeAlertsSnapshot(), lastUpdate
}
