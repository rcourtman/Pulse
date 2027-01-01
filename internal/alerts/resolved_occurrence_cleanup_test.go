package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
)

func TestHourlyCleanupForgetsOldResolvedOccurrences(t *testing.T) {
	m := newTestManager(t)
	old := time.Now().AddDate(0, 0, -MaxHistoryDays-1)
	m.mu.Lock()
	for _, matched := range []bool{true, false} {
		m.core.ApplyDiscrete(reducer.DiscreteSignal{
			ResourceID: "gone", Key: "stopped", Matched: matched, Severity: reducer.SeverityWarning, ObservedAt: old,
		}, reducer.DiscreteRule{Confirmations: 1})
	}
	m.mu.Unlock()

	m.cleanupStaleMaps()

	m.mu.Lock()
	defer m.mu.Unlock()
	if left := m.core.PruneResolved(time.Now()); left != 0 {
		t.Errorf("%d old resolved occurrences are still remembered", left)
	}
}
