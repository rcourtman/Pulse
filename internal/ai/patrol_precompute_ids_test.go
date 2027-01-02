package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func proxmoxPatrolRuntimeState(nodeCPU, guestCPU float64) patrolRuntimeState {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: "online", CPU: nodeCPU, Memory: models.Memory{Usage: 70, Total: 100, Used: 70, Free: 30}}},
		VMs:   []models.VM{{ID: "lab:pve1:100", VMID: 100, Name: "web", Node: "pve1", Instance: "lab", Type: "qemu", Status: "running", CPU: guestCPU, Disk: models.Disk{Usage: 70, Total: 100, Used: 70, Free: 30}}},
	})
	snap := newPatrolRuntimeState(models.StateSnapshot{})
	snap.readState = registry
	return snap
}

// Metrics history is recorded under the monitoring ID, not the unified one.
func TestPatrolForecastsNodeAndGuestFromMonitoringHistory(t *testing.T) {
	t.Parallel()
	now := time.Now()
	var points []models.MetricPoint
	for hour := 48; hour >= 0; hour-- {
		points = append(points, models.MetricPoint{Value: 70 - float64(hour)/4, Timestamp: now.Add(-time.Duration(hour) * time.Hour)})
	}
	ps := NewPatrolService(nil, nil)
	ps.SetMetricsHistoryProvider(&precomputeMetricsHistoryProvider{metrics: map[string][]models.MetricPoint{
		"lab-pve1:memory": points, "lab:pve1:100:disk": points,
	}})
	snap := proxmoxPatrolRuntimeState(0.05, 0.05)
	node, vm := snap.readState.Nodes()[0].ID(), snap.readState.VMs()[0].ID()
	found := map[string]int{}
	for _, f := range ps.seedPrecomputeIntelligenceState(snap, nil).forecasts {
		found[f.resourceID+" "+f.metric] = f.daysToFull
	}
	if len(found) != 2 || found[node+" memory"] != 5 || found[vm+" disk"] != 5 {
		t.Fatalf("forecasts = %v, want node %s memory and VM %s disk full in 5 days", found, node, vm)
	}
}
