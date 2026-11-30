package monitoring

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

type heldCallbackRegistrationLog struct {
	message string
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
	output  syncTestLogBuffer
}

func (w *heldCallbackRegistrationLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.message) {
		w.once.Do(func() { close(w.entered) })
		<-w.release
	}
	return w.output.Write(p)
}

func TestAlertCallbackRegistrationLogDoesNotHoldMonitoring(t *testing.T) {
	for _, kind := range []string{"triggered", "resolved"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			m := newScheduleFixture(ctx, false, func(context.Context) ([]proxmox.Node, error) {
				return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", CPU: 0.42, Uptime: 36000}}, nil
			})
			set := m.SetAlertTriggeredAICallback
			message := "alert-triggered AI callback registered"
			if kind == "resolved" {
				set = m.SetAlertResolvedAICallback
				message = "alert-resolved AI callback registered"
			}
			var calls atomic.Int32
			release := make(chan struct{})
			writer := &heldCallbackRegistrationLog{message: message, entered: make(chan struct{}), release: release}
			restore := setPackageTestLogOutput(t, writer, zerolog.InfoLevel)
			registered, polled := make(chan struct{}), make(chan struct{})
			callbackRead := make(chan func(*alerts.Alert), 1)
			callbackReadDone := make(chan struct{})
			go func() {
				defer close(registered)
				set(func(*alerts.Alert) { calls.Add(1) })
			}()
			// Both goroutines are joined below even when a progress assertion fails.
			waitForSignal(t, writer.entered, 5*time.Second, "registration diagnostic did not start")
			go func() {
				defer close(polled)
				m.poll(ctx, nil)
				taskCtx, cancel := context.WithTimeout(ctx, time.Second)
				defer cancel()
				if task, ok := m.taskQueue.WaitNext(taskCtx); ok {
					m.executeAndRescheduleTask(ctx, task, nil, 0)
				}
			}()
			defer func() {
				close(release)
				waitForSignal(t, registered, 5*time.Second, "registration did not return after releasing diagnostic")
				waitForSignal(t, polled, 5*time.Second, "poll did not return after releasing diagnostic")
				waitForSignal(t, callbackReadDone, 5*time.Second, "callback read did not return after releasing diagnostic")
				restore()
			}()

			select {
			case <-registered:
				t.Error("fixture did not keep the diagnostic blocked")
			default:
			}
			select {
			case <-polled:
			case <-time.After(2 * time.Second):
				t.Error("callback registration logging blocked poll planning or execution")
			}
			if node, ok := breakerFixtureNode(m, scheduleFixtureNode); !ok || node.CPU != 0.42 {
				t.Errorf("no fresh PVE reading while diagnostic held: node=%+v present=%v", node, ok)
			}
			// Require a completed read while the diagnostic is still held, not
			// a one-shot TryRLock: pollPVE also starts background work which
			// can briefly take m.mu after the synchronous poll returns.
			// Join the reader after releasing the sink even on the old,
			// failing source, where the setter retains m.mu during logging.
			go func() {
				defer close(callbackReadDone)
				m.mu.RLock()
				callback := m.alertTriggeredAICallback
				if kind == "resolved" {
					callback = m.alertResolvedAICallback
				}
				m.mu.RUnlock()
				callbackRead <- callback
			}()
			select {
			case callback := <-callbackRead:
				if callback == nil {
					t.Error("callback was not installed before the diagnostic")
				} else {
					callback(&alerts.Alert{})
				}
			case <-time.After(2 * time.Second):
				t.Error("callback read blocked while registration diagnostic held")
			}
			if calls.Load() != 1 {
				t.Errorf("installed callback calls = %d; want 1", calls.Load())
			}
		})
	}
}

func TestAlertCallbackRegistrationPreservesReplacementAndClearing(t *testing.T) {
	m := &Monitor{alertManager: &alerts.Manager{}}
	var output syncTestLogBuffer
	restore := setPackageTestLogOutput(t, &output, zerolog.InfoLevel)
	defer restore()
	for _, kind := range []string{"triggered", "resolved"} {
		set := m.SetAlertTriggeredAICallback
		message := "alert-triggered AI callback registered"
		if kind == "resolved" {
			set = m.SetAlertResolvedAICallback
			message = "alert-resolved AI callback registered"
		}
		var first, replacement int
		set(func(*alerts.Alert) { first++ })
		set(func(*alerts.Alert) { replacement++ })
		callback := m.alertTriggeredAICallback
		if kind == "resolved" {
			callback = m.alertResolvedAICallback
		}
		callback(&alerts.Alert{})
		set(nil)
		cleared := m.alertTriggeredAICallback == nil
		if kind == "resolved" {
			cleared = m.alertResolvedAICallback == nil
		}
		if !cleared || first != 0 || replacement != 1 {
			t.Errorf("%s replacement/clear changed: cleared=%v first=%d replacement=%d", kind, cleared, first, replacement)
		}
		if got := strings.Count(output.String(), message); got != 3 {
			t.Errorf("%s diagnostic count = %d; want 3", kind, got)
		}
	}
}
