package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// An alert that turns critical while it is acknowledged is announced when the
// acknowledgement is taken back, with reminders off, and only once.
func TestRiseWhileAcknowledgedIsAnnouncedAfterUnacknowledge(t *testing.T) {
	raid := func(state string) func(*steadyAlertRig) {
		return func(r *steadyAlertRig) {
			r.m.CheckHost(models.Host{ID: "h1", Hostname: "nas", DisplayName: "nas", Status: "online", LastSeen: time.Now(),
				RAID: []models.HostRAIDArray{{Device: "/dev/md0", Level: "raid1", State: state, TotalDevices: 2,
					ActiveDevices: 2, WorkingDevices: 2, RebuildPercent: 30}}})
		}
	}
	usage := func(value float64) func(*steadyAlertRig) {
		return func(r *steadyAlertRig) { r.poll(value) }
	}
	for name, observe := range map[string]struct{ warning, critical func(*steadyAlertRig) }{
		"usage": {usage(90), usage(97)},
		"raid":  {raid("recovering"), raid("degraded")},
	} {
		run := func(t *testing.T, eases bool, want int32) {
			rig := newSteadyAlertRig(t, ActivationActive, 0)
			observe.warning(rig)
			id := rig.activeAlertID()
			rig.waitFor("the warning", func() bool { return rig.delivered.Load() == 1 })
			if err := rig.m.AcknowledgeAlert(id, "operator"); err != nil {
				t.Fatal(err)
			}
			observe.critical(rig)
			if active := rig.m.GetActiveAlerts(); len(active) != 1 || active[0].Level != AlertLevelCritical {
				t.Fatalf("not one critical alert: %+v", active)
			}
			if eases {
				observe.warning(rig)
			}
			rig.m.checkEscalations()
			if got := rig.delivered.Load(); got != 1 {
				t.Fatalf("%d notifications while acknowledged, want 1", got)
			}
			if err := rig.m.UnacknowledgeAlert(id); err != nil {
				t.Fatal(err)
			}
			rig.m.checkEscalations()
			rig.m.checkEscalations()
			rig.drain()
			if got := rig.delivered.Load(); got != want {
				t.Fatalf("%d notifications after unacknowledge, want %d", got, want)
			}
		}
		t.Run(name, func(t *testing.T) { run(t, false, 2) })
		t.Run(name+" eased again", func(t *testing.T) { run(t, true, 1) })
	}
}

// Acknowledged while delivery was off, so nobody was told. Taking that back
// must not leave the problem unannounced.
func TestUnacknowledgeAnnouncesWhatNobodyHeard(t *testing.T) {
	rig := newSteadyAlertRig(t, ActivationPending, 0)
	rig.goesOffline()
	id := rig.activeAlertID()
	if err := rig.m.AcknowledgeAlert(id, "operator"); err != nil {
		t.Fatal(err)
	}
	rig.m.mu.Lock()
	rig.m.config.ActivationState = ActivationActive
	rig.m.mu.Unlock()
	rig.m.NotifyOpenAlerts(nil)
	if err := rig.m.UnacknowledgeAlert(id); err != nil {
		t.Fatal(err)
	}
	rig.m.checkEscalations()
	rig.drain()
	if got := rig.delivered.Load(); got != 1 {
		t.Fatalf("%d notifications, want 1", got)
	}
}

// A new outage well after an acknowledged one ended is news. One within the
// refire window is still the same occurrence.
func TestAcknowledgementDoesNotSilenceTheNextOutage(t *testing.T) {
	for name, tc := range map[string]struct {
		gap  time.Duration
		sent int32
	}{"after 2 minutes": {2 * time.Minute, 1}, "after 20 minutes": {20 * time.Minute, 2}} {
		for kind, observe := range map[string]func(*steadyAlertRig, bool){
			"storage offline": func(r *steadyAlertRig, bad bool) {
				if bad {
					r.goesOffline()
				} else {
					r.comesBack()
				}
			},
			"disk temperature": func(r *steadyAlertRig, bad bool) {
				if bad {
					r.poll(97)
				} else {
					r.poll(50)
				}
			},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				rig := newSteadyAlertRig(t, ActivationActive, 0)
				observe(rig, true)
				id := rig.activeAlertID()
				rig.waitFor("the first outage", func() bool { return rig.delivered.Load() == 1 })
				if err := rig.m.AcknowledgeAlert(id, "operator"); err != nil {
					t.Fatal(err)
				}
				observe(rig, false)
				rig.m.mu.Lock()
				rig.m.core.ShiftResolved(-tc.gap)
				for key, record := range rig.m.ackStateByCanonical {
					record.inactiveAt = record.inactiveAt.Add(-tc.gap)
					rig.m.ackStateByCanonical[key] = record
				}
				rig.m.mu.Unlock()
				observe(rig, true)
				rig.drain()
				if got := rig.delivered.Load(); got != tc.sent {
					t.Fatalf("%d notifications, want %d", got, tc.sent)
				}
			})
		}
	}
}
