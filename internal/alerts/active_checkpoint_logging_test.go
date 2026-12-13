package alerts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestActiveCheckpointDebugDoesNotBlockNextSave(t *testing.T) {
	now := time.Now().UTC()
	m := &Manager{
		alertsDir: t.TempDir(),
		activeAlerts: map[string]*Alert{
			"first": {ID: "first", ResourceID: "first", StartTime: now},
		},
	}
	readMirror := func() []*Alert {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(m.alertsDir, "active-alerts.json"))
		if err != nil {
			t.Fatal(err)
		}
		var alerts []*Alert
		if err := json.Unmarshal(raw, &alerts); err != nil {
			t.Fatal(err)
		}
		return alerts
	}

	// No background workers and no event store in this fixture. Observe the
	// real compatibility-mirror writes and hold only the first success log.
	const success = "saved active alert recovery mirror"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.DebugLevel && message == success && writes.Add(1) == 1 {
			close(entered)
			<-release
		}
	}
	testLogCapture.mu.Unlock()
	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	secondStarted := false
	defer func() {
		close(release)
		<-firstDone
		if secondStarted {
			<-secondDone
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
	}()
	var firstErr, secondErr error
	go func() {
		defer close(firstDone)
		firstErr = m.SaveActiveAlerts()
	}()
	select {
	case <-entered:
	case <-firstDone:
		t.Fatalf("first save returned before its success diagnostic: %v", firstErr)
	case <-time.After(5 * time.Second):
		t.Fatal("first save did not reach its success diagnostic")
	}
	if alerts := readMirror(); len(alerts) != 1 || alerts[0].ID != "first" {
		t.Fatalf("first checkpoint not durable before its diagnostic: %+v", alerts)
	}

	m.mu.Lock()
	delete(m.activeAlerts, "first")
	m.activeAlerts["second"] = &Alert{ID: "second", ResourceID: "second", StartTime: now}
	m.mu.Unlock()
	secondStarted = true
	go func() {
		defer close(secondDone)
		secondErr = m.SaveActiveAlerts()
	}()
	select {
	case <-secondDone:
		if secondErr != nil {
			t.Fatal(secondErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the second checkpoint could not finish while the first success diagnostic was held")
	}
	if alerts := readMirror(); len(alerts) != 1 || alerts[0].ID != "second" {
		t.Fatalf("second checkpoint did not replace the first while its diagnostic was held: %+v", alerts)
	}
	if n := count(zerolog.DebugLevel, success); n != 2 {
		t.Fatalf("got %d checkpoint success diagnostics, want both", n)
	}
}
