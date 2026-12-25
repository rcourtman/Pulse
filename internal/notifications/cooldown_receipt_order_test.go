package notifications

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestNotificationCooldownReceiptOrdering(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 10, 3, 1, 0, 0, 123, time.UTC)
	for _, tc := range []struct {
		name       string
		priorStart time.Time
		lateStart  time.Time
		lateSent   time.Time
	}{
		{"older_occurrence", start, start.Add(-time.Nanosecond), start.Add(3 * time.Minute)},
		{"unknown_legacy_occurrence", start, time.Time{}, start.Add(3 * time.Minute)},
		{"earlier_same_occurrence_completion", start, start, start.Add(time.Minute)},
		{"earlier_legacy_completion", time.Time{}, time.Time{}, start.Add(time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			t.Cleanup(m.Stop)
			m.SetCooldown(0) // No ordinary repeats for the delivered occurrence.
			m.SetGroupingConfig(true, 3600, false, false)
			current := &alerts.Alert{ID: "cpu-order", Level: alerts.AlertLevelCritical, StartTime: tc.priorStart}
			m.markAlertsNotified([]*alerts.Alert{current}, start.Add(2*time.Minute))
			m.mu.RLock()
			before := m.lastNotified[current.ID]
			m.mu.RUnlock()
			late := current.Clone()
			late.StartTime = tc.lateStart
			late.Level = alerts.AlertLevelWarning
			m.markAlertsNotified([]*alerts.Alert{nil, late}, tc.lateSent)
			m.mu.RLock()
			after := m.lastNotified[current.ID]
			m.mu.RUnlock()
			require.Equal(t, before, after, "late receipt replaced the current cooldown")
			m.SendAlert(current)
			m.mu.RLock()
			pending := len(m.pendingAlerts)
			m.mu.RUnlock()
			require.Zero(t, pending, "delivered current occurrence was admitted again")
		})
	}
}

var sendTimePattern = regexp.MustCompile(`"timestamp":\d+`)

func withoutSendTime(bodies []string) []string {
	out := make([]string, len(bodies))
	for i, body := range bodies {
		out[i] = sendTimePattern.ReplaceAllString(body, `"timestamp":0`)
	}
	return out
}

// Use the actual persistent sender and loopback receivers. When one receiver is
// slow, firings of a reusable ID can complete in reverse occurrence order; no fabricated
// successful-delivery marker or modified scheduling clock is needed here.
func TestLateFiringHTTPReceiptPreservesCurrentCooldown(t *testing.T) {
	t.Parallel()
	oldArrived := make(chan struct{}, 1)
	releaseOld := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(releaseOld) }) }
	var mu sync.Mutex
	var bodies, slowBodies []string
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read firing: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		slow := r.URL.Path == "/slow"
		mu.Lock()
		if slow {
			slowBodies = append(slowBodies, string(body))
		} else {
			bodies = append(bodies, string(body))
		}
		mu.Unlock()
		if slow && strings.Contains(string(body), "older firing") {
			select {
			case oldArrived <- struct{}{}:
			default:
			}
			select {
			case <-releaseOld:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	webhook := WebhookConfig{ID: "ops", URL: server.URL + "/hook", Enabled: true, Service: "generic"}
	m := NewNotificationManagerWithDeferredQueue("", dir)
	t.Cleanup(m.Stop)
	t.Cleanup(unblock) // Release an in-flight provider before waiting for shutdown.
	m.webhookClient = server.Client()
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.SetGroupingConfig(false, 0, false, false)
	m.SetCooldown(60)
	m.AddWebhook(webhook)
	m.AddWebhook(WebhookConfig{ID: "slow", URL: server.URL + "/slow", Enabled: true, Service: "generic"})
	queue := m.GetQueue()
	old := &alerts.Alert{ID: "recurring-cpu", ResourceName: "cpu-node", Type: "cpu",
		Level: alerts.AlertLevelCritical, Message: "older firing", StartTime: time.Now().UTC().Add(-time.Minute)}
	m.SendAlert(old)
	current := old.Clone()
	current.StartTime = time.Now().UTC()
	current.Level = alerts.AlertLevelWarning
	current.Message = "current warning firing"
	m.SendAlert(current)
	m.StartQueueProcessing()
	select {
	case <-oldArrived:
	case <-time.After(10 * time.Second):
		t.Fatal("old firing did not reach the HTTP receiver")
	}
	wait := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				t.Fatal("notification completion timed out")
			}
			time.Sleep(time.Millisecond)
		}
	}
	wait(func() bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.lastNotified[current.ID].alertStart.Equal(current.StartTime)
	})
	unblock()
	wait(func() bool {
		stats, err := queue.GetQueueStats()
		require.NoError(t, err)
		return stats["sent"] == 4
	})
	// Sending synchronously admits queue work unless the cooldown rejects it.
	// Assert admission itself, rather than hoping an excess send stays silent.
	m.SendAlert(current)
	stats, err := queue.GetQueueStats()
	require.NoError(t, err)
	require.Equal(t, map[string]int{"sent": 4}, stats, "late old completion admitted a duplicate current firing")
	// Old critical severity must not leak into the newer warning occurrence.
	current.Level = alerts.AlertLevelCritical
	current.Message = "current critical firing"
	m.SendAlert(current)
	wait(func() bool {
		stats, err := queue.GetQueueStats()
		require.NoError(t, err)
		return stats["sent"] == 6
	})
	mu.Lock()
	received := append([]string(nil), bodies...)
	slow := append([]string(nil), slowBodies...)
	mu.Unlock()
	require.Len(t, received, 3)
	// Each send stamps its own second, so the two receivers can differ by one.
	require.Equal(t, withoutSendTime(received), withoutSendTime(slow), "the slow receiver must get the same messages in the same order")
	for _, message := range []string{"older firing", "current warning firing", "current critical firing"} {
		count := 0
		for _, body := range received {
			if strings.Contains(body, message) {
				count++
			}
		}
		require.Equal(t, 1, count, "receiver must see exactly one %s", message)
	}
	m.Stop()
	// The old completion still owns a durable recovery receipt, independently
	// of which occurrence owns the transient repeat-delivery cooldown.
	reopened := NewNotificationManagerWithDeferredQueue("", dir)
	t.Cleanup(reopened.Stop)
	for _, alert := range []*alerts.Alert{old, current} {
		jobs := buildNotificationDeliveryJobs(EmailConfig{}, []WebhookConfig{webhook}, AppriseConfig{}, []*alerts.Alert{alert}, eventResolved, time.Now())
		require.Len(t, reopened.filterResolvedJobsByDeliveryReceipt(jobs), 1, "firing receipt lost across reopen")
	}
	t.Log("Two reverse-order HTTP 200 completions retain the current cooldown; repeat adds no row, severity increase delivers, both occurrence receipts survive queue reopen.")
}
