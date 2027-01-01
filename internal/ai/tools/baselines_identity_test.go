package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/require"
)

type sourceKeyedBaselines map[string]map[string]*MetricBaseline

func (b sourceKeyedBaselines) GetBaseline(resourceID, metric string) *MetricBaseline {
	return b[resourceID][metric]
}
func (b sourceKeyedBaselines) GetAllBaselines() map[string]map[string]*MetricBaseline { return b }

// Baselines are learned under a guest's source ID. The model only knows the ID
// the other tools give it.
func TestBaselinesAreFoundByTheIDOtherToolsReturn(t *testing.T) {
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online"}},
		VMs:   []models.VM{{ID: "pve1:node1:100", VMID: 100, Name: "db", Node: "node1", Instance: "pve1", Type: "qemu", Status: "running"}},
	})
	exec := NewPulseToolExecutor(ExecutorConfig{
		UnifiedResourceProvider: adapter, ReadState: adapter,
		BaselineProvider: sourceKeyedBaselines{
			"pve1:node1:100": {"cpu": {Mean: 12}},
			"pve1-node1":     {"cpu": {Mean: 34}},
		},
	})
	for id, want := range map[string]float64{
		adapter.VMs()[0].ID():   12,
		adapter.Nodes()[0].ID(): 34,
		"pve1:node1:100":        12,
	} {
		result, err := exec.ExecuteTool(context.Background(), "pulse_metrics", map[string]interface{}{"type": "baselines", "resource_id": id})
		require.NoError(t, err)
		require.False(t, result.IsError, result.Content[0].Text)
		var response BaselinesResponse
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
		require.Contains(t, response.Baselines, id, result.Content[0].Text)
		require.Equal(t, want, response.Baselines[id]["cpu"].Mean)
	}
}
