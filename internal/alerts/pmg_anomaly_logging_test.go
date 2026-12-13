package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestPMGMailGapDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const message = "PMG mail count data gap detected, resetting anomaly history"
	m := newTestManager(t)
	pmg := models.PMGInstance{ID: "fixture-pmg", Name: "Fixture Mail Gateway", Status: "online"}
	feed := func(at time.Time, spam float64) {
		sample := pmg
		sample.MailCount = []models.PMGMailCountPoint{{Timestamp: at, SpamIn: spam}}
		m.CheckPMGWithNodeQueueObservations(sample, nil)
	}

	base := time.Now().UTC().Truncate(time.Hour).Add(-14 * time.Hour)
	for i := range 13 {
		feed(base.Add(time.Duration(i)*time.Hour), 10)
	}
	last := base.Add(12 * time.Hour)
	next := last.Add(2 * time.Hour)
	peer := platformConnectionSnapshot("peer-pve", "Unrelated PVE", ConnectionStateStale)
	for range 2 {
		m.CheckConnection(peer)
	}
	if got := len(m.GetActiveAlerts()); got != 0 {
		t.Fatalf("fixtures started with %d active alerts; want none", got)
	}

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

	gapDone := make(chan struct{})
	go func() {
		defer close(gapDone)
		feed(next, 420)
	}()
	var probeDone chan struct{}
	defer func() {
		close(release)
		<-gapDone
		if probeDone != nil {
			<-probeDone
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.DebugLevel, message); got != 1 {
			t.Errorf("gap diagnostics = %d, want one", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("gap check did not reach the diagnostic sink")
	}

	type snapshot struct {
		active []Alert
		latest pmgMailMetricSample
		size   int
		total  int
		stamp  time.Time
	}
	progress := make(chan snapshot, 1)
	probeDone = make(chan struct{})
	go func() {
		defer close(probeDone)
		m.CheckConnection(peer)
		result := snapshot{active: m.GetActiveAlerts()}
		m.mu.RLock()
		tracker := m.pmgAnomalyTrackers[pmg.ID]
		if tracker != nil {
			result.size, result.total, result.stamp = len(tracker.Samples), tracker.SampleCount, tracker.LastSampleTime
			if result.size > 0 {
				result.latest = tracker.Samples[result.size-1]
			}
		}
		m.mu.RUnlock()
		progress <- result
	}()

	select {
	case got := <-progress:
		if len(got.active) != 1 || got.active[0].ResourceID != peer.ID {
			t.Errorf("want only the unrelated connection alert while logging waits, got %+v", got.active)
		}
		want := pmgMailMetricSample{Timestamp: next, SpamIn: 420}
		if got.size != 1 || got.total != 1 || got.latest != want || !got.stamp.Equal(next) {
			t.Errorf("want the gap to reset history to %+v, got %+v", want, got)
		}
		t.Log("unrelated PVE alert evaluation and reads advanced while PMG gap logging was blocked")
	case <-time.After(time.Second):
		t.Fatal("PMG gap diagnostic blocked an unrelated connection evaluation or alert read")
	}
}
