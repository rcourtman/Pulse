package alerts

import "testing"

// The rule that holds back an alert which returns with the reading it had a
// minute ago must keep looking at the reading.
func TestReturningUsageAlertIsJudgedOnEveryReading(t *testing.T) {
	for name, tc := range map[string]struct {
		usage float64
		sent  int32
	}{
		"same again":     {91.5, 1},
		"clearly higher": {94, 2},
		"critical":       {99, 2},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			rig.m.mu.Lock()
			rig.m.config.MinimumDelta = 2
			rig.m.config.SuppressionWindow = 5
			rig.m.mu.Unlock()
			rig.poll(91)
			rig.poll(70)
			rig.poll(91.5) // As before, so held back.
			if active := rig.m.GetActiveAlerts(); len(active) != 0 {
				t.Fatalf("an alert that returned unchanged was raised at once: %+v", active)
			}
			rig.poll(tc.usage)
			rig.poll(tc.usage)
			rig.drain()
			if got := rig.delivered.Load(); got != tc.sent {
				t.Fatalf("%d notifications, want %d", got, tc.sent)
			}
		})
	}
}

// Two percent more is little, but critical is news after a warning.
func TestReturningUsageAlertThatIsCriticalIsRaised(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.m.mu.Lock()
	rig.m.config.MinimumDelta = 2
	rig.m.config.SuppressionWindow = 5
	rig.m.mu.Unlock()
	rig.poll(94)
	rig.poll(70)
	rig.poll(95)
	rig.drain()
	if got := rig.delivered.Load(); got != 2 {
		t.Fatalf("%d notifications, want the warning and the critical alert", got)
	}
}
