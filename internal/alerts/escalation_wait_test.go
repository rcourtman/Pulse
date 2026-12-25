package alerts

import (
	"testing"
	"time"
)

// Escalation levels count from when somebody was meant to be told. However long
// an alert waited, the levels come one after the other and not all at once.
func TestEscalationLevelsAreNotOverdueAfterAWait(t *testing.T) {
	acknowledge := func(t *testing.T, m *Manager, id string, on bool) {
		t.Helper()
		var err error
		if on {
			err = m.AcknowledgeAlert(id, "operator")
		} else {
			err = m.UnacknowledgeAlert(id)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	set := func(change func(*AlertConfig, bool)) func(*testing.T, *Manager, string, bool) {
		return func(_ *testing.T, m *Manager, _ string, on bool) {
			m.mu.Lock()
			change(&m.config, on)
			m.mu.Unlock()
			if !on {
				m.NotifyOpenAlerts(nil)
			}
		}
	}
	for name, wait := range map[string]func(*testing.T, *Manager, string, bool){
		"acknowledged":   acknowledge,
		"escalation off": set(func(c *AlertConfig, on bool) { c.Schedule.Escalation.Enabled = !on }),
		"delivery off": set(func(c *AlertConfig, on bool) {
			c.ActivationState = ActivationActive
			if on {
				c.ActivationState = ActivationSnoozed
			}
		}),
	} {
		t.Run(name, func(t *testing.T) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			m := rig.m
			now := time.Now()
			m.mu.Lock()
			m.now = func() time.Time { return now }
			m.config.Schedule.Escalation = EscalationConfig{Enabled: true, Levels: []EscalationLevel{
				{After: 5, Notify: "all"}, {After: 10, Notify: "all"}, {After: 15, Notify: "all"}}}
			m.mu.Unlock()
			rig.goesOffline()
			id := rig.activeAlertID()
			level := func() int {
				m.mu.Lock()
				defer m.mu.Unlock()
				alert, _ := m.getActiveAlertNoLock(id)
				return alert.LastEscalation
			}
			minutes := func(count int) {
				for range count {
					now = now.Add(time.Minute)
					m.checkEscalations()
				}
			}
			minutes(2)
			wait(t, m, id, true)
			minutes(30)
			wait(t, m, id, false)
			for _, step := range []struct{ minutes, level int }{{4, 0}, {2, 1}, {3, 1}, {2, 2}, {5, 3}} {
				minutes(step.minutes)
				if got := level(); got != step.level {
					t.Fatalf("escalated to level %d, want %d", got, step.level)
				}
			}
		})
	}
}

// A backup alert starts at the last backup, days ago. Its levels still count
// from when it was first sent.
func TestEscalationCountsFromTheFirstNotification(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationActive, 0)
	rig.goesOffline()
	m := rig.m
	id := rig.activeAlertID()
	m.mu.Lock()
	m.config.Schedule.Escalation = EscalationConfig{Enabled: true, Levels: []EscalationLevel{{After: 5, Notify: "all"}, {After: 10, Notify: "all"}}}
	alert, _ := m.getActiveAlertNoLock(id)
	alert.StartTime = time.Now().Add(-72 * time.Hour)
	m.mu.Unlock()
	m.checkEscalations()
	m.mu.Lock()
	defer m.mu.Unlock()
	alert, _ = m.getActiveAlertNoLock(id)
	if alert.LastEscalation != 0 {
		t.Fatalf("escalated to level %d right after the first notification", alert.LastEscalation)
	}
}
