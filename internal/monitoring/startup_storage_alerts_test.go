package monitoring

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func activeSystemAlert(m *Monitor, kind string) string {
	for _, alert := range m.alertManager.GetActiveAlerts() {
		if alert.ID == alerts.SystemAlertID(kind) {
			return alert.Message
		}
	}
	return ""
}

func startedMonitor(t *testing.T, dir string) *Monitor {
	t.Helper()
	m, err := New(&config.Config{DataPath: dir, ConfigPath: dir})
	require.NoError(t, err)
	t.Cleanup(m.Stop)
	return m
}

// Alerts are not sent after the saved settings were lost. Only the log said so.
func TestDamagedAlertSettingsAreShown(t *testing.T) {
	for name, damaged := range map[string]string{"cut": `{"enabled":true,`, "empty": ""} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(damaged), 0o600))
			m := startedMonitor(t, dir)
			m.evaluateAlertSettings()
			require.Contains(t, activeSystemAlert(m, alerts.AlertSettingsAlertType), "alerts are not sent")

			// Pulse saves the defaults by itself. That is no reason to go quiet.
			settings := m.alertManager.GetConfig()
			require.NoError(t, m.configPersist.SaveAlertConfig(settings))
			m.Stop()
			m = startedMonitor(t, dir)
			require.NoError(t, m.alertConfigErr)
			m.evaluateAlertSettings()
			require.NotEmpty(t, activeSystemAlert(m, alerts.AlertSettingsAlertType))

			settings.ActivationState = alerts.ActivationActive
			m.alertManager.UpdateConfig(settings)
			m.evaluateAlertSettings()
			require.Empty(t, activeSystemAlert(m, alerts.AlertSettingsAlertType))
		})
	}
}

func TestNewInstallHasNoStorageAlerts(t *testing.T) {
	m := startedMonitor(t, t.TempDir())
	m.evaluateAlertSettings()
	m.evaluateMetricsPersistence(time.Now())
	require.Empty(t, activeSystemAlert(m, alerts.AlertSettingsAlertType))
	require.Empty(t, activeSystemAlert(m, alerts.MetricsPersistenceAlertType))
}

// Charts looked normal while nothing was being saved.
func TestUnavailableMetricsHistoryIsShown(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metrics.db"), []byte("this is not a database, whatever its name"), 0o600))
	m := startedMonitor(t, dir)
	require.Nil(t, m.GetMetricsStore())
	m.evaluateMetricsPersistence(time.Now())
	require.Contains(t, activeSystemAlert(m, alerts.MetricsPersistenceAlertType), "metrics.db")
}
