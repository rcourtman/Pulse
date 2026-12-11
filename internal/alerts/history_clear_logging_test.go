package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestClearAlertHistoryDoesNotBlockConnectionAlertOnLogging(t *testing.T) {
	m := newCharacterizationManager(t, characterizationBaseConfig())
	hm := m.historyManager
	hm.AddAlert(retainedHistoryEntry("before-clear", time.Now().Add(-time.Minute)).Alert)

	peer := platformConnectionSnapshot("live-pve", "Live PVE", ConnectionStateStale)
	fired := make(chan string, 1)
	m.SetAlertCallback(func(alert *Alert) {
		if alert.ResourceID == peer.ID {
			fired <- alert.ID
		}
	})
	for range 2 {
		m.CheckConnection(peer)
	}
	if entries := hm.SnapshotEntries(); len(entries) != 1 || entries[0].Alert.ID != "before-clear" {
		t.Fatalf("expected just the old history entry before clearing; got %d rows", len(entries))
	}

	const message = "cleared all alert history"
	count := captureTestLogs(t)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, msg string) {
		if level == zerolog.InfoLevel && msg == message {
			entered <- struct{}{}
			<-release
		}
	}
	testLogCapture.mu.Unlock()
	clearDone := make(chan error, 1)
	go func() { clearDone <- m.ClearAlertHistory() }()
	defer func() {
		close(release)
		if err := <-clearDone; err != nil {
			t.Errorf("clear alert history: %v", err)
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.InfoLevel, message); got != 1 {
			t.Errorf("clear diagnostic count = %d, want 1", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("history clear did not reach its success diagnostic")
	}

	readDone := make(chan []HistoryEntry, 1)
	go func() {
		m.CheckConnection(peer)
		readDone <- hm.SnapshotEntries()
	}()
	var entries []HistoryEntry
	select {
	case entries = <-readDone:
	case <-time.After(2 * time.Second):
		t.Cleanup(func() { <-readDone })
		t.Fatal("connection alert evaluation could not finish while history clear logging was held")
	}
	if len(entries) != 1 || entries[0].Alert.ResourceID != peer.ID {
		t.Fatalf("expected exactly the post-clear connection alert; got %d rows", len(entries))
	}
	select {
	case id := <-fired:
		if id != entries[0].Alert.ID {
			t.Errorf("callback ID = %q, want history alert %q", id, entries[0].Alert.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connection firing callback did not run while history clear logging was held")
	}
	t.Log("connection evaluation, history append and firing callback completed with the clear diagnostic held")
}
