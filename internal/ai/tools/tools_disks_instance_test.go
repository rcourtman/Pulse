package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/require"
)

func runListTool(t *testing.T, exec *PulseToolExecutor, tool string, args map[string]interface{}, response any) {
	t.Helper()
	result, err := exec.ExecuteTool(context.Background(), tool, args)
	require.NoError(t, err)
	require.False(t, result.IsError, result.Content[0].Text)
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), response), result.Content[0].Text)
}

func TestPulseMetricsDisksFiltersByProxmoxInstance(t *testing.T) {
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(models.StateSnapshot{PhysicalDisks: []models.PhysicalDisk{
		{ID: "pve1-node1-/dev/sda", Instance: "pve1", Node: "node1", DevPath: "/dev/sda", Model: "A", Serial: "S1", Health: "FAILED"},
		{ID: "pve1-node1-/dev/sdb", Instance: "pve1", Node: "node1", DevPath: "/dev/sdb", Model: "B", Serial: "S2", Health: "PASSED"},
		{ID: "pve2-node2-/dev/sda", Instance: "pve2", Node: "node2", DevPath: "/dev/sda", Model: "C", Serial: "S3", Health: "PASSED"},
	}})
	exec := NewPulseToolExecutor(ExecutorConfig{UnifiedResourceProvider: adapter})

	var response PhysicalDisksResponse
	runListTool(t, exec, "pulse_metrics", map[string]interface{}{"type": "disks", "instance": "PVE1"}, &response)
	require.Len(t, response.Disks, 2)
	require.Equal(t, 2, response.Filtered)

	seen := map[string]bool{}
	for offset := 0; offset < 3; offset++ {
		var page PhysicalDisksResponse
		runListTool(t, exec, "pulse_metrics", map[string]interface{}{"type": "disks", "limit": 1, "offset": offset}, &page)
		require.Len(t, page.Disks, 1)
		seen[page.Disks[0].Model] = true
	}
	require.Len(t, seen, 3)
}
