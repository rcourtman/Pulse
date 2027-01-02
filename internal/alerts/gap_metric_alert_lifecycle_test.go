package alerts

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// lifecycleRig drives a real manager with whole guest polls on a virtual clock
// and records the messages a user would receive.
type lifecycleRig struct {
	t      *testing.T
	m      *Manager
	dir    string
	stores []ManagerOption
	config AlertConfig
	mu     sync.Mutex
	sent   []string
}

// eachAlertStore runs a scenario with the JSON files and with the SQLite store
// the server uses. The directory is made outside the virtual-time bubble.
func eachAlertStore(t *testing.T, scenario func(*testing.T, *lifecycleRig)) {
	for name, options := range map[string][]ManagerOption{"json": nil, "sqlite": {WithDurableAlertStore()}} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				rig := &lifecycleRig{t: t, dir: filepath.Join(root, "boot0"), stores: options, config: lifecycleConfig()}
				rig.boot()
				defer func() { rig.m.Stop() }()
				scenario(t, rig)
			})
		})
	}
}

// Disk alerts at 80% and clears at 70%, at once; nothing else can alert.
func lifecycleConfig() AlertConfig {
	config := DefaultAlertConfig()
	config.Enabled, config.ActivationState = true, ActivationActive
	config.GuestDefaults = ThresholdConfig{Disk: &HysteresisThreshold{Trigger: 80, Clear: 70}}
	config.MetricTimeThresholds = map[string]map[string]int{"all": {"disk": 0}}
	config.FlappingEnabled = false
	config.MinimumDelta = 0
	config.Schedule.Cooldown = 0
	config.Schedule.QuietHours.Enabled = false
	config.Schedule.Escalation.Enabled = false
	return config
}

func (r *lifecycleRig) boot() {
	r.m = NewManagerWithDataDir(r.dir, r.stores...)
	r.m.UpdateConfig(r.config)
	record := func(format string, args ...any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sent = append(r.sent, fmt.Sprintf(format, args...))
	}
	r.m.SetAlertCallback(func(a *Alert) { record("%s %s %s", a.Level, a.ResourceName, a.Type) })
	r.m.SetResolvedAlertCallback(func(a *ResolvedAlert) { record("resolved %s %s", a.ResourceName, a.Type) })
	r.m.SetEscalateCallback(func(a *Alert, level int) { record("escalation %d %s", level, a.ResourceName) })
}

// crash starts a new server on what the old one had on disk, without the save
// that an orderly stop would have made.
func (r *lifecycleRig) crash() {
	r.t.Helper()
	synctest.Wait()
	next := r.dir + "x"
	if err := os.CopyFS(next, os.DirFS(r.dir)); err != nil {
		r.t.Fatal(err)
	}
	r.m.Stop()
	r.dir = next
	r.boot()
}

func (r *lifecycleRig) poll(name string, disk float64) {
	r.m.CheckGuest(models.VM{
		ID: "site:n1:" + name, VMID: int(name[len(name)-1]), Name: name, Node: "n1", Instance: "site", Status: "running",
		Memory: models.Memory{Total: 1000, Used: 100, Usage: 10},
		Disk:   models.Disk{Total: 1000, Used: int64(disk * 10), Usage: disk},
	}, "site")
	synctest.Wait()
}

func (r *lifecycleRig) reconfigure(change func(*AlertConfig)) {
	r.config = r.m.GetConfig()
	change(&r.config)
	r.m.UpdateConfig(r.config)
	synctest.Wait()
}

// expect compares everything sent since the last call.
func (r *lifecycleRig) expect(when string, want ...string) {
	r.t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if fmt.Sprint(r.sent) != fmt.Sprint(want) {
		r.t.Fatalf("%s: sent %q, want %q", when, r.sent, want)
	}
	r.sent = nil
}

func (r *lifecycleRig) only() Alert {
	r.t.Helper()
	active := r.m.GetActiveAlerts()
	if len(active) != 1 {
		r.t.Fatalf("%d open alerts, want 1: %+v", len(active), active)
	}
	return active[0]
}

