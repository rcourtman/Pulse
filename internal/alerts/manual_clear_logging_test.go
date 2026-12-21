package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestClearAlertDoesNotHoldManagerDuringDiagnostic(t *testing.T) {
	m := newTestManager(t)
	// Use real lifecycle operations rather than seeding the active map.
	const clearedType = "clear-log-fixture"
	const unaffectedType = "clear-log-unaffected"
	const incomingType = "clear-log-incoming"
	raise := func(kind string) bool {
		return m.RaiseSystemAlert(SystemAlertInput{
			Type: kind, Level: AlertLevelWarning, Message: "Synthetic alert",
		})
	}
	if !raise(clearedType) || !raise(unaffectedType) {
		t.Fatal("fixture did not raise both starting alerts")
	}

	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var gate sync.Once
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.InfoLevel && message == "Alert cleared" {
			gate.Do(func() {
				close(entered)
				<-release
			})
		}
	}
	testLogCapture.mu.Unlock()

	clearedID := SystemAlertID(clearedType)
	clearDone := make(chan bool, 1)
	go func() { clearDone <- m.ClearAlert(clearedID) }()
	var progressDone chan struct{}
	defer func() {
		close(release)
		if !<-clearDone {
			t.Error("existing alert did not clear")
		}
		if progressDone != nil {
			<-progressDone
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if m.ClearAlert(clearedID) {
			t.Error("clearing an already resolved alert succeeded")
		}
		if got := count(zerolog.InfoLevel, "Alert cleared"); got != 1 {
			t.Errorf("logged Alert cleared %d times, want exactly one", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("clear did not reach its synchronous diagnostic")
	}

	type result struct {
		raised   bool
		active   []Alert
		resolved []models.ResolvedAlert
	}
	progress := make(chan result, 1)
	progressDone = make(chan struct{})
	go func() {
		defer close(progressDone)
		raised := raise(incomingType)
		progress <- result{raised, m.GetActiveAlerts(), m.GetRecentlyResolved()}
	}()
	select {
	case got := <-progress:
		active := make(map[string]bool, len(got.active))
		for _, alert := range got.active {
			active[alert.ID] = true
		}
		if !got.raised || len(active) != 2 || !active[SystemAlertID(unaffectedType)] || !active[SystemAlertID(incomingType)] {
			t.Errorf("want the unaffected and new alerts while the diagnostic is blocked, got %v (raised=%t)", active, got.raised)
		}
		resolved := got.resolved
		if len(resolved) != 1 || resolved[0].ID != clearedID {
			t.Errorf("want exactly one resolved occurrence %q, got %+v", clearedID, resolved)
		}
		t.Log("clear resolution, unrelated alert admission and active reads all advanced before the diagnostic returned")
	case <-time.After(time.Second):
		t.Error("clearing one alert parked unrelated alert admission and active reads behind the log")
	}
}
