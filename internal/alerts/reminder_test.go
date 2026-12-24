package alerts

import (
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
