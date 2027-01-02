package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Saving only the maintenance choice, with the wait left blank, must not
// change when an alert opens or closes.
func TestMaintenanceChoiceAloneKeepsMetricTiming(t *testing.T) {
	timeline := func(t *testing.T, signal string, honor *bool, readings []models.VM) string {
		m := operatorChoiceManager(t, signal, honor)
		clock := time.Now().Add(-time.Hour)
		started := clock
		m.mu.Lock()
		m.now = func() time.Time { return clock }
		m.intentClock = func() time.Duration { return clock.Sub(started) }
		m.mu.Unlock()
		got := ""
		for _, reading := range readings {
			reading.LastSeen = clock
			m.CheckGuest(reading, "lab")
			if len(m.GetActiveAlerts()) > 0 {
				got += "1"
			} else {
				got += "0"
			}
			clock = clock.Add(100 * time.Second)
		}
		return got
	}
	var cpu, memory []models.VM
	for _, usage := range []float64{90, 90, 90, 90, 70, 90, 70, 90} {
		cpu = append(cpu, operatorChoiceVM("running", usage, 10))
	}
	for range 4 {
		memory = append(memory, operatorChoiceVM("running", 5, 99))
	}
	for _, tc := range []struct {
		signal   string
		readings []models.VM
	}{{"metric.cpu", cpu}, {"metric.memory", memory}} {
		t.Run(tc.signal, func(t *testing.T) {
			want := timeline(t, tc.signal, nil, tc.readings)
			for _, honor := range []bool{true, false} {
				if got := timeline(t, tc.signal, &honor, tc.readings); got != want {
					t.Errorf("honorOperatorState=%v: open %s, without the rule %s", honor, got, want)
				}
			}
		})
	}
}
