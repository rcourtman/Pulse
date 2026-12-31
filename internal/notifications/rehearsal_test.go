package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func openRehearsalManager(t *testing.T, dir, receiver string) *NotificationManager {
	t.Helper()
	m := NewNotificationManagerWithDataDir("", dir)
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.SetGroupingConfig(false, 0, false, false)
	m.SetNotifyOnResolve(true)
	if receiver != "" {
		m.AddWebhook(WebhookConfig{ID: "rehearsal-receiver", Name: "Local receiver", URL: receiver, Enabled: true, Service: "generic"})
	}
	t.Cleanup(m.Stop)
	return m
}

func TestDeliveryRehearsalRealQueueAndRecoverySurviveRestart(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	bodies := make(chan []byte, 4)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		requests.Add(1)
		bodies <- body
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	dir := t.TempDir()
	m := openRehearsalManager(t, dir, server.URL)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning, Tags: []string{"production"}}
	run, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Equal(t, input.ID, run.ID)
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "passed"
	}, 10*time.Second, 10*time.Millisecond)
	require.Contains(t, string(<-bodies), "Delivery rehearsal")
	require.Equal(t, int32(1), requests.Load())
	_, err = m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Equal(t, int32(1), requests.Load(), "idempotent POST must not send again")
	log, err := m.GetDeliveryLog(time.Now().Add(-time.Minute), 20)
	require.NoError(t, err)
	require.Len(t, log, 1)
	require.Equal(t, DeliveryOutcomeSent, log[0].Outcome)
	require.Equal(t, []string{"delivery-rehearsal:" + input.ID}, log[0].AlertIDs)
	m.Stop()
	m = openRehearsalManager(t, dir, server.URL)
	run, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.NotNil(t, run.RecoveredAt)
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Recovery.Status == "passed"
	}, 10*time.Second, 10*time.Millisecond)
	require.Contains(t, string(<-bodies), "Delivery rehearsal")
	_, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, int32(2), requests.Load(), "repeated recovery must not send again")
	encoded, err := json.Marshal(run)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), server.URL)
	require.NotContains(t, string(encoded), "metadata")
	require.NotContains(t, string(encoded), "owner")
}

func TestDeliveryRehearsalUsesStableDiagnosticAliasForSavedEmail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := openRehearsalManager(t, dir, "")
	// No provider send: the configured address is on a disabled destination.
	require.NoError(t, m.SetEmailConfig(EmailConfig{To: []string{"alerts@example.invalid"}}))
	saved := m.GetEmailConfig()
	raw := notificationDestinationIDForJob(notificationDeliveryJob{Type: "email", EmailConfig: &saved})
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	run, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Len(t, run.Destinations, 1)
	got := run.Destinations[0]
	require.Contains(t, got.ID, destinationAliasPrefix)
	require.NotEqual(t, raw, got.ID)
	require.Equal(t, "suppressed", got.Firing.Status)

	q := m.GetQueue()
	q.mu.RLock()
	stored, err := q.readRehearsalLocked(input.ID)
	q.mu.RUnlock()
	require.NoError(t, err)
	require.Equal(t, raw, stored.Destinations[0].ID, "readback must not replace the rehearsal's join ID")
	m.Stop()

	m = openRehearsalManager(t, dir, "")
	runs, err := m.ListDeliveryRehearsals()
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, []RehearsalDestination{got}, runs[0].Destinations)
	stats, err := m.GetQueueStats()
	require.NoError(t, err)
	require.Zero(t, stats["pending"]+stats["sending"]+stats["sent"])
}

