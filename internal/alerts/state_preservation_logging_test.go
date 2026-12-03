package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
)

func TestFiringAlertStatePreservationDoesNotBlockPeerEvaluation(t *testing.T) {
	for _, name := range []string{"lifecycle", "stateful"} {
		t.Run(name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			const resourceID, stateKey = "firing-fixture", "fixture-state"
			spec, err := buildCanonicalDiscreteStateSpec(resourceID, "Firing fixture", unifiedresources.ResourceTypeAgent, AlertLevelWarning, 1, false, stateKey, []string{"bad"})
			if err != nil {
				t.Fatal(err)
			}
			alertID := canonicalDiscreteStateStateID(resourceID, stateKey)
			start := time.Now().Add(-time.Second)
			refresh := start.Add(time.Millisecond)
			evaluate := func(at time.Time) (alertspecs.EvaluationResult, bool) {
				evidence := alertspecs.AlertEvidence{
					ObservedAt:    at,
					DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: stateKey, Observed: "bad"},
				}
				if name == "stateful" {
					return m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
						Spec: spec, Evidence: evidence, AlertID: alertID, AlertType: stateKey,
						ResourceID: resourceID, ResourceName: "Firing fixture",
					})
				}
				return m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
					Spec: spec, Evidence: evidence, AlertID: alertID, AlertType: stateKey,
					ResourceID: resourceID, ResourceName: "Firing fixture",
				})
			}
			if got, ok := evaluate(start); !ok || got.State.State != alertspecs.AlertStateFiring {
				t.Fatalf("fixture did not fire: %+v, %v", got.State, ok)
			}
			if err := m.AcknowledgeAlert(alertID, "fixture-operator"); err != nil {
				t.Fatal(err)
			}
			first := m.GetActiveAlerts()
			if len(first) != 1 || first[0].AckTime == nil || !first[0].StartTime.Equal(start) {
				t.Fatalf("fixture did not retain its original acknowledged occurrence: %+v", first)
			}
			peer := platformConnectionSnapshot("peer-fixture", "Peer fixture", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			const message = "Preserving alert state including StartTime"
			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.DebugLevel && msg == message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			targetDone := make(chan bool, 1)
			go func() {
				got, ok := evaluate(refresh)
				targetDone <- ok && got.State.State == alertspecs.AlertStateFiring && got.Transition == nil
			}()
			var peerDone chan []Alert
			defer func() {
				close(release)
				if !<-targetDone {
					t.Error("refresh was not the same firing occurrence")
				}
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.DebugLevel, message); got != 1 {
					t.Errorf("preservation diagnostics = %d, want 1", got)
				}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("refresh did not reach the preservation diagnostic")
			}

			peerDone = make(chan []Alert, 1)
			go func(done chan<- []Alert) {
				m.CheckConnection(peer)
				done <- m.GetActiveAlerts()
			}(peerDone)
			select {
			case active := <-peerDone:
				peerDone = nil
				var targetSeen, peerSeen bool
				for _, alert := range active {
					switch alert.ResourceID {
					case resourceID:
						targetSeen = alert.ID == first[0].ID && alert.StartTime.Equal(start) &&
							alert.LastSeen.Equal(refresh) && alert.Acknowledged &&
							alert.AckUser == first[0].AckUser && alert.AckTime != nil && alert.AckTime.Equal(*first[0].AckTime)
					case peer.ID:
						peerSeen = true
					}
				}
				if !targetSeen || !peerSeen {
					t.Errorf("while diagnostic held: refreshed acknowledged occurrence = %v, unrelated firing = %v; want both", targetSeen, peerSeen)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("peer alert evaluation could not finish while the preservation diagnostic was held")
			}
		})
	}
}
