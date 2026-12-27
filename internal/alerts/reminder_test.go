package alerts

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"
)

func TestOnlyADispatchAfterTheCooldownIsAReminder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, sent := newSilentAgentManager(t)
		defer m.Stop()
		config := m.GetConfig()
		config.Schedule.Cooldown = 5
		m.UpdateConfig(config)
		host := silentAgentHost(85, false)
		for minute, want := range []string{"first", "", "", "", "", "reminder", "", "", "", "", "reminder"} {
			m.CheckHost(host)
			fired, _ := settled(sent)
			got := ""
			for _, alert := range fired {
				if alert.Type != "cpu" {
					continue
				}
				got = "first"
				if alert.Reminder {
					got = "reminder"
				}
			}
			if got != want {
				t.Fatalf("minute %d sent %q, want %q", minute, got, want)
			}
			time.Sleep(time.Minute)
		}
	})
}

// Only a reminder tells people that a critical alert eased, so only the rise
// after one is marked as news. Delivery judges every other rise by its receipts.
func TestReturnToCriticalIsNewsOnceAReminderSaidWarning(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		cooldown int
		usage    []float64
		restart  int
		want     []string
		escalate int
	}{
		"eased, reminded, rose":        {5, []float64{99.5, 92, 92, 92, 92, 92, 92, 99.5}, 0, []string{0: "critical", 5: "warning reminder", 7: "critical news"}, 0},
		"the same over a restart":      {5, []float64{99.5, 92, 92, 92, 92, 92, 92, 99.5}, 6, []string{0: "critical", 5: "warning reminder", 7: "critical news"}, 0},
		"eased, escalated, rose":       {60, []float64{99.5, 92, 92, 92, 92, 92, 92, 99.5}, 0, []string{0: "critical", 7: "critical news"}, 5},
		"moves back and forth":         {5, []float64{99.5, 92, 99.5, 92, 99.5}, 0, []string{0: "critical", 2: "critical", 4: "critical"}, 0},
		"reminders off":                {0, []float64{99.5, 92, 92, 92, 92, 92, 92, 99.5}, 0, []string{0: "critical", 7: "critical"}, 0},
		"first rise from a warning":    {5, []float64{92, 99.5}, 0, []string{0: "warning", 1: "critical"}, 0},
		"rises when a reminder is due": {5, []float64{92, 92, 92, 92, 92, 99.5}, 0, []string{0: "warning", 5: "critical reminder"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				m, sent := newSilentAgentManager(t)
				defer m.Stop()
				config := m.GetConfig()
				config.Schedule.Cooldown = test.cooldown
				if test.escalate > 0 {
					config.Schedule.Escalation = EscalationConfig{Enabled: true, Levels: []EscalationLevel{{After: test.escalate, Notify: "all"}}}
				}
				m.UpdateConfig(config)
				for minute, usage := range test.usage {
					if minute > 0 && minute == test.restart {
						reloadAlertLevels(t, m)
					}
					m.checkEscalations()
					host := silentAgentHost(40, false)
					host.Disks[0].Usage = usage
					m.CheckHost(host)
					fired, _ := settled(sent)
					got, want := "", ""
					for _, alert := range fired {
						got += string(alert.Level)
						if alert.BackToCritical {
							got += " news"
						}
						if alert.Reminder {
							got += " reminder"
						}
						if alert.CriticalNotice != "" {
							t.Errorf("the message carries the manager's own CriticalNotice")
						}
					}
					if minute < len(test.want) {
						want = test.want[minute]
					}
					if got != want {
						t.Fatalf("minute %d sent %q, want %q", minute, got, want)
					}
					time.Sleep(time.Minute)
				}
			})
		})
	}
}

// reloadAlertLevels puts every open alert through its saved form.
func reloadAlertLevels(t *testing.T, m *Manager) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, alert := range m.activeAlerts {
		data, err := json.Marshal(alert)
		if err != nil {
			t.Fatal(err)
		}
		restored := &Alert{}
		if err := json.Unmarshal(data, restored); err != nil {
			t.Fatal(err)
		}
		m.activeAlerts[key] = restored
	}
}