func TestDeliveryRehearsalKeepsMixedDestinationOutcomesSeparate(t *testing.T) {
	t.Parallel()
	var accepted, rejected atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reject" {
			rejected.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		accepted.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), "")
	for _, hook := range []WebhookConfig{
		{ID: "accepted", Name: "Accepted", URL: server.URL + "/accept", Enabled: true, Service: "generic"},
		{ID: "rejected", Name: "Rejected", URL: server.URL + "/reject", Enabled: true, Service: "generic"},
		{ID: "filtered", Name: "Filtered", URL: server.URL + "/filtered", Enabled: true, Service: "generic", MinimumSeverity: "critical"},
	} {
		m.AddWebhook(hook)
	}
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	var run *DeliveryRehearsal
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && len(run.Destinations) == 3 && run.Destinations[0].Firing.Status == "passed" && run.Destinations[1].Firing.Status == "failed" && run.Destinations[2].Firing.Status == "suppressed"
	}, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, "severity", run.Destinations[2].Firing.Reason)
	m.AddWebhook(WebhookConfig{ID: "late", Name: "Added after firing", URL: server.URL + "/late", Enabled: true, Service: "generic"})
	_, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && len(run.Destinations) == 4 && run.Destinations[0].Recovery.Status == "passed" && run.Destinations[1].Recovery.Status == "suppressed" && run.Destinations[2].Recovery.Status == "suppressed" && run.Destinations[3].Recovery.Status == "suppressed"
	}, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(2), accepted.Load(), "only an accepted firing authorizes recovery")
	require.Equal(t, int32(1), rejected.Load())
	require.Equal(t, "suppressed", run.Destinations[3].Firing.Status)
	require.Equal(t, "added_after_firing", run.Destinations[3].Firing.Reason)
}

func TestDeliveryRehearsalReportsRealSuppressionAndDeferral(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"paused", "severity", "warning-only", "tags", "grouping", "quiet-hours", "recovery-disabled", "no-destinations"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusAccepted) }))
			defer server.Close()
			url := server.URL
			if scenario == "no-destinations" {
				url = ""
			}
			m := openRehearsalManager(t, t.TempDir(), url)
			if scenario == "paused" {
				m.SetEnabled(false)
			}
			if scenario == "severity" || scenario == "warning-only" || scenario == "tags" {
				hook := m.GetWebhooks()[0]
				if scenario == "severity" {
					hook.MinimumSeverity = "critical"
				} else if scenario == "warning-only" {
					hook.MinimumSeverity = "warning-only"
				} else {
					hook.TagFilter = []string{"other"}
				}
				require.NoError(t, m.UpdateWebhook(hook.ID, hook))
			}
			if scenario == "grouping" {
				m.SetGroupingConfig(true, 600, false, false)
			}
			if scenario == "quiet-hours" {
				m.SetQuietHoursPolicyProvider(func() func(*alerts.Alert, time.Time) *time.Time {
					return func(*alerts.Alert, time.Time) *time.Time { at := time.Now().Add(time.Hour); return &at }
				})
			}
			if scenario == "recovery-disabled" {
				m.SetNotifyOnResolve(false)
			}
			input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
			if scenario == "warning-only" {
				input.Level = alerts.AlertLevelCritical
			}
			run, err := m.StartDeliveryRehearsal(input)
			require.NoError(t, err)
			switch scenario {
			case "warning-only":
				require.Equal(t, "suppressed", run.Destinations[0].Firing.Status)
				require.Equal(t, "severity", run.Destinations[0].Firing.Reason)
				require.Equal(t, "This destination receives warning alerts only.", run.Destinations[0].Firing.Message)
			case "paused":
				require.Equal(t, "suppressed", run.Policy.Status)
				require.Equal(t, "notifications_disabled", run.Destinations[0].Firing.Reason)
			case "severity", "tags":
				require.Equal(t, "suppressed", run.Destinations[0].Firing.Status)
				require.Equal(t, scenario, run.Destinations[0].Firing.Reason)
			case "grouping", "quiet-hours":
				require.Equal(t, "deferred", run.Destinations[0].Firing.Status)
				require.NotNil(t, run.Destinations[0].Firing.NextAt)
			case "no-destinations":
				require.Empty(t, run.Destinations)
			case "recovery-disabled":
				require.Eventually(t, func() bool {
					run, err = m.GetDeliveryRehearsal(input.ID)
					return err == nil && run.Destinations[0].Firing.Status == "passed"
				}, 10*time.Second, 10*time.Millisecond)
			}
			run, err = m.RecoverDeliveryRehearsal(input.ID)
			require.NoError(t, err)
			if len(run.Destinations) > 0 {
				require.Equal(t, "suppressed", run.Destinations[0].Recovery.Status)
			}
			if scenario != "recovery-disabled" {
				require.Zero(t, requests.Load(), "suppression must not contact a receiver")
			}
		})
	}
}