// must also lets the save of the change finish, so that a later one is its own.
func (r *lifecycleRig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
	synctest.Wait()
}

// A user must not be told again about a warning because Pulse crashed, and must
// still be told once when it ends, with one history entry for the whole problem.
func TestOpenWarningContinuesAcrossACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		before := r.only()
		time.Sleep(10 * time.Minute)
		r.crash()
		if after := r.only(); after.ID != before.ID || !after.StartTime.Equal(before.StartTime) {
			t.Fatalf("restored alert %s from %s, want %s from %s", after.ID, after.StartTime, before.ID, before.StartTime)
		}
		r.poll("vm1", 86)
		r.poll("vm1", 75) // Still open: not down to the clear level.
		r.only()
		r.expect("still full after the crash")
		time.Sleep(10 * time.Minute)
		r.poll("vm1", 60)
		r.expect("recovered", "resolved vm1 disk")
		time.Sleep(5 * time.Minute) // The JSON history is written this often.
		r.crash()
		history := r.m.GetAlertHistory(0)
		if len(history) != 1 {
			t.Fatalf("%d history entries, want 1: %+v", len(history), history)
		}
		if active := r.m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("the crash reopened a resolved alert: %+v", active)
		}
	})
}

// The reminder interval counts from the last message, not from the last start.
func TestReminderIntervalContinuesAcrossACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) { c.Schedule.Cooldown = 60 })
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		time.Sleep(40 * time.Minute)
		r.crash()
		r.poll("vm1", 85)
		time.Sleep(19 * time.Minute)
		r.poll("vm1", 85)
		r.expect("59 minutes after the message")
		time.Sleep(time.Minute)
		r.poll("vm1", 85)
		r.expect("60 minutes after the message", "warning vm1 disk")
	})
}

// What an operator just decided must hold even if Pulse dies right after it.
func TestAcknowledgementChangesSurviveACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) { c.Schedule.Cooldown = 30 })
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		r.must(r.m.AcknowledgeAlert(r.only().ID, "alice"))
		acknowledged := time.Now()
		r.crash()
		got := r.only()
		if !got.Acknowledged || got.AckUser != "alice" || got.AckTime == nil || !got.AckTime.Equal(acknowledged) {
			t.Fatalf("acknowledgement after the crash: %v by %q at %v", got.Acknowledged, got.AckUser, got.AckTime)
		}
		time.Sleep(31 * time.Minute)
		r.poll("vm1", 85)
		r.expect("reminder due while acknowledged")

		r.must(r.m.UnacknowledgeAlert(r.only().ID))
		r.crash()
		if got := r.only(); got.Acknowledged || got.AckUser != "" {
			t.Fatalf("the crash brought back a removed acknowledgement by %q", got.AckUser)
		}
		r.poll("vm1", 85)
		r.expect("reminder due again", "warning vm1 disk")
	})
}

// A snooze keeps its end across a crash, and ending it early holds as well.
func TestSnoozeChangesSurviveACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) { c.Schedule.Cooldown = 30 })
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		r.must(r.m.SnoozeAlert(r.only().ID, "alice", time.Now().Add(80*time.Minute)))
		r.crash()
		for range 2 {
			time.Sleep(35 * time.Minute)
			r.poll("vm1", 85)
		}
		r.expect("70 minutes into an 80 minute snooze")
		time.Sleep(10 * time.Minute)
		r.poll("vm1", 85)
		r.expect("snooze over", "warning vm1 disk")

		r.must(r.m.SnoozeAlert(r.only().ID, "alice", time.Now().Add(24*time.Hour)))
		r.must(r.m.UnsnoozeAlert(r.only().ID, "alice"))
		r.crash()
		time.Sleep(31 * time.Minute)
		r.poll("vm1", 85)
		r.expect("snooze ended by hand", "warning vm1 disk")
	})
}

