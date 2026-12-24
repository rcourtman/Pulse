package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// New installs remind hourly. An install that already saved an alert config
// keeps the five minutes it has been running with, even if that was never
// written down. Delivery can only be turned on by saving one.
func TestUpgradeKeepsTheReminderInterval(t *testing.T) {
	for name, test := range map[string]struct {
		saved string
		want  int
	}{
		"new install":             {want: 60},
		"no schedule saved":       {`{"enabled":true,"activationState":"active"}`, 5},
		"no cooldown saved":       {`{"enabled":true,"activationState":"active","schedule":{"maxAlertsHour":3}}`, 5},
		"empty file":              {`{}`, 5},
		"default saved":           {`{"enabled":true,"schedule":{"cooldown":5}}`, 5},
		"cooldown turned off":     {`{"enabled":true,"schedule":{"cooldown":0}}`, 0},
		"already chose two hours": {`{"enabled":true,"schedule":{"cooldown":120}}`, 120},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			persistence := NewConfigPersistence(dir)
			if test.saved != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(test.saved), 0o600))
			}
			loaded, err := persistence.LoadAlertConfig()
			require.NoError(t, err)
			require.Equal(t, test.want, loaded.Schedule.Cooldown)
			if test.saved == "" {
				require.NotEqual(t, "active", string(loaded.ActivationState))
			}
		})
	}
}
