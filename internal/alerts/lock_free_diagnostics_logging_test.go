package alerts

import (
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rs/zerolog"
)

func TestHistorySaveReleasesSaveLockBeforeDiagnostic(t *testing.T) {
	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "first"}, Timestamp: time.Now().UTC()},
	}

	const savedMessage = "saved alert history"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.DebugLevel && message == savedMessage && writes.Add(1) == 1 {
			close(entered)
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	secondStarted := false
	var firstErr, secondErr error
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

	go func() {
		defer close(firstDone)
		firstErr = hm.saveHistoryWithRetry(1)
	}()

	select {
	case <-entered:
	case <-firstDone:
		t.Fatalf("first history save returned before diagnostic: %v", firstErr)
	case <-time.After(5 * time.Second):
		t.Fatal("first history save did not reach saved diagnostic")
	}

	hm.mu.Lock()
	hm.history = append(hm.history, HistoryEntry{Alert: Alert{ID: "second"}, Timestamp: time.Now().UTC()})
	hm.mu.Unlock()

	secondStarted = true
	go func() {
		defer close(secondDone)
		secondErr = hm.saveHistoryWithRetry(1)
	}()

	select {
	case <-secondDone:
		if secondErr != nil {
			t.Fatalf("second history save failed: %v", secondErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second history save blocked behind first save diagnostic")
	}

	raw, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("read saved history: %v", err)
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("unmarshal saved history: %v", err)
	}
	if len(entries) != 2 || entries[1].Alert.ID != "second" {
		t.Fatalf("saved history did not contain second entry: %+v", entries)
	}
	if got := count(zerolog.DebugLevel, savedMessage); got != 2 {
		t.Fatalf("saved history diagnostic count = %d, want 2", got)
	}
}

func TestHistoryRemoveAlertReleasesLockBeforeDiagnostic(t *testing.T) {
	hm := newTestHistoryManager(t)
	now := time.Now().UTC()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "keep"}, Timestamp: now},
		{Alert: Alert{ID: "remove"}, Timestamp: now},
	}

	const removedMessage = "removed alert from history"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.DebugLevel && message == removedMessage {
			close(entered)
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	done := make(chan struct{})
	defer func() {
		close(release)
		<-done
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.DebugLevel, removedMessage); got != 1 {
			t.Errorf("removed alert diagnostic count = %d, want 1", got)
		}
	}()

	go func() {
		defer close(done)
		hm.RemoveAlert("remove")
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("RemoveAlert did not reach its diagnostic")
	}

	readDone := make(chan []Alert, 1)
	go func() { readDone <- hm.GetAllHistory(10) }()
	select {
	case got := <-readDone:
		if len(got) != 1 || got[0].ID != "keep" {
			t.Fatalf("GetAllHistory returned %+v, want only keep", got)
		}
	case <-time.After(time.Second):
		t.Fatal("GetAllHistory blocked behind RemoveAlert diagnostic")
	}
}

func TestQuietHoursDiagnosticsReleaseManagerLock(t *testing.T) {
	cases := []struct {
		name      string
		quiet     QuietHours
		wantMsg   string
		invoke    func(m *Manager, alert *Alert)
		checkLock func(m *Manager)
	}{
		{
			name: "QuietHoursNotificationPolicy invalid timezone",
			quiet: QuietHours{
				Enabled:  true,
				Timezone: "Invalid/Pulse_Zone",
				Start:    "00:00",
				End:      "23:59",
			},
			wantMsg: "failed to load timezone, using local time",
			invoke: func(m *Manager, _ *Alert) {
				_ = m.QuietHoursNotificationPolicy()
			},
			checkLock: func(m *Manager) {
				m.mu.Lock()
				m.mu.Unlock()
			},
		},
		{
			name: "ShouldSuppressNotification invalid start time",
			quiet: QuietHours{
				Enabled:  true,
				Timezone: "UTC",
				Start:    "not-a-time",
				End:      "23:59",
			},
			wantMsg: "failed to parse quiet hours start time",
			invoke: func(m *Manager, alert *Alert) {
				_ = m.ShouldSuppressNotification(alert)
			},
			checkLock: func(m *Manager) {
				m.mu.Lock()
				m.mu.Unlock()
			},
		},
		{
			name: "DiagnoseAlertDelivery invalid end time",
			quiet: QuietHours{
				Enabled:  true,
				Timezone: "UTC",
				Start:    "00:00",
				End:      "not-a-time",
			},
			wantMsg: "failed to parse quiet hours end time",
			invoke: func(m *Manager, alert *Alert) {
				_, _ = m.DiagnoseAlertDelivery(alert.ID)
			},
			checkLock: func(m *Manager) {
				_ = m.GetActiveAlerts()
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			now := time.Now().UTC()
			alert := &Alert{
				ID:        "quiet-test-alert",
				Type:      "cpu",
				Level:     AlertLevelWarning,
				StartTime: now,
				LastSeen:  now,
			}
			m.mu.Lock()
			m.config.Enabled = true
			m.config.ActivationState = ActivationActive
			m.config.Schedule.QuietHours = tc.quiet
			m.quietHoursLoc = nil
			m.activeAlerts[alert.ID] = alert
			m.mu.Unlock()

			count := captureTestLogs(t)
			entered, release := make(chan struct{}), make(chan struct{})
			var hooked atomic.Bool
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == zerolog.WarnLevel && message == tc.wantMsg && hooked.CompareAndSwap(false, true) {
					close(entered)
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			done := make(chan struct{})
			defer func() {
				close(release)
				<-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.WarnLevel, tc.wantMsg); got < 1 {
					t.Errorf("warning %q count = %d, want >= 1", tc.wantMsg, got)
				}
			}()

			go func() {
				defer close(done)
				tc.invoke(m, alert)
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatalf("did not reach warning %q", tc.wantMsg)
			}

			probeDone := make(chan struct{})
			go func() {
				defer close(probeDone)
				tc.checkLock(m)
			}()
			select {
			case <-probeDone:
			case <-time.After(time.Second):
				t.Fatalf("manager lock remained held during %q diagnostic", tc.wantMsg)
			}
		})
	}
}

