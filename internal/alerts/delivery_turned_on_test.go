package alerts

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type turnedOnRig struct {
	*Manager
	t         *testing.T
	delivered chan string
}

func newTurnedOnRig(t *testing.T, state ActivationState, maxPerHour int) *turnedOnRig {
	t.Helper()
	rig := &turnedOnRig{Manager: newTestManager(t), t: t, delivered: make(chan string, 100)}
	rig.SetAlertCallback(func(alert *Alert) { rig.delivered <- alert.ResourceName })
	rig.mu.Lock()
	rig.config.Enabled = true
	rig.config.ActivationState = state
	rig.config.Schedule.MaxAlertsHour = maxPerHour
	rig.config.FlappingEnabled = false
	rig.mu.Unlock()
	return rig
}

func (r *turnedOnRig) storage(name, status string) {
	r.CheckStorage(models.Storage{ID: name, Name: name, Node: "pve1", Instance: "pve1", Status: status})
}

func (r *turnedOnRig) goesOffline(names ...string) {
	for _, name := range names {
		for range 5 {
			r.storage(name, "offline")
		}
	}
}

func (r *turnedOnRig) setDelivery(state ActivationState) {
	config := r.GetConfig()
	config.ActivationState = state
	r.UpdateConfig(config)
	if state == ActivationActive {
		r.NotifyOpenAlerts(nil)
	}
}

func (r *turnedOnRig) assertDelivered(when string, want ...string) {
	r.t.Helper()
	var got []string
	for {
		select {
		case name := <-r.delivered:
			got = append(got, name)
			continue
		case <-time.After(100 * time.Millisecond):
		}
		break
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		r.t.Fatalf("%s: notified about [%s], want [%s]", when, strings.Join(got, " "), strings.Join(want, " "))
	}
}

// Someone who turns delivery on hears once about each problem that is still
// open, warnings included, and not about one that they acknowledged.
func TestTurningDeliveryOnSendsWhatIsStillWrong(t *testing.T) {
	rig := newTurnedOnRig(t, ActivationPending, 10)
	rig.goesOffline("acked", "nfs", "recovered", "smb")
	rig.mu.Lock()
	for _, alert := range rig.activeAlerts {
		alert.Level = AlertLevelWarning
	}
	rig.mu.Unlock()
	for _, alert := range rig.GetActiveAlerts() {
		if alert.ResourceName == "acked" {
			if err := rig.AcknowledgeAlert(alert.ID, "operator"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 5 {
		rig.storage("recovered", "available")
	}
	rig.checkEscalations()
	rig.assertDelivered("delivery off")

	rig.setDelivery(ActivationActive)
	rig.assertDelivered("delivery turned on", "nfs", "smb")
	rig.checkEscalations()
	rig.assertDelivered("a minute later")
}

// A pause must not repeat every warning that was already sent before it.
func TestResumingDeliveryDoesNotRepeatSentWarnings(t *testing.T) {
	rig := newTurnedOnRig(t, ActivationActive, 10)
	rig.goesOffline("nfs")
	rig.assertDelivered("before the pause", "nfs")
	rig.mu.Lock()
	for _, alert := range rig.activeAlerts {
		alert.Level = AlertLevelWarning
	}
	rig.mu.Unlock()

	rig.setDelivery(ActivationSnoozed)
	rig.goesOffline("smb")
	rig.setDelivery(ActivationActive)
	rig.assertDelivered("after the pause", "smb")
}

// Alerts that fire while delivery is off send nothing, so they must leave the
// hourly limit alone.
func TestAlertsRaisedWhileDeliveryIsOffUseNoHourlyLimit(t *testing.T) {
	rig := newTurnedOnRig(t, ActivationPending, 2)
	for range 4 {
		rig.goesOffline("nfs")
		for range 5 {
			rig.storage("nfs", "available")
		}
	}
	rig.goesOffline("nfs")
	rig.setDelivery(ActivationActive)
	rig.assertDelivered("delivery turned on", "nfs")
}
