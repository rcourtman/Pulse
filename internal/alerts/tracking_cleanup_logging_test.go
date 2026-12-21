package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestStaleCleanupDiagnosticsDoNotHoldAlertLock(t *testing.T) {
	diagnostics := []struct {
		level   zerolog.Level
		message string
		count   int
	}{
		{zerolog.InfoLevel, "Auto-resolving stale alert - resource no longer being monitored", 2},
		{zerolog.InfoLevel, "Alert cleared", 2},
		{zerolog.InfoLevel, "Auto-resolved stale alerts", 1},
		{zerolog.DebugLevel, "Cleaned stale entries from alert tracking maps", 1},
	}

	for _, held := range diagnostics {
		t.Run(held.message, func(t *testing.T) {
			m := newTestManager(t)
			now := time.Now()
			old := now.Add(-StaleTrackingThreshold - time.Hour)
			staleIDs := []string{"stale-a", "stale-b"}
			const liveID = "still-evaluated"
			m.mu.Lock()
			for _, id := range staleIDs {
				m.activeAlerts[id] = &Alert{ID: id, ResourceID: id, StartTime: old, LastSeen: old}
			}
			m.activeAlerts[liveID] = &Alert{
				ID: liveID, ResourceID: liveID, StartTime: old, LastSeen: old,
				MetricStatus: &models.MetricAlertStatus{Phase: models.MetricAlertPhaseLatched, ObservedAt: now},
			}
			m.mu.Unlock()

			resolutions := make(chan *ResolvedAlert, 3)
			m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolutions <- alert })

			peer := platformConnectionSnapshot("unrelated-cleanup", "Unrelated connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			count := captureTestLogs(t)
			release := make(chan struct{})
			entered := make(chan struct{}, 1)
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == held.level && message == held.message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			cleanupDone := make(chan struct{})
			var peerDone chan struct{}
			go func() {
				defer close(cleanupDone)
				m.cleanupStaleMaps()
			}()
			defer func() {
				close(release)
				<-cleanupDone
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				for _, diagnostic := range diagnostics {
					if got := count(diagnostic.level, diagnostic.message); got != diagnostic.count {
						t.Errorf("%q logged %d times, want %d", diagnostic.message, got, diagnostic.count)
					}
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup never reached the selected diagnostic")
			}

			type observation struct {
				active   []Alert
				resolved []models.ResolvedAlert
			}
			result := make(chan observation, 1)
			peerDone = make(chan struct{})
			go func() {
				defer close(peerDone)
				m.CheckConnection(peer)
				result <- observation{m.GetActiveAlerts(), m.GetRecentlyResolved()}
			}()
			select {
			case got := <-result:
				active := make(map[string]bool)
				for _, alert := range got.active {
					active[alert.ResourceID] = true
				}
				if len(got.active) != 2 || !active[liveID] || !active[peer.ID] {
					t.Errorf("active resources = %v, want only the still-evaluated and newly fired peer alerts", active)
				}
				resolved := make(map[string]bool)
				for _, alert := range got.resolved {
					resolved[alert.ID] = alert.StartTime.Equal(old)
				}
				if len(got.resolved) != 2 || !resolved[staleIDs[0]] || !resolved[staleIDs[1]] {
					t.Errorf("recent resolutions = %v, want both original stale occurrences", resolved)
				}
			case <-time.After(time.Second):
				t.Fatal("unrelated evaluation and alert reads stalled behind hourly cleanup logging")
			}

			dispatched := make(map[string]bool)
			deadline := time.After(time.Second)
			for range staleIDs {
				select {
				case alert := <-resolutions:
					dispatched[alert.ID] = alert.StartTime.Equal(old)
				case <-deadline:
					t.Fatal("stale resolution callbacks did not run while diagnostics were held")
				}
			}
			if !dispatched[staleIDs[0]] || !dispatched[staleIDs[1]] {
				t.Errorf("resolution callbacks = %v, want both original stale occurrences", dispatched)
			}
		})
	}
}