// Escalation steps that were already sent stay sent, and the next step keeps
// its time, when Pulse crashes between them.
func TestEscalationStepsContinueAcrossACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) {
			c.Schedule.Escalation = EscalationConfig{Enabled: true, Levels: []EscalationLevel{
				{After: 30, Notify: "all"}, {After: 90, Notify: "all"}}}
		})
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		time.Sleep(35 * time.Minute)
		r.expect("first step", "escalation 1 vm1")
		r.crash()
		time.Sleep(50 * time.Minute)
		r.expect("between the steps")
		time.Sleep(10 * time.Minute)
		r.expect("second step", "escalation 2 vm1")
	})
}

// Clearing an alert by hand is final across a crash, but a problem that is
// still there is a new alert and is announced again.
func TestManualClearHoldsAcrossACrashAndStillAllowsTheNextAlert(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) { c.MinimumDelta, c.SuppressionWindow = 2, 5 })
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		time.Sleep(time.Minute)
		if !r.m.ClearAlert(r.only().ID) {
			t.Fatal("ClearAlert found no alert")
		}
		r.expect("cleared by hand", "resolved vm1 disk")
		r.poll("vm1", 85)
		r.expect("still full", "warning vm1 disk")
		r.m.ClearAlert(r.only().ID)
		r.expect("cleared again", "resolved vm1 disk")
		r.crash()
		if active := r.m.GetActiveAlerts(); len(active) != 0 {
			t.Fatalf("the crash reopened a cleared alert: %+v", active)
		}
	})
}

// "Clear history" must not come undone when Pulse restarts, and must leave an
// open alert open.
func TestClearedHistoryStaysClearedAcrossACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 85)
		r.poll("vm1", 60)
		time.Sleep(time.Hour)
		r.poll("vm2", 85)
		r.must(r.m.ClearAlertHistory())
		r.crash()
		for _, entry := range r.m.GetAlertHistory(0) {
			if entry.ResourceName != "vm2" {
				t.Fatalf("history of %s is back after it was cleared", entry.ResourceName)
			}
		}
		if got := r.only(); got.ResourceName != "vm2" {
			t.Fatalf("open alert is for %s, want vm2", got.ResourceName)
		}
	})
}

// Raising one guest's limit closes that guest's alert only.
func TestGuestOverrideClosesOnlyThatGuestsAlert(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 85)
		r.poll("vm2", 85)
		r.expect("first readings", "warning vm1 disk", "warning vm2 disk")
		r.reconfigure(func(c *AlertConfig) {
			c.Overrides["site:n1:vm1"] = ThresholdConfig{Disk: &HysteresisThreshold{Trigger: 90, Clear: 88}}
		})
		r.expect("vm1 limit raised", "resolved vm1 disk")
		r.poll("vm1", 85)
		r.poll("vm2", 85)
		if got := r.only(); got.ResourceName != "vm2" {
			t.Fatalf("open alert is for %s, want vm2", got.ResourceName)
		}
		r.poll("vm1", 91)
		r.poll("vm1", 89) // Above its own clear level.
		r.expect("vm1 over its own limit", "warning vm1 disk")
		r.poll("vm1", 87)
		r.expect("vm1 under its own clear level", "resolved vm1 disk")
	})
}

// Turning a limit off closes the alert; turning it on again finds the problem.
func TestDisabledThresholdClosesTheAlertAndReenablingRaisesItAgain(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		r.reconfigure(func(c *AlertConfig) { c.GuestDefaults.Disk = &HysteresisThreshold{} })
		r.expect("limit turned off", "resolved vm1 disk")
		r.crash()
		time.Sleep(10 * time.Minute)
		r.poll("vm1", 99)
		r.expect("full while the limit is off")
		r.reconfigure(func(c *AlertConfig) { c.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 70} })
		r.poll("vm1", 85)
		r.expect("limit on again", "warning vm1 disk")
	})
}

