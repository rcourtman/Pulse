package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

func TestStateSummaryInputsLiveAndCached(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() { mustSetMockEnabled(t, previous) })

	lastUpdate := time.Date(2026, 5, 24, 10, 11, 12, 0, time.UTC)
	state := models.NewState()
	state.LastUpdate = lastUpdate
	state.ActiveAlerts = []models.Alert{{ID: "cached", Metadata: map[string]any{"source": "cached"}}}
	m := &Monitor{}

	active, fresh := m.StateSummaryInputs()
	require.Nil(t, active)
	require.True(t, fresh.IsZero())

	m.state = state
	active, fresh = m.StateSummaryInputs()
	require.Equal(t, m.GetState().ActiveAlerts, active)
	require.Equal(t, lastUpdate, fresh)
	active[0].Metadata["source"] = "changed-by-reader"
	require.Equal(t, "cached", m.GetState().ActiveAlerts[0].Metadata["source"])

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	m.alertManager = manager
	const kind = "summary-fixture-live"
	require.True(t, manager.RaiseSystemAlert(alerts.SystemAlertInput{
		Type: kind, Level: alerts.AlertLevelWarning, Message: "Live condition between state projections",
	}))
	active, fresh = m.StateSummaryInputs()
	require.Len(t, active, 1)
	require.Equal(t, alerts.SystemAlertID(kind), active[0].ID)
	require.Equal(t, m.GetState().ActiveAlerts, active)
	require.Equal(t, lastUpdate, fresh)

	require.True(t, manager.ClearSystemAlert(kind))
	active, fresh = m.StateSummaryInputs()
	require.Empty(t, active, "a resolved live alert must not reappear from the cache")
	require.Equal(t, lastUpdate, fresh)
}

func TestStateSummaryInputsUseDemoState(t *testing.T) {
	withCompactMockEnabledForTest(t, compactMockFixtureConfig())
	mock.UpdateAlertSnapshots([]alerts.Alert{{ID: "demo", Type: "cpu", Level: alerts.AlertLevelWarning}}, nil)
	m := &Monitor{state: models.NewState()}
	m.state.ActiveAlerts = []models.Alert{{ID: "not-demo"}}

	active, fresh := m.StateSummaryInputs()
	full := m.GetState()
	require.Len(t, active, 1)
	require.Equal(t, "demo", active[0].ID)
	require.Equal(t, full.ActiveAlerts, active)
	require.False(t, fresh.IsZero())
	require.Equal(t, full.LastUpdate, fresh)
}