func TestDeliveryRehearsalReportsTerminalFailureAndDoesNotInventRecovery(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "receiver-secret-must-not-be-returned")
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	var run *DeliveryRehearsal
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "failed" &&
			run.Destinations[0].Firing.FailureClass == "rejected"
	}, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(1), requests.Load())
	require.Equal(t, 1, run.Destinations[0].Firing.Attempts)
	require.Equal(t, "Check the error in Recent delivery activity.", run.Destinations[0].Firing.Message)
	refusal := run.Destinations[0].Firing.Diagnostic
	require.Contains(t, refusal, "HTTP 400")
	require.NotContains(t, refusal, "process queued")
	require.NotContains(t, run.Destinations[0].Firing.Message, "process queued")
	encoded, _ := json.Marshal(run)
	require.NotContains(t, string(encoded), "receiver-secret")
	run, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", run.Destinations[0].Firing.Status, "finishing must retain an actual provider failure")
	require.Equal(t, refusal, run.Destinations[0].Firing.Diagnostic)
	require.Equal(t, "Check the error in Recent delivery activity.", run.Destinations[0].Firing.Message)
	require.Equal(t, "suppressed", run.Destinations[0].Recovery.Status)
	require.Equal(t, int32(1), requests.Load())
}

func TestDeliveryRehearsalRefusedRetryDoesNotRuleOutFirstDelivery(t *testing.T) {
	t.Parallel()
	var requests, accepted atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
				return
			}
			accepted.Add(1)
			// The receiver kept the message but never sent a reply.
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	m.GetQueue().processorTicker.Reset(25 * time.Millisecond)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	var run *DeliveryRehearsal
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "failed" &&
			run.Destinations[0].Firing.FailureClass == "rejected"
	}, 15*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(2), requests.Load())
	require.Equal(t, int32(1), accepted.Load())
	firing := run.Destinations[0].Firing
	require.Equal(t, 2, firing.Attempts)
	require.Contains(t, firing.Diagnostic, "HTTP 400")
	require.NotContains(t, firing.Diagnostic, "process queued")
	require.Equal(t, "Check for the message before retrying.", firing.Message)

	run, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, firing.Message, run.Destinations[0].Firing.Message)
	require.Equal(t, "suppressed", run.Destinations[0].Recovery.Status)
	require.Equal(t, int32(2), requests.Load())
}

func TestRehearsalKeepsTheInterruptedReplyAfterRecovery(t *testing.T) {
	t.Parallel()
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		run, err := m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "deferred" &&
			run.Destinations[0].Firing.FailureClass == "connectivity"
	}, 10*time.Second, 10*time.Millisecond)
	before, err := m.GetDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, "Check the alert before sending recovery.", before.Destinations[0].Recovery.Message)
	run, err := m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, "suppressed", run.Destinations[0].Firing.Status)
	require.Equal(t, "interrupted", run.Destinations[0].Firing.ConnectionIssue)
	require.Empty(t, run.Destinations[0].Recovery.ConnectionIssue)
	require.Equal(t, "firing_not_delivered", run.Destinations[0].Recovery.Reason)
	require.Equal(t, "No recovery sent. Pulse couldn't confirm the alert arrived.", run.Destinations[0].Recovery.Message)
}