// A reading must stay over the limit for the whole delay, and a restart must
// not count the time in which nobody measured.
func TestDelayedAlertNeedsOneUnbrokenRun(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) {
			c.TimeThresholds = map[string]int{"guest": 180}
			c.MetricTimeThresholds = nil
		})
		minute := func(disk float64) { r.poll("vm1", disk); time.Sleep(time.Minute) }
		minute(85)
		minute(85)
		minute(79)
		started := time.Now()
		minute(85)
		minute(85)
		minute(85)
		r.expect("under 3 minutes since the dip")
		r.poll("vm1", 85)
		r.expect("3 minutes over the limit", "warning vm1 disk")
		if got := r.only(); !got.StartTime.Equal(started) {
			t.Errorf("alert starts at %s, want when the run began, %s", got.StartTime, started)
		}
	})
}

// A warning that turns critical is one problem: announced at once, with no
// message when it eases again and one history entry.
func TestSeverityChangesStayOneOccurrence(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 82)
		r.expect("warning", "warning vm1 disk")
		time.Sleep(time.Minute)
		r.poll("vm1", 96)
		r.expect("critical", "critical vm1 disk")
		time.Sleep(5 * time.Minute) // The JSON history is written this often.
		r.crash()
		if got := r.only(); got.Level != AlertLevelCritical || got.Value != 96 {
			t.Fatalf("restored as %s at %v, want critical at 96", got.Level, got.Value)
		}
		r.poll("vm1", 96)
		r.poll("vm1", 82)
		r.expect("eased to a warning")
		if got := r.only(); got.Level != AlertLevelWarning {
			t.Fatalf("level = %s, want warning", got.Level)
		}
		r.poll("vm1", 60)
		r.expect("recovered", "resolved vm1 disk")
		if history := r.m.GetAlertHistory(0); len(history) != 1 {
			t.Fatalf("%d history entries, want 1", len(history))
		}
	})
}

// An old alert that Pulse acknowledges by itself stops reminding, also after a
// crash. A younger one is left alone.
func TestAutomaticAcknowledgementHoldsAcrossACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.reconfigure(func(c *AlertConfig) { c.AutoAcknowledgeAfterHours, c.Schedule.Cooldown = 1, 20 })
		r.poll("vm1", 85)
		time.Sleep(50 * time.Minute)
		r.poll("vm1", 85)
		r.expect("50 minutes in", "warning vm1 disk", "warning vm1 disk")
		r.m.Cleanup(24 * time.Hour)
		if r.only().Acknowledged {
			t.Fatal("acknowledged after 50 of 60 minutes")
		}
		time.Sleep(11*time.Minute + 30*time.Second) // Not when the minutely save runs.
		r.m.Cleanup(24 * time.Hour)
		r.crash()
		if !r.only().Acknowledged {
			t.Fatal("automatic acknowledgement was lost in the crash")
		}
		time.Sleep(21 * time.Minute)
		r.poll("vm1", 85)
		r.expect("reminder due while acknowledged")
	})
}

// An acknowledged problem that blinks is still the acknowledged problem, also
// when Pulse restarted in between. Later on it is a new one.
func TestAcknowledgementCoversAQuickReturnAfterACrash(t *testing.T) {
	eachAlertStore(t, func(t *testing.T, r *lifecycleRig) {
		r.poll("vm1", 85)
		r.expect("first reading", "warning vm1 disk")
		r.must(r.m.AcknowledgeAlert(r.only().ID, "alice"))
		r.crash()
		r.poll("vm1", 60)
		time.Sleep(time.Minute)
		r.poll("vm1", 85)
		if got := r.only(); !got.Acknowledged || got.AckUser != "alice" {
			t.Fatal("a one-minute dip lost the acknowledgement")
		}
		r.expect("quick return", "resolved vm1 disk")
		r.poll("vm1", 60)
		time.Sleep(6 * time.Minute)
		r.poll("vm1", 85)
		if r.only().Acknowledged {
			t.Fatal("a later problem is acknowledged although nobody has seen it")
		}
		r.expect("later problem", "resolved vm1 disk", "warning vm1 disk")
	})
}
