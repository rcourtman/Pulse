package tools

import (
	"context"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

func TestPulsePMGCoversEveryGateway(t *testing.T) {
	gateway := func(id string, deferred int, spam int) models.PMGInstance {
		return models.PMGInstance{
			ID: id, Name: id, Status: "online",
			Nodes:      []models.PMGNodeStatus{{Name: id + "-node", QueueStatus: &models.PMGQueueStatus{Deferred: deferred, Total: deferred}}},
			MailStats:  &models.PMGMailStats{Timeframe: "24h", SpamIn: float64(spam)},
			Quarantine: &models.PMGQuarantineTotals{Spam: spam},
		}
	}
	exec := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{state: models.StateSnapshot{
		PMGInstances: []models.PMGInstance{gateway("mx1", 0, 7), gateway("mx2", 5, 7)},
	}}})
	for _, kind := range []string{"queues", "mail_stats", "spam"} {
		t.Run(kind, func(t *testing.T) {
			result, err := exec.ExecuteTool(context.Background(), "pulse_pmg", map[string]interface{}{"type": kind})
			require.NoError(t, err)
			require.Contains(t, result.Content[0].Text, `"mx1"`)
			require.Contains(t, result.Content[0].Text, `"mx2"`)

			result, err = exec.ExecuteTool(context.Background(), "pulse_pmg", map[string]interface{}{"type": kind, "instance": "mx2"})
			require.NoError(t, err)
			require.NotContains(t, result.Content[0].Text, `"mx1"`)
		})
	}
}
