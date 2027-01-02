package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/stretchr/testify/require"
)

// v5 accepted a data folder that is a link to another disk. Its settings must
// load after the upgrade, and the stores need a path they agree to write to.
func TestLoadUsesExistingDataThroughLinkedDataDir(t *testing.T) {
	target := t.TempDir()
	require.NoError(t, NewConfigPersistence(target).SaveNodesConfig(
		[]PVEInstance{{Name: "pve", Host: "https://pve.example:8006", User: "root@pam", Password: "synthetic"}}, nil, nil))
	link := filepath.Join(t.TempDir(), "pulse")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported on this platform: %v", err)
	}
	t.Setenv("PULSE_DATA_DIR", link)

	cfg, err := Load()
	require.NoError(t, err)
	require.Len(t, cfg.PVEInstances, 1)
	require.Equal(t, "pve", cfg.PVEInstances[0].Name)
	store, err := metrics.NewStore(metrics.DefaultConfig(cfg.DataPath))
	require.NoError(t, err)
	require.NoError(t, store.Close())
}