func TestEmailRefusalDisconnectFinishesRehearsalBeforeRetry(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"banned@example.test", "ops@example.test"}
	m := openRehearsalManager(t, t.TempDir(), "")
	require.NoError(t, m.SetEmailConfig(cfg))
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		log, err := m.GetDeliveryLog(time.Time{}, 2)
		return err == nil && len(log) == 1
	}, 4*time.Second, 5*time.Millisecond)
	run, err := m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Len(t, run.Destinations, 1)
	dest := run.Destinations[0]
	require.Equal(t, "recipient", dest.Firing.EmailRefusal)
	require.Equal(t, "connectivity", dest.Firing.FailureClass)
	require.Equal(t, "interrupted", dest.Firing.ConnectionIssue)
	require.Equal(t, 1, dest.Firing.Attempts)
	require.Equal(t, "suppressed", dest.Recovery.Status)
	require.Equal(t, "No alert email was accepted.", dest.Recovery.Message)
	require.Empty(t, accepted)
}

func TestRehearsalKeepsTheRefusedSenderAfterFinish(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.From = "refused@example.test"
	cfg.To = []string{"ops@example.test"}
	m := openRehearsalManager(t, t.TempDir(), "")
	require.NoError(t, m.SetEmailConfig(cfg))
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	awaitQueueIdle(t, m.GetQueue())
	run, err := m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Len(t, run.Destinations, 1)
	dest := run.Destinations[0]
	require.Equal(t, "failed", dest.Firing.Status)
	require.Equal(t, "rejected", dest.Firing.FailureClass)
	require.Equal(t, 1, dest.Firing.Attempts)
	body, err := json.Marshal(dest.Firing)
	require.NoError(t, err)
	require.Contains(t, string(body), `"emailRefusal":"sender"`)
	require.Contains(t, dest.Firing.Diagnostic, "MAIL FROM failed: 550")
	require.NotContains(t, dest.Firing.Diagnostic, "process queued")
	require.NotContains(t, dest.Firing.Diagnostic, "email failed after")
	require.Equal(t, "suppressed", dest.Recovery.Status)
	require.Equal(t, "No alert email was accepted.", dest.Recovery.Message)
	require.Empty(t, accepted)
}

func TestRehearsalReportsRefusedAddressesAndKeepsRecoveryAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	m := openRehearsalManager(t, dir, "")
	require.NoError(t, m.SetEmailConfig(cfg))
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	awaitQueueIdle(t, m.GetQueue())
	require.Len(t, accepted, 1)
	m.Stop()

	m = openRehearsalManager(t, dir, "")
	require.NoError(t, m.SetEmailConfig(cfg))
	_, err = m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	awaitQueueIdle(t, m.GetQueue())
	require.Len(t, accepted, 2)
	run, err := m.GetDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Len(t, run.Destinations, 1)
	firing, recovery := run.Destinations[0].Firing, run.Destinations[0].Recovery
	require.Equal(t, "failed", firing.Status)
	require.Equal(t, "some_recipients_refused", firing.Reason)
	require.Contains(t, firing.Message, "Sent to some")
	require.Equal(t, "rejected", firing.FailureClass)
	require.Equal(t, 1, firing.Attempts)
	require.Equal(t, "passed", recovery.Status)
	require.Empty(t, recovery.FailureClass)
	require.Equal(t, 1, recovery.Attempts)
	report, err := json.Marshal(run)
	require.NoError(t, err)
	require.NotContains(t, string(report), "@example.test")
	require.NotContains(t, string(report), "emailRefusal")
}

func TestDeliveryRehearsalFinishCancelsOnlyThePendingRetry(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		run, err := m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "deferred" &&
			run.Destinations[0].Firing.FailureClass == "server_error"
	}, 10*time.Second, 10*time.Millisecond)

	run, err := m.RecoverDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	firing := run.Destinations[0].Firing
	require.Equal(t, "suppressed", firing.Status)
	require.Equal(t, "The rehearsal ended before the next retry.", firing.Message)
	require.Equal(t, "server_error", firing.FailureClass)
	require.Equal(t, 1, firing.Attempts)
	require.Equal(t, "suppressed", run.Destinations[0].Recovery.Status)
	require.Equal(t, int32(1), requests.Load())
}

