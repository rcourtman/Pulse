package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/stretchr/testify/require"
)

// Guest history is written under the guest's source ID, and two clusters can
// both have a VM 100.
func TestPerformanceSummaryIncludesGuests(t *testing.T) {
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online"}},
		VMs: []models.VM{
			{ID: "pve1:node1:100", VMID: 100, Name: "db", Node: "node1", Instance: "pve1", Type: "qemu", Status: "running"},
			{ID: "pve2:node2:100", VMID: 100, Name: "mail", Node: "node2", Instance: "pve2", Type: "qemu", Status: "running"},
		},
		Containers: []models.Container{{ID: "pve1:node1:200", VMID: 200, Name: "web", Node: "node1", Instance: "pve1", Type: "lxc", Status: "running"}},
	})
	summaries := func(t *testing.T, history *MetricsHistoryToolAdapter, period string) map[string]ResourceMetricsSummary {
		exec := NewPulseToolExecutor(ExecutorConfig{MetricsHistory: history, UnifiedResourceProvider: adapter, ReadState: adapter})
		result, err := exec.ExecuteTool(context.Background(), "pulse_metrics", map[string]interface{}{"type": "performance", "period": period})
		require.NoError(t, err)
		require.False(t, result.IsError, result.Content[0].Text)
		var response MetricsResponse
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
		byName := map[string]ResourceMetricsSummary{}
		for _, summary := range response.Summary {
			byName[summary.ResourceName] = summary
		}
		return byName
	}

	t.Run("in memory", func(t *testing.T) {
		now := time.Now()
		cpu := func(value float64) map[string][]RawMetricPoint {
			return map[string][]RawMetricPoint{"cpu": {{Value: value, Timestamp: now}}}
		}
		got := summaries(t, NewMetricsHistoryToolAdapter(&fakeMetricsSource{
			guest: map[string]map[string][]RawMetricPoint{"pve1:node1:100": cpu(80), "pve2:node2:100": cpu(20), "pve1:node1:200": cpu(5)},
			node:  map[string]map[string][]RawMetricPoint{"pve1-node1": cpu(40)},
		}, adapter), "24h")
		require.Len(t, got, 4)
		require.Equal(t, 80.0, got["db"].MaxCPU)
		require.Equal(t, 20.0, got["mail"].MaxCPU)
	})

	t.Run("retained", func(t *testing.T) {
		cfg := metrics.DefaultConfig(t.TempDir())
		cfg.RetentionRaw = 8 * 24 * time.Hour
		store, err := metrics.NewStore(cfg)
		require.NoError(t, err)
		defer store.Close()
		// The peak shares a five-minute span with a low reading.
		at := time.Now().Add(-5 * 24 * time.Hour).Truncate(time.Hour)
		for family, id := range map[string]string{"node": "pve1-node1", "vm": "pve1:node1:100", "container": "pve1:node1:200"} {
			store.Write(family, id, "cpu", 10, at)
			store.Write(family, id, "cpu", 90, at.Add(10*time.Second))
			store.Write(family, id, "memory", 62, at)
		}
		store.Flush()
		got := summaries(t, NewMetricsHistoryToolAdapter(&fakeMetricsSource{}, adapter, store), "7d")
		require.Len(t, got, 3)
		for _, name := range []string{"node1", "db", "web"} {
			require.Equal(t, 90.0, got[name].MaxCPU, name)
			require.Equal(t, 50.0, got[name].AvgCPU, name)
			require.Equal(t, 62.0, got[name].AvgMemory, name)
		}
	})
}
