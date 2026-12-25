package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A disk can report PASSED while it loses sectors. The answer used to be only
// "PASSED", which told the model a failing disk was fine.
func TestPulseStorageDiskHealthShowsFailingSectorsBehindPassed(t *testing.T) {
	pending, zero := int64(40), int64(0)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Hosts: []models.Host{{ID: "nas-agent", Hostname: "nas", Status: "online", LastSeen: time.Now(),
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{
			{Device: "sda", Model: "WD Red", Serial: "A", Health: "PASSED", Attributes: &models.SMARTAttributes{PendingSectors: &zero}},
			{Device: "sdc", Model: "WD Red", Serial: "C", Health: "PASSED", Attributes: &models.SMARTAttributes{PendingSectors: &pending}},
		}}}}})
	exec := NewPulseToolExecutor(ExecutorConfig{DiskHealthProvider: NewDiskHealthToolAdapter(registry)})
	result, err := exec.executeStorage(context.Background(), map[string]interface{}{"type": "disk_health"})
	require.NoError(t, err)
	var response DiskHealthResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
	require.Len(t, response.Hosts, 1)
	require.Len(t, response.Hosts[0].SMART, 2)
	healthy, failing := response.Hosts[0].SMART[0], response.Hosts[0].SMART[1]
	require.Empty(t, healthy.RiskReasons)
	require.Equal(t, "PASSED", failing.Health)
	require.Equal(t, []string{"Pending sectors detected (40)"}, failing.RiskReasons)
	require.Equal(t, int64(40), *failing.Attributes.PendingSectors)
}
