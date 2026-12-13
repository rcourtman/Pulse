package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
)

func TestCanonicalMetricCooldownDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const target, peer = "cooling-host", "peer-host"
	const diagnostic = "Canonical metric alert suppressed"
	m := newCharacterizationManager(t, characterizationBaseConfig())
	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
	coolingSpec, err := buildCanonicalMetricSpec(target, target, unifiedresources.ResourceTypeAgent, "cpu", threshold)
	if err != nil {
		t.Fatal(err)
	}
	peerSpec, err := buildCanonicalMetricSpec(peer, peer, unifiedresources.ResourceTypeAgent, "cpu", threshold)
	if err != nil {
		t.Fatal(err)
	}
	key := canonicalTrackingKeyForSpec(coolingSpec, coolingSpec.ID)
	deadline := time.Now().Add(time.Hour)
	m.mu.Lock()
	m.suppressedUntil[key] = deadline
	m.mu.Unlock()

	delivery := make(chan string, 4)
	m.SetAlertCallback(func(alert *Alert) { delivery <- alert.ResourceID })
	count := captureTestLogs(t)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, msg string) {
		if level == zerolog.DebugLevel && msg == diagnostic {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	coolingDone := make(chan bool, 1)
	go func() {
		coolingDone <- m.checkMetricWithCanonicalSpec(coolingSpec, target, "", "", "agent", 95, threshold, nil)
	}()
	var peerDone chan struct{}
	defer func() {
		close(release)
		if !<-coolingDone {
			t.Error("cooldown changed the usable-observation result")
		}
		if peerDone != nil {
			<-peerDone
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if n := count(zerolog.DebugLevel, diagnostic); n != 1 {
			t.Errorf("cooldown diagnostics = %d, want 1", n)
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cooling metric did not reach the diagnostic sink")
	}

	type observation struct {
		usable       bool
		active       []Alert
		cooldownEnds time.Time
	}
	readback := make(chan observation, 1)
	peerDone = make(chan struct{})
	go func() {
		defer close(peerDone)
		usable := m.checkMetricWithCanonicalSpec(peerSpec, peer, "", "", "agent", 95, threshold, nil)
		active := m.GetActiveAlerts()
		m.mu.RLock()
		cooldownEnds := m.suppressedUntil[key]
		m.mu.RUnlock()
		readback <- observation{usable, active, cooldownEnds}
	}()
	select {
	case got := <-readback:
		if !got.usable || len(got.active) != 1 || got.active[0].ResourceID != peer {
			t.Errorf("unrelated metric did not fire alone during the held diagnostic: %+v", got)
		}
		if !got.cooldownEnds.Equal(deadline) {
			t.Errorf("cooldown deadline = %v, want %v", got.cooldownEnds, deadline)
		}
	case <-time.After(time.Second):
		t.Fatal("unrelated metric evaluation or active-alert read blocked behind cooldown diagnostics")
	}
	select {
	case id := <-delivery:
		if id != peer {
			t.Errorf("delivery for %q during cooldown, want only %q", id, peer)
		}
	case <-time.After(time.Second):
		t.Fatal("unrelated metric did not reach delivery while the diagnostic was held")
	}
}
