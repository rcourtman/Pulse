package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Reading the metric window happens without the manager lock, so a settings
// save can turn alerts off between that read and the decision to fire.
// Critical memory fires at once, so no waiting run is there to be dropped.
func TestMetricAlertDoesNotFireAfterAlertsAreTurnedOffMidEvaluation(t *testing.T) {
	t.Parallel()
	for _, turnOff := range []bool{false, true} {
		m := newTestManager(t)
		config := m.GetConfig()
		config.Enabled = true
		config.NodeDefaults.Memory = &HysteresisThreshold{Trigger: 80, Clear: 75}
		config.MetricEvaluationWindows = map[string]map[string]int{"node": {"memory": 120}}
		m.UpdateConfig(config)

		m.SetMetricWindowProvider(func(r MetricWindowRequest) ([]MetricWindowPoint, error) {
			if turnOff {
				config := m.GetConfig()
				config.Enabled = false
				m.UpdateConfig(config)
			}
			var points []MetricWindowPoint
			for at := r.Start; at.Before(r.End); at = at.Add(20 * time.Second) {
				points = append(points, MetricWindowPoint{Timestamp: at, Value: 97})
			}
			return points, nil
		})
		m.CheckNode(models.Node{
			ID: "node-1", Name: "node-1", Instance: "pve", Status: "online",
			Memory: models.Memory{Total: 100, Used: 97, Free: 3, Usage: 97},
		})

		if fired := testHasActiveAlert(t, m, canonicalMetricStateID("node-1", "memory")); fired == turnOff {
			t.Fatalf("turned off mid-evaluation = %v, fired = %v", turnOff, fired)
		}
	}
}
