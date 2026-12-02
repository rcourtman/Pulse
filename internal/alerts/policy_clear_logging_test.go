package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestPollPolicyClearLeavesAlertReadsAvailableDuringDiagnostics(t *testing.T) {
	pbs := models.PBSInstance{ID: "policy-pbs", Name: "policy PBS"}
	storage := models.Storage{ID: "policy-storage", AliasIDs: []string{"policy-alias"}, Name: "policy storage"}
	pbsKeys := []string{
		canonicalMetricStateID(pbs.ID, "cpu"),
		canonicalMetricStateID(pbs.ID, "memory"),
		canonicalConnectivityStateID(pbs.ID),
	}
	storageKeys := []string{
		canonicalMetricStateID(storage.ID, "usage"),
		canonicalConnectivityStateID(storage.ID),
		canonicalMetricStateID(storage.AliasIDs[0], "usage"),
		canonicalConnectivityStateID(storage.AliasIDs[0]),
	}
	tests := []struct {
		name       string
		configure  func(*AlertConfig)
		check      func(*Manager)
		keys       []string
		level      zerolog.Level
		firstLog   string
		firstCount int
	}{
		{"pbs type disabled", func(cfg *AlertConfig) { cfg.DisableAllPBS = true },
			func(m *Manager) { m.CheckPBS(pbs) }, pbsKeys, zerolog.InfoLevel,
			"Cleared CPU alert - all PBS alerts disabled", 1},
		{"pbs instance disabled", func(cfg *AlertConfig) { cfg.Overrides[pbs.ID] = ThresholdConfig{Disabled: true} },
			func(m *Manager) { m.CheckPBS(pbs) }, pbsKeys, zerolog.DebugLevel,
			"Cleared CPU alert - PBS has alerts disabled", 1},
		{"storage type disabled including aliases", func(cfg *AlertConfig) { cfg.DisableAllStorage = true },
			func(m *Manager) { m.CheckStorage(storage) }, storageKeys, zerolog.InfoLevel,
			"Cleared usage alert - all storage alerts disabled", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManager(t)
			const unrelatedID = "unrelated-alert"
			m.mu.Lock()
			tt.configure(&m.config)
			for _, key := range tt.keys {
				m.activeAlerts[key] = &Alert{ID: key, StartTime: time.Now()}
			}
			m.activeAlerts[unrelatedID] = &Alert{ID: unrelatedID, StartTime: time.Now()}
			m.mu.Unlock()

			count := captureTestLogs(t)
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == tt.level && message == tt.firstLog {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			checkDone := make(chan struct{})
			var readFinished chan struct{}
			go func() {
				defer close(checkDone)
				tt.check(m)
			}()
			unblock := sync.OnceFunc(func() {
				close(release)
				<-checkDone
				if readFinished != nil {
					<-readFinished
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
			})
			defer unblock()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("policy cleanup did not reach the diagnostic")
			}

			type observed struct {
				active   []Alert
				resolved []models.ResolvedAlert
			}
			readDone := make(chan observed, 1)
			readFinished = make(chan struct{})
			go func() {
				defer close(readFinished)
				readDone <- observed{m.GetActiveAlerts(), m.GetRecentlyResolved()}
			}()
			select {
			case state := <-readDone:
				if len(state.active) != 1 || state.active[0].ID != unrelatedID {
					t.Errorf("expected only unrelated alert to remain, got %d active alerts", len(state.active))
				}
				resolved := make(map[string]bool)
				for _, row := range state.resolved {
					resolved[row.ID] = true
				}
				if len(resolved) != len(tt.keys) {
					t.Errorf("expected %d resolved alerts, got %d", len(tt.keys), len(resolved))
				}
				for _, key := range tt.keys {
					if !resolved[key] {
						t.Errorf("missing resolved alert %q", key)
					}
				}
			case <-time.After(time.Second):
				t.Fatal("shared alert reads stalled behind a policy cleanup log")
			}

			unblock()
			if got := count(tt.level, tt.firstLog); got != tt.firstCount {
				t.Errorf("diagnostic logged %d times, want %d", got, tt.firstCount)
			}
			// Once resolved, another check of the same policy must not log a new clear.
			tt.check(m)
			if got := count(tt.level, tt.firstLog); got != tt.firstCount {
				t.Errorf("absent alerts generated another diagnostic: got %d, want %d", got, tt.firstCount)
			}
		})
	}
}
