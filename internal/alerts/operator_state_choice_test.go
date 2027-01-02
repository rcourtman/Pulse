package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func operatorChoiceManager(t *testing.T, signal string, honor *bool) *Manager {
	t.Helper()
	m := newTestManager(t)
	if honor == nil {
		return m
	}
	document := NewAlertIntentPolicyDocument()
	document.Resources["lab:pve1:100"] = map[string]AlertIntentRule{signal: {HonorOperatorState: honor}}
	if err := m.LoadIntentPolicies(document); err != nil {
		t.Fatal(err)
	}
	return m
}

func operatorChoiceVM(status string, cpu, memory float64) models.VM {
	return models.VM{ID: "lab:pve1:100", Name: "db", Node: "pve1", Instance: "lab", VMID: 100, Type: "qemu",
		Status: status, CPU: cpu / 100, CPUs: 2, Memory: models.Memory{Usage: memory, Total: 100}, LastSeen: time.Now()}
}

// "Alert anyway" is the saved choice to hear about a signal during planned
// work or while the resource is muted. Only that signal gets through.
func TestAlertAnywayAlertsDuringMaintenanceAndMuting(t *testing.T) {
	start, end := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	for name, state := range map[string]OperatorIntentContext{
		"maintenance": {LifecycleState: "active", MaintenanceStartAt: &start, MaintenanceEndAt: &end},
		"muted":       {LifecycleState: "active", MonitoringMode: "muted"},
	} {
		for _, tc := range []struct {
			name, signal, status string
			honor                *bool
			want                 string
		}{
			{"CPU, alert anyway", "metric.cpu", "running", boolPointer(false), "cpu"},
			{"CPU, respected", "metric.cpu", "running", boolPointer(true), ""},
			{"CPU, no rule", "metric.cpu", "running", nil, ""},
			{"offline, alert anyway", "state.offline", "stopped", boolPointer(false), "powered-off"},
			{"offline, respected", "state.offline", "stopped", boolPointer(true), ""},
			{"offline rule does not cover CPU", "state.offline", "running", boolPointer(false), ""},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				m := operatorChoiceManager(t, tc.signal, tc.honor)
				m.mu.Lock()
				m.config.TimeThresholds, m.config.MetricTimeThresholds = map[string]int{}, nil
				m.mu.Unlock()
				m.SetOperatorIntentContextResolver(func(string, time.Time) (OperatorIntentContext, bool) { return state, true })
				for range 4 {
					m.CheckGuest(operatorChoiceVM(tc.status, 99, 10), "lab")
				}
				got := ""
				for _, alert := range m.GetActiveAlerts() {
					got += alert.Type
				}
				if got != tc.want {
					t.Fatalf("open alerts %q, want %q", got, tc.want)
				}
				if got == "" {
					return
				}
				// The same choice has to hold for the message.
				alert := m.GetActiveAlerts()[0]
				if m.ShouldSuppressNotification(&alert) {
					t.Error("the alert opened but its notification is held")
				}
				if cleared := m.ReconcileOperatorIntentState(); cleared != 0 {
					t.Errorf("%d alerts cleared by the maintenance check, want 0", cleared)
				}
			})
		}
	}
}
