package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestNodeCleanupAlertReadsWhileDebugLogBlocked(t *testing.T) {
	m := newTestManager(t)
	m.mu.Lock()
	m.activeAlerts["old-alert"] = &Alert{ID: "old-alert", Node: "removed-node"}
	m.activeAlerts["live-alert"] = &Alert{ID: "live-alert", Node: "live-node"}
	m.activeAlerts["docker-alert"] = &Alert{ID: "docker-alert", Node: "unlisted-host"}
	m.mu.Unlock()

	count := captureTestLogs(t)
	const startMessage = "Starting alert cleanup for non-existent nodes"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.DebugLevel && message == startMessage {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		m.CleanupAlertsForNodes(map[string]bool{"live-node": true})
	}()
	defer func() {
		close(release)
		<-cleanupDone
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		for _, message := range []string{startMessage, "removed alert for non-existent node", "cleaned up alerts for non-existent nodes"} {
			if got := count(zerolog.DebugLevel, message); got != 1 {
				t.Errorf("debug message %q logged %d times, want 1", message, got)
			}
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup did not reach the debug log")
	}

	readDone := make(chan []Alert, 1)
	go func() { readDone <- m.GetActiveAlerts() }()
	select {
	case snapshot := <-readDone:
		ids := make(map[string]bool, len(snapshot))
		for _, alert := range snapshot {
			ids[alert.ID] = true
		}
		if len(snapshot) != 2 || !ids["live-alert"] || !ids["docker-alert"] {
			t.Errorf("snapshot must retain only the live node and Docker alerts; got %v", ids)
		}
	case <-time.After(time.Second):
		t.Fatal("alert snapshot remained blocked behind the node cleanup log")
	}
}