func TestDeliveryRehearsalRetryUsesOrdinaryQueueAndKeepsAttemptEvidence(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	m.GetQueue().processorTicker.Reset(25 * time.Millisecond)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	var run *DeliveryRehearsal
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		// Retry scheduling is published before its audit row. Observe both
		// records before asserting the retained provider classification.
		return err == nil && run.Destinations[0].Firing.Attempts == 1 &&
			run.Destinations[0].Firing.Status == "deferred" &&
			run.Destinations[0].Firing.FailureClass == "server_error"
	}, 10*time.Second, 10*time.Millisecond)
	require.Equal(t, "server_error", run.Destinations[0].Firing.FailureClass)
	require.Equal(t, "Pulse will retry automatically.", run.Destinations[0].Firing.Message)
	require.Eventually(t, func() bool {
		run, err = m.GetDeliveryRehearsal(input.ID)
		return err == nil && run.Destinations[0].Firing.Status == "passed"
	}, 12*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(2), requests.Load())
	require.Equal(t, 2, run.Destinations[0].Firing.Attempts)
	log, err := m.GetDeliveryLog(time.Now().Add(-time.Minute), 20)
	require.NoError(t, err)
	require.Len(t, log, 2)
	require.Equal(t, DeliveryOutcomeSent, log[0].Outcome)
	require.Equal(t, DeliveryOutcomeRetry, log[1].Outcome)
}

func TestDeliveryRehearsalExpirationCancelsOwnedPendingWork(t *testing.T) {
	t.Parallel()
	m := openRehearsalManager(t, t.TempDir(), "https://example.invalid/hook")
	m.SetQuietHoursPolicyProvider(func() func(*alerts.Alert, time.Time) *time.Time {
		return func(*alerts.Alert, time.Time) *time.Time { at := time.Now().Add(time.Hour); return &at }
	})
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	q := m.GetQueue()
	_, err = q.db.Exec(`UPDATE notification_rehearsals SET created_at=? WHERE id=?`, time.Now().Add(-8*24*time.Hour).Unix(), input.ID)
	require.NoError(t, err)
	require.NoError(t, q.expireRehearsals())
	_, err = m.GetDeliveryRehearsal(input.ID)
	require.ErrorIs(t, err, ErrRehearsalNotFound)
	rows := quietReplayRows(t, q)
	require.Len(t, rows, 1)
	require.Equal(t, QueueStatusCancelled, rows[0].Status)
}

func TestDeliveryRehearsalNeverUsesDirectQueueFailureFallback(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusAccepted) }))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	_, err := m.GetQueue().db.Exec(`CREATE TRIGGER refuse_rehearsal_enqueue BEFORE INSERT ON notification_queue BEGIN SELECT RAISE(ABORT,'test queue write failure'); END`)
	require.NoError(t, err)
	run, err := m.StartDeliveryRehearsal(RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning})
	require.NoError(t, err)
	require.Equal(t, "unavailable", run.Policy.Status)
	require.Equal(t, "unavailable", run.Destinations[0].Firing.Status)
	require.Zero(t, requests.Load())
}

func TestDeliveryRehearsalEvidenceFailureFencesAdmission(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(http.StatusAccepted) }))
	defer server.Close()
	m := openRehearsalManager(t, t.TempDir(), server.URL)
	_, err := m.GetQueue().db.Exec(`CREATE TRIGGER refuse_rehearsal_evidence BEFORE UPDATE ON notification_rehearsals BEGIN SELECT RAISE(ABORT,'test evidence write failure'); END`)
	require.NoError(t, err)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err = m.StartDeliveryRehearsal(input)
	require.Error(t, err)
	_, err = m.GetDeliveryRehearsal(input.ID)
	require.Error(t, err, "stale admission evidence must never be published as current")
	_, err = m.StartDeliveryRehearsal(input)
	require.Error(t, err, "an uncertain request must never be resent")
	require.Empty(t, quietReplayRows(t, m.GetQueue()))
	require.Zero(t, requests.Load())
}