func TestRecordAlertEventFailureReleasesManagerLockBeforeDiagnostic(t *testing.T) {
	m := newTestManager(t)
	store, err := eventlog.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open eventlog: %v", err)
	}
	m.SetEventLog(store)
	store.Close()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()
	m.SetAlertCallback(func(*Alert) {})

	const durableErrMsg = "durable alert lifecycle event write failed"
	const closedDiagMsg = "closed event log rejected diagnostic event"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var hooked atomic.Bool
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.ErrorLevel && message == durableErrMsg && hooked.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	done := make(chan struct{})
	defer func() {
		close(release)
		<-done
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.ErrorLevel, durableErrMsg); got != 1 {
			t.Errorf("durable failure log count = %d, want 1", got)
		}
		if got := count(zerolog.ErrorLevel, closedDiagMsg); got != 1 {
			t.Errorf("closed diagnostic log count = %d, want 1", got)
		}
	}()

	go func() {
		defer close(done)
		m.RaiseSystemAlert(SystemAlertInput{
			Type:    NotificationDeliveryAlertType,
			Level:   AlertLevelWarning,
			Message: "notification delivery stalled",
		})
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("RaiseSystemAlert did not reach durable event write failure diagnostic")
	}

	readDone := make(chan []Alert, 1)
	go func() { readDone <- m.GetActiveAlerts() }()
	select {
	case active := <-readDone:
		if len(active) != 1 || active[0].Type != NotificationDeliveryAlertType {
			t.Fatalf("active alerts while diagnostic blocked = %+v, want raised system alert", active)
		}
	case <-time.After(time.Second):
		t.Fatal("GetActiveAlerts blocked behind recordAlertEvent failure diagnostic")
	}
}

func TestRestoreActiveAlertSnapshotsReleasesManagerLockBeforeDiagnostic(t *testing.T) {
	m := newTestManager(t)
	now := time.Now().UTC()
	alerts := []*Alert{
		{ID: "dup-alert", ResourceID: "node-1", Type: "cpu", Level: AlertLevelWarning, StartTime: now, LastSeen: now},
		{ID: "dup-alert", ResourceID: "node-1", Type: "cpu", Level: AlertLevelWarning, StartTime: now, LastSeen: now},
	}

	const dupMessage = "skipping duplicate alert during restore"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}), make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.WarnLevel && message == dupMessage {
			close(entered)
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	done := make(chan error, 1)
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Errorf("restoreActiveAlertSnapshots error = %v", err)
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.WarnLevel, dupMessage); got != 1 {
			t.Errorf("duplicate restore warning count = %d, want 1", got)
		}
	}()

	go func() {
		done <- m.restoreActiveAlertSnapshots(alerts, "blocked-sink-test", true)
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("restoreActiveAlertSnapshots did not reach duplicate alert warning")
	}

	readDone := make(chan []Alert, 1)
	go func() { readDone <- m.GetActiveAlerts() }()
	select {
	case active := <-readDone:
		if len(active) != 1 || active[0].ID != "dup-alert" {
			t.Fatalf("active alerts while restore diagnostic blocked = %+v, want dup-alert", active)
		}
	case <-time.After(time.Second):
		t.Fatal("GetActiveAlerts blocked behind restoreActiveAlertSnapshots diagnostic")
	}
}
