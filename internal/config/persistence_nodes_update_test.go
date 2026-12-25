package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

// Settings and polls can hold separate stores for one directory. Changes made
// through either must all survive.
func TestUpdateNodesConfigKeepsEveryConcurrentChange(t *testing.T) {
	dir := t.TempDir()
	const n = 12
	instances := make([]config.PVEInstance, n)
	for i := range instances {
		instances[i] = config.PVEInstance{Name: fmt.Sprintf("pve%d", i), Host: fmt.Sprintf("https://192.0.2.%d:8006", i+1), MonitorBackups: true}
	}
	require.NoError(t, config.NewConfigPersistence(dir).SaveNodesConfig(instances, nil, nil))

	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = config.NewConfigPersistence(dir).UpdateNodesConfig(func(saved *config.NodesConfig) bool {
				saved.PVEInstances[i].TokenValue = fmt.Sprintf("token%d", i)
				return true
			})
		}()
	}
	wg.Wait()

	saved, err := config.NewConfigPersistence(dir).LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, saved.PVEInstances, n)
	for i := range n {
		require.NoError(t, errs[i])
		require.Equal(t, fmt.Sprintf("token%d", i), saved.PVEInstances[i].TokenValue)
	}
}

func TestUpdateNodesConfigWritesOnlyAChange(t *testing.T) {
	dir := t.TempDir()
	cp := config.NewConfigPersistence(dir)
	unchanged := func(*config.NodesConfig) bool { return false }

	require.NoError(t, cp.UpdateNodesConfig(unchanged))
	file := filepath.Join(dir, "nodes.enc")
	_, err := os.Stat(file)
	require.True(t, os.IsNotExist(err), "an unchanged empty list was written")

	require.NoError(t, cp.SaveNodesConfig([]config.PVEInstance{{Name: "pve", Host: "https://192.0.2.1:8006", MonitorBackups: true}}, nil, nil))
	before, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, cp.UpdateNodesConfig(unchanged))
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, before, after)

	require.Error(t, cp.UpdateNodesConfig(func(saved *config.NodesConfig) bool {
		saved.PVEInstances = nil
		return true
	}), "an update may not empty the saved list")
}
