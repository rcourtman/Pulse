package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
)

func TestCanonicalDiscreteDiagnosticsDoNotHoldAlertLock(t *testing.T) {
	const (
		invalidSpec = iota
		invalidEvidence
		refire
		rateLimit
		escalation
	)
	for _, tc := range []struct {
		name, message string
		stateful      bool
		level         zerolog.Level
		mode          int
	}{
		{"lifecycle invalid spec", "Skipping invalid canonical lifecycle evaluation", false, zerolog.WarnLevel, invalidSpec},
		{"lifecycle invalid evidence", "Skipping invalid canonical lifecycle evidence", false, zerolog.WarnLevel, invalidEvidence},
		{"lifecycle refire", "Alert re-fired within cooldown, reactivated without new history entry", false, zerolog.DebugLevel, refire},
		{"lifecycle rate limit", "Lifecycle alert notification suppressed due to rate limit", false, zerolog.DebugLevel, rateLimit},
		{"stateful invalid spec", "Skipping invalid canonical stateful evaluation", true, zerolog.WarnLevel, invalidSpec},
		{"stateful invalid evidence", "Skipping invalid canonical stateful evidence", true, zerolog.WarnLevel, invalidEvidence},
		{"stateful refire", "Stateful alert re-fired within cooldown, reactivated without new history entry", true, zerolog.DebugLevel, refire},
		{"stateful rate limit", "Stateful alert notification suppressed due to rate limit", true, zerolog.DebugLevel, rateLimit},
		{"stateful escalation rate limit", "Stateful escalation notification suppressed due to rate limit", true, zerolog.DebugLevel, escalation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := characterizationBaseConfig()
			cfg.Schedule.MaxAlertsHour = 1
			m := newCharacterizationManager(t, cfg)
			const resourceID, stateKey = "test-discrete", "test-state"
			spec, err := buildCanonicalDiscreteStateSpec(resourceID, "Test state", unifiedresources.ResourceTypeAgent, AlertLevelWarning, 1, false, stateKey, []string{"bad"})
			if err != nil {
				t.Fatal(err)
			}
			alertID := canonicalDiscreteStateStateID(resourceID, stateKey)
			trackingKey := canonicalTrackingKeyForSpec(spec, alertID)
			start := time.Now().Add(-time.Second)
			evidence := alertspecs.AlertEvidence{
				ObservedAt:    start,
				DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: stateKey, Observed: "bad"},
			}
			evaluate := func(spec alertspecs.ResourceAlertSpec, evidence alertspecs.AlertEvidence) (alertspecs.EvaluationResult, bool) {
				if tc.stateful {
					return m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
						Spec: spec, Evidence: evidence, AlertID: alertID,
						AlertType: stateKey, ResourceID: resourceID, ResourceName: "Test state",
						RateLimit: true, AddToHistory: true, NotifyOnSeverityChange: true,
					})
				}
				return m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
					Spec: spec, Evidence: evidence, AlertID: alertID,
					AlertType: stateKey, ResourceID: resourceID, ResourceName: "Test state",
					RateLimit: true, AddToHistory: true, NotifyOnSeverityChange: true,
				})
			}

			fired := make(chan struct{}, 2)
			m.SetAlertCallback(func(alert *Alert) {
				if alert.ResourceID == resourceID {
					fired <- struct{}{}
				}
			})
			switch tc.mode {
			case refire, escalation:
				if result, ok := evaluate(spec, evidence); !ok || result.State.State != alertspecs.AlertStateFiring {
					t.Fatal("fixture did not fire")
				}
				if tc.mode == escalation {
					spec.Severity = alertspecs.AlertSeverityCritical
					evidence.ObservedAt = start.Add(time.Millisecond)
					break
				}
				cleared := alertspecs.AlertEvidence{
					ObservedAt:    start.Add(time.Millisecond),
					DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: stateKey, Observed: "good"},
				}
				if result, ok := evaluate(spec, cleared); !ok || result.State.State != alertspecs.AlertStateClear {
					t.Fatal("fixture did not resolve")
				}
				evidence.ObservedAt = start.Add(2 * time.Millisecond)
			case rateLimit:
				m.mu.Lock()
				m.alertRateLimit[trackingKey] = []time.Time{start}
				m.mu.Unlock()
			case invalidSpec:
				spec.ConfirmationsRequired = -1
			case invalidEvidence:
				evidence.DiscreteState = nil
			}

			peer := platformConnectionSnapshot("unrelated-discrete", "Unrelated connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == tc.level && message == tc.message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			type evaluation struct {
				result alertspecs.EvaluationResult
				valid  bool
			}
			done := make(chan evaluation, 1)
			go func() {
				result, valid := evaluate(spec, evidence)
				done <- evaluation{result, valid}
			}()
			defer func() {
				close(release)
				got := <-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				wantFirings := 0
				if tc.mode == refire || tc.mode == escalation {
					wantFirings = 1 // The initial firing consumed the limit.
				}
				if len(fired) != wantFirings {
					t.Errorf("target firing callbacks = %d, want %d", len(fired), wantFirings)
				}
				if n := count(tc.level, tc.message); n != 1 {
					t.Errorf("diagnostic count = %d, want 1", n)
				}
				if valid := tc.level == zerolog.DebugLevel; got.valid != valid {
					t.Errorf("valid evaluation = %v, want %v", got.valid, valid)
				} else if valid && got.result.State.State != alertspecs.AlertStateFiring {
					t.Errorf("state = %q, want firing", got.result.State.State)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("evaluation did not reach the diagnostic sink")
			}
			type activeEvidence struct {
				peer   bool
				target *Alert
			}
			peerDone := make(chan activeEvidence, 1)
			go func() {
				m.CheckConnection(peer)
				var observed activeEvidence
				for _, active := range m.GetActiveAlerts() {
					switch active.ResourceID {
					case peer.ID:
						observed.peer = true
					case resourceID:
						observed.target = &active
					}
				}
				peerDone <- observed
			}()
			select {
			case observed := <-peerDone:
				if !observed.peer {
					t.Error("unrelated connection alert did not fire")
				}
				if wantActive := tc.level == zerolog.DebugLevel; (observed.target != nil) != wantActive {
					t.Errorf("target active = %v, want %v while diagnostic is blocked", observed.target != nil, wantActive)
				} else if tc.mode == refire && !observed.target.StartTime.Equal(start) {
					t.Errorf("refire start = %v, want original occurrence start %v", observed.target.StartTime, start)
				} else if tc.mode == escalation && observed.target.Level != AlertLevelCritical {
					t.Errorf("escalated alert level = %q, want critical", observed.target.Level)
				}
			case <-time.After(time.Second):
				t.Cleanup(func() { <-peerDone })
				t.Fatal("unrelated connection evaluation blocked behind the canonical alert diagnostic")
			}
		})
	}
}
