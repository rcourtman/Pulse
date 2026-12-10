package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rs/zerolog"
)

func TestHistoryMaintenanceDoesNotBlockConnectionAlertOnLogging(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		level         zerolog.Level
	}{
		{"expire", "cleaned old alert history entries", zerolog.InfoLevel},
		{"trim", "trimmed aged alert history evidence", zerolog.DebugLevel},
		{"deduplicate", "deduplicated alert history entries", zerolog.InfoLevel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			hm := m.historyManager
			now := time.Now()
			kept := retainedHistoryEntry("kept", now.Add(-time.Hour))
			maintain := hm.cleanOldEntries
			var rows []HistoryEntry
			switch tc.name {
			case "expire":
				rows = []HistoryEntry{retainedHistoryEntry("expired", now.AddDate(0, 0, -MaxHistoryDays-1)), kept}
			case "trim":
				aged := now.Add(-recentlyResolvedRetention - time.Hour)
				kept = retainedHistoryEntry("kept", aged)
				kept.Alert.OperationalRecord = &operationaltrust.OperationalRecord{
					State: operationaltrust.OperationalResolved, ResolvedAt: &aged,
				}
				kept.Alert.Evidence = []operationaltrust.EvidenceEnvelope{
					{ID: "older", ObservedAt: aged.Add(-time.Minute)},
					{ID: "latest", ObservedAt: aged},
				}
				rows = []HistoryEntry{kept}
			case "deduplicate":
				maintain = hm.deduplicateHistory
				rows = []HistoryEntry{kept, retainedHistoryEntry(kept.Alert.ID, kept.Timestamp.Add(time.Minute))}
			}
			hm.mu.Lock()
			hm.history = rows
			hm.mu.Unlock()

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

			count := captureTestLogs(t)
			entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == tc.level && message == tc.message {
					entered <- struct{}{}
					<-release
				}
			}
			testLogCapture.mu.Unlock()
			go func() {
				defer close(done)
				maintain()
			}()
			defer func() {
				close(release)
				<-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(tc.level, tc.message); got != 1 {
					t.Errorf("maintenance diagnostic count = %d, want 1", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("history maintenance did not reach the diagnostic")
			}
			readDone := make(chan []HistoryEntry, 1)
			go func() {
				m.CheckConnection(peer)
				readDone <- hm.SnapshotEntries()
			}()
			var snapshot []HistoryEntry
			select {
			case snapshot = <-readDone:
			case <-time.After(time.Second):
				t.Cleanup(func() { <-readDone })
				t.Fatal("connection alert evaluation could not finish while history maintenance logging was held")
			}
			if len(snapshot) != 2 || snapshot[0].Alert.ID != kept.Alert.ID || snapshot[1].Alert.ResourceID != peer.ID {
				t.Fatalf("want the maintained row followed by the live connection alert; got %+v", snapshot)
			}
			if tc.name == "trim" && (len(snapshot[0].Alert.Evidence) != 1 || snapshot[0].Alert.Evidence[0].ID != "latest") {
				t.Fatalf("aged row did not retain only the latest evidence: %+v", snapshot[0].Alert.Evidence)
			}
			if tc.name == "deduplicate" && (!snapshot[0].Timestamp.Equal(kept.Timestamp) ||
				!snapshot[0].Alert.LastSeen.Equal(kept.Timestamp.Add(time.Minute))) {
				t.Fatal("deduplication did not preserve the first occurrence and latest observation")
			}
			select {
			case id := <-fired:
				if id != snapshot[1].Alert.ID {
					t.Errorf("callback ID = %q, want %q", id, snapshot[1].Alert.ID)
				}
			case <-time.After(time.Second):
				t.Fatal("connection firing callback did not run while history logging was held")
			}
			t.Log("connection evaluation, history append and firing callback completed with the maintenance diagnostic held")
		})
	}
}
