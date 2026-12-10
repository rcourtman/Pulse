package monitoring

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func TestSchedulerDeadLetterScrapeSurvivesBusyQueue(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)
	idleQueue, busyDeadLetters, peerDeadLetters := NewTaskQueue(), NewTaskQueue(), NewTaskQueue()
	defer pm.trackTaskQueue(t.Context(), idleQueue)()
	defer pm.trackDeadLetterQueue(t.Context(), busyDeadLetters)()
	defer pm.trackDeadLetterQueue(t.Context(), peerDeadLetters)()

	shared := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "shared"}
	peerOnly := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "peer-only"}
	busyDeadLetters.Upsert(shared)
	peerDeadLetters.Upsert(shared)
	peerDeadLetters.Upsert(peerOnly)

	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	assertDeadLetterScrape(t, handler, "both-queues-readable", map[metricKey]int{
		{"pve", "shared"}: 2, {"pbs", "peer-only"}: 1,
	})

	// A scrape must finish while the queue is still held. A wall-clock
	// deadline also bounds this test against the old blocking collector.
	reply := make(chan *httptest.ResponseRecorder, 1)
	busyDeadLetters.mu.Lock()
	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		reply <- rec
	}()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-reply:
	case <-time.After(2 * time.Second):
	}
	busyDeadLetters.mu.Unlock()

	if rec == nil {
		select {
		case rec = <-reply:
			t.Fatalf("scrape did not answer until after the dead-letter lock was released (HTTP %d)", rec.Code)
		case <-time.After(5 * time.Second):
			t.Fatal("scrape did not answer even after releasing the dead-letter lock")
		}
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape while dead-letter queue busy returned HTTP %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "\npulse_scheduler_due_poll_dispatch_idle_seconds 0\n") {
		t.Error("unrelated dispatch-idle gauge was missing")
	}
	if strings.Contains(body, "\npulse_scheduler_dead_letter_depth{") {
		t.Error("incomplete dead-letter totals were exposed as live observations")
	}
	t.Log("DEAD_LETTER_CONTENTION HTTP 200 with dispatch-idle gauge and no partial depth series")

	assertDeadLetterScrape(t, handler, "lock-released", map[metricKey]int{
		{"pve", "shared"}: 2, {"pbs", "peer-only"}: 1,
	})
	busyDeadLetters.Remove(shared.InstanceType, shared.InstanceName)
	peerDeadLetters.Remove(shared.InstanceType, shared.InstanceName)
	assertDeadLetterScrape(t, handler, "shared-entry-recovered", map[metricKey]int{
		{"pve", "shared"}: 0, {"pbs", "peer-only"}: 1,
	})
}
