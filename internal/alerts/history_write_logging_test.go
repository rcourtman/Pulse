package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
)

func TestAlertHistoryWriteDiagnosticDoesNotHoldManagerLock(t *testing.T) {
	const target, peer = "history-target", "history-peer"
	const appended, updated = "added alert to history", "updated existing alert history occurrence"
	for _, tc := range []struct {
		name, diagnostic string
		historyRows      int
		historyCallbacks int
		level            AlertLevel
	}{
		{"metric", appended, 1, 1, AlertLevelCritical},
		{"lifecycle", appended, 1, 1, AlertLevelWarning},
		{"stateful", appended, 1, 1, AlertLevelWarning},
		{"stateful transition", appended, 2, 1, AlertLevelCritical},
		{"system", appended, 1, 1, AlertLevelWarning},
		{"system merged history row", updated, 1, 0, AlertLevelWarning},
		{"unified provider incident", appended, 1, 1, AlertLevelWarning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
			metric := func(id string) func() {
				spec, err := buildCanonicalMetricSpec(id, id, unifiedresources.ResourceTypeAgent, "cpu", threshold)
				if err != nil {
					t.Fatal(err)
				}
				return func() { m.checkMetricWithCanonicalSpec(spec, id, "", "", "agent", 95, threshold, nil) }
			}
			firePeer := metric(peer)
			isTarget := func(a Alert) bool {
				return a.ResourceID == target || a.ResourceID == "storage:"+target || a.ID == SystemAlertID(target)
			}
			var fireTarget func()
			switch tc.name {
			case "metric":
				fireTarget = metric(target)
			case "lifecycle", "stateful", "stateful transition":
				const key = "history-log"
				spec, err := buildCanonicalDiscreteStateSpec(target, target, unifiedresources.ResourceTypeAgent, AlertLevelWarning, 1, false, key, []string{"bad"})
				if err != nil {
					t.Fatal(err)
				}
				alertID := canonicalDiscreteStateStateID(target, key)
				evidence := alertspecs.AlertEvidence{
					ObservedAt:    time.Now().Add(-time.Second),
					DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: key, Observed: "bad"},
				}
				if tc.name == "lifecycle" {
					fireTarget = func() {
						m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
							Spec: spec, Evidence: evidence, AlertID: alertID, AlertType: key, ResourceID: target, AddToHistory: true,
						})
					}
				} else {
					fireTarget = func() {
						m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
							Spec: spec, Evidence: evidence, AlertID: alertID, AlertType: key, ResourceID: target,
							AddToHistory: true, AddToHistoryOnSeverityChange: true, NotifyOnSeverityChange: true,
						})
					}
					if tc.name == "stateful transition" {
						fireTarget() // Seed the warning before attaching the sink and callbacks.
						spec.Severity = alertspecs.AlertSeverityCritical
						evidence.ObservedAt = evidence.ObservedAt.Add(time.Millisecond)
					}
				}
			case "system", "system merged history row":
				if tc.name == "system merged history row" {
					// Seed fallback history without a live incident, as can happen
					// when history survives a restart without active state.
					m.historyManager.AddAlert(Alert{ID: SystemAlertID(target), Type: target, Message: "old"})
				}
				fireTarget = func() {
					m.RaiseSystemAlert(SystemAlertInput{Type: target, Level: AlertLevelWarning, Message: target})
				}
			case "unified provider incident":
				fireTarget = func() {
					m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{{
						ID: "storage:" + target, Type: unifiedresources.ResourceTypeStorage, Name: target,
						Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
						Storage: &unifiedresources.StorageMeta{Platform: "truenas", Topology: "pool", IsZFS: true},
						Incidents: []unifiedresources.ResourceIncident{{
							Provider: "truenas", NativeID: target, Code: "truenas_volume_status", Severity: storagehealth.RiskWarning, Summary: "Pool is degraded",
						}},
					}})
				}
			}

			var targetHistoryCallbacks atomic.Int32
			m.OnAlertHistory(func(a Alert) {
				if isTarget(a) {
					targetHistoryCallbacks.Add(1)
				}
			})
			delivery := make(chan Alert, 4)
			m.SetAlertCallback(func(a *Alert) { delivery <- *a })
			count := captureTestLogs(t)
			entered, release := make(chan struct{}), make(chan struct{})
			var held atomic.Bool
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == zerolog.DebugLevel && message == tc.diagnostic && held.CompareAndSwap(false, true) {
					close(entered)
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			targetDone := make(chan struct{})
			go func() { defer close(targetDone); fireTarget() }()
			var peerDone chan struct{}
			defer func() {
				close(release)
				<-targetDone
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				want := 1
				if tc.diagnostic == appended && peerDone != nil {
					want++ // The independent firing has an append diagnostic too.
				}
				if got := count(zerolog.DebugLevel, tc.diagnostic); got != want {
					t.Errorf("history diagnostics = %d, want %d", got, want)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("target did not reach the held history diagnostic")
			}

			peerDone = make(chan struct{})
			go func() { defer close(peerDone); firePeer() }()
			select {
			case <-peerDone:
			case <-time.After(time.Second):
				t.Fatal("peer evaluation blocked behind target history diagnostic")
			}

			var activeTarget, activePeer bool
			for _, a := range m.GetActiveAlerts() {
				activeTarget = activeTarget || isTarget(a) && a.Level == tc.level
				activePeer = activePeer || a.ResourceID == peer
			}
			if !activeTarget || !activePeer {
				t.Errorf("live alert state while log was held: target at expected level=%v, peer=%v", activeTarget, activePeer)
			}
			var rows int
			for _, a := range m.historyManager.GetAllHistory(0) {
				if isTarget(a) {
					rows++
					if tc.diagnostic == updated && a.Message != target {
						t.Errorf("merged history still holds the previous message %q", a.Message)
					}
				}
			}
			if rows != tc.historyRows || int(targetHistoryCallbacks.Load()) != tc.historyCallbacks {
				t.Errorf("target rows/callbacks while log held = %d/%d, want %d/%d", rows, targetHistoryCallbacks.Load(), tc.historyRows, tc.historyCallbacks)
			}
			fired := make(map[string]int)
			for range 2 {
				select {
				case a := <-delivery:
					if isTarget(a) && a.Level == tc.level {
						fired[target]++
					} else if a.ResourceID == peer {
						fired[peer]++
					}
				case <-time.After(time.Second):
					t.Fatal("alert did not reach notification callback while history diagnostic was held")
				}
			}
			if fired[target] != 1 || fired[peer] != 1 {
				t.Errorf("unexpected notification admissions: %v", fired)
			}
		})
	}
}
