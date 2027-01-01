package reducer

import (
	"testing"
	"time"
)

// Short-lived containers each leave a resolved occurrence behind. Only a
// re-fire of the same container removed it, so the list grew for ever.
func TestPruneResolvedForgetsOnlyOldOccurrences(t *testing.T) {
	state := NewState()
	rule := DiscreteRule{Confirmations: 1}
	base := discreteSignalAt(true, SeverityWarning, 0)
	resolve := func(id string, started, resolved time.Time) DiscreteSignal {
		signal := base
		signal.ResourceID, signal.ObservedAt, signal.OccurrenceStart = id, started, started
		state.ApplyDiscrete(signal, rule)
		if !state.Acknowledge(id, signal.Key, "test-operator", started) {
			t.Fatalf("acknowledging %s failed", id)
		}
		signal.Matched, signal.ObservedAt = false, resolved
		state.ApplyDiscrete(signal, rule)
		return signal
	}
	now := base.ObservedAt.Add(60 * 24 * time.Hour)
	resolve("gone", base.ObservedAt, now.Add(-31*24*time.Hour))
	update := resolve("pending-update", base.ObservedAt, now.Add(-29*24*time.Hour))
	firing := base
	firing.ResourceID = "firing"
	state.ApplyDiscrete(firing, rule)
	state.Acknowledge("firing", firing.Key, "test-operator", base.ObservedAt)

	state.PruneResolved(now.Add(-30 * 24 * time.Hour))

	if len(state.resolved) != 1 {
		t.Errorf("remembered %d resolved occurrences, want 1", len(state.resolved))
	}
	if len(state.acks) != 2 {
		t.Errorf("remembered %d acknowledgements, want 2", len(state.acks))
	}
	// The same pending image update still reopens its occurrence.
	update.Matched, update.ObservedAt = true, now
	state.ApplyDiscrete(update, rule)
	if got, ok := state.Incident(update.ResourceID, update.Key); !ok || !got.StartedAt.Equal(update.OccurrenceStart) {
		t.Errorf("image update did not keep its start: %+v", got)
	}
}
