package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// Saving alert settings happens without anyone asking: the alert identity
// migration does it right after a start.
func TestDamagedAlertConfigSurvivesNextSave(t *testing.T) {
	cp := NewConfigPersistence(t.TempDir())
	damaged := []byte(`{"enabled":true,"overrides":{"lab:pve1:100":{"cpu":`)
	require.NoError(t, os.WriteFile(cp.alertFile, damaged, 0o600))
	_, err := cp.LoadAlertConfig()
	require.Error(t, err)

	require.NoError(t, cp.SaveAlertConfig(alerts.DefaultAlertConfig()))
	require.Equal(t, [][]byte{damaged}, readPreservedCopies(t, cp.alertFile))
	_, err = cp.LoadAlertConfig()
	require.NoError(t, err)

	// Ordinary saves leave no copies.
	require.NoError(t, cp.SaveAlertConfig(alerts.DefaultAlertConfig()))
	require.Len(t, readPreservedCopies(t, cp.alertFile), 1)
}

func TestUnreadableAlertConfigIsNotReplaced(t *testing.T) {
	cp := NewConfigPersistence(t.TempDir())
	require.NoError(t, cp.SaveAlertConfig(alerts.DefaultAlertConfig()))
	before, err := os.ReadFile(cp.alertFile)
	require.NoError(t, err)

	cp.SetFileSystem(&unreadableFS{broken: true})
	changed := alerts.DefaultAlertConfig()
	changed.Enabled = false
	require.Error(t, cp.SaveAlertConfig(changed))
	after, err := os.ReadFile(cp.alertFile)
	require.NoError(t, err)
	require.Equal(t, before, after)
}
