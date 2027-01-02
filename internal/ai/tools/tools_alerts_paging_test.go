package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

func TestPulseAlertsListPagesTheFilteredAlerts(t *testing.T) {
	provider := &mockAlertProvider{}
	provider.On("GetActiveAlerts").Return([]ActiveAlert{
		{ID: "c1", Severity: "critical"}, {ID: "c2", Severity: "critical"}, {ID: "c3", Severity: "critical"},
		{ID: "w1", Severity: "warning"}, {ID: "w2", Severity: "warning"}, {ID: "w3", Severity: "warning"},
	})
	exec := NewPulseToolExecutor(ExecutorConfig{AlertProvider: provider})
	result, err := exec.ExecuteTool(context.Background(), "pulse_alerts", map[string]interface{}{
		"action": "list", "severity": "warning", "limit": 2, "offset": 2,
	})
	require.NoError(t, err)
	var response AlertsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
	require.Len(t, response.Alerts, 1)
	require.Equal(t, "w3", response.Alerts[0].ID)
	require.NotNil(t, response.Pagination)
	require.Equal(t, 3, response.Pagination.Total)
}

func TestPulseAlertsResolvedPagesNewestFirst(t *testing.T) {
	start := time.Now().Add(-time.Hour)
	resolved := []models.ResolvedAlert{{Alert: models.Alert{ID: "critical", Level: "critical"}, ResolvedTime: start}}
	for _, i := range []int{3, 0, 4, 1, 2} {
		resolved = append(resolved, models.ResolvedAlert{
			Alert: models.Alert{ID: fmt.Sprintf("w%d", i), Level: "warning"}, ResolvedTime: start.Add(time.Duration(i) * time.Minute),
		})
	}
	provider := &mockAlertProvider{}
	provider.On("GetRecentlyResolved", 24*60).Return(resolved)
	exec := NewPulseToolExecutor(ExecutorConfig{AlertProvider: provider})
	result, err := exec.ExecuteTool(context.Background(), "pulse_alerts", map[string]interface{}{
		"action": "resolved", "level": "warning", "limit": 2, "offset": 1,
	})
	require.NoError(t, err)
	var response ResolvedAlertsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
	require.Len(t, response.Alerts, 2)
	require.Equal(t, []string{"w3", "w2"}, []string{response.Alerts[0].ID, response.Alerts[1].ID})
	require.Equal(t, 5, response.Total)
}