func TestDeliveryRehearsalInterruptedPartialAdmissionIsPerDestination(t *testing.T) {
	t.Parallel()
	m := openRehearsalManager(t, t.TempDir(), "https://example.invalid/one")
	m.AddWebhook(WebhookConfig{ID: "second", Name: "Second", URL: "https://example.invalid/two", Enabled: true, Service: "generic"})
	m.SetQuietHoursPolicyProvider(func() func(*alerts.Alert, time.Time) *time.Time {
		return func(*alerts.Alert, time.Time) *time.Time { at := time.Now().Add(time.Hour); return &at }
	})
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	q := m.GetQueue()
	rows := quietReplayRows(t, q)
	require.Len(t, rows, 2)
	job, err := retainedDeliveryJob(rows[0].Type, rows[0].Config)
	require.NoError(t, err)
	missingDestination := notificationDestinationIDForJob(job)
	q.mu.Lock()
	_, err = q.db.Exec(`DELETE FROM notification_queue WHERE id=?`, rows[0].ID)
	require.NoError(t, err)
	saved, err := q.readRehearsalLocked(input.ID)
	require.NoError(t, err)
	saved.Owner = "previous-process"
	require.NoError(t, q.writeRehearsalLocked(saved))
	q.mu.Unlock()
	run, err := m.GetDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, "unavailable", run.Policy.Status)
	for _, destination := range run.Destinations {
		if destination.ID == missingDestination {
			require.Equal(t, "unavailable", destination.Firing.Status)
		} else {
			require.Equal(t, "deferred", destination.Firing.Status, "retained work keeps its actual queue evidence")
		}
	}
}

func TestDeliveryRehearsalRetainsDestinationsAfterCheckpointEvidenceFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := openRehearsalManager(t, dir, "https://example.invalid/one")
	m.SetGroupingConfig(true, 600, false, false)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	m.AddWebhook(WebhookConfig{ID: "added-during-group", Name: "Added while grouping", URL: "https://example.invalid/two", Enabled: true, Service: "generic"})
	_, err = m.GetQueue().db.Exec(`CREATE TRIGGER refuse_checkpoint_evidence BEFORE UPDATE ON notification_rehearsals BEGIN SELECT RAISE(ABORT,'test report write failure'); END`)
	require.NoError(t, err)
	m.Stop()
	m = openRehearsalManager(t, dir, "https://example.invalid/one")
	m.AddWebhook(WebhookConfig{ID: "added-during-group", Name: "Added while grouping", URL: "https://example.invalid/two", Enabled: true, Service: "generic"})
	rows := quietReplayRows(t, m.GetQueue())
	require.Len(t, rows, 2, "the real shutdown checkpoint retained both destination jobs")
	run, err := m.GetDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Len(t, run.Destinations, 2, "a failed report write must never hide retained queue evidence")
	require.Equal(t, "webhook:added-during-group", run.Destinations[1].ID)
	require.Equal(t, "Added while grouping", run.Destinations[1].Name)
	require.NotEqual(t, "passed", run.Destinations[1].Firing.Status, "a checkpoint does not establish provider acceptance")
}

func TestDeliveryRehearsalCheckpointAndMessageIsolation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := openRehearsalManager(t, dir, "https://example.invalid/hook")
	m.SetGroupingConfig(true, 600, false, false)
	input := RehearsalRequest{ID: uuid.NewString(), Level: alerts.AlertLevelWarning}
	_, err := m.StartDeliveryRehearsal(input)
	require.NoError(t, err)
	m.SendAlert(&alerts.Alert{ID: "ordinary", Type: "cpu", ResourceName: "Real guest", Level: alerts.AlertLevelWarning, StartTime: time.Now()})
	m.Stop()
	m = openRehearsalManager(t, dir, "https://example.invalid/hook")
	run, err := m.GetDeliveryRehearsal(input.ID)
	require.NoError(t, err)
	require.Equal(t, "deferred", run.Destinations[0].Firing.Status)
	rows := quietReplayRows(t, m.GetQueue())
	require.Len(t, rows, 2)
	for _, row := range rows {
		require.Len(t, row.Alerts, 1, "rehearsal must never share an incident message")
	}
	other := input
	other.ID = uuid.NewString()
	_, err = m.StartDeliveryRehearsal(other)
	require.ErrorIs(t, err, ErrRehearsalConflict)
}
