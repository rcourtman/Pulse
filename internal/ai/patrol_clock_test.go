package ai

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// A virtual machine that resumes, or a board without a clock battery, can set
// the clock back by hours while Pulse runs.
func TestPatrolKeepsLookingAfterTheClockIsSetBack(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	h.round(0)
	h.now = h.now.Add(-24 * time.Hour)
	synctest.Test(t, func(t *testing.T) {
		h.patrol.makeRoundIfDue(context.Background(), h.now)
		synctest.Wait()
	})
	if completed := h.patrol.LatestRound().CompletedAt; !completed.Equal(h.now) {
		t.Errorf("last round at %v, want one at %v", completed, h.now)
	}

	watches := newPatrolWatchRuntime()
	now := time.Now()
	if !watches.claim("watch", now, time.Minute) || watches.claim("watch", now.Add(time.Second), time.Minute) {
		t.Fatal("a watch must be read once per interval")
	}
	if !watches.claim("watch", now.Add(-24*time.Hour), time.Minute) {
		t.Error("the watch is not read until the clock catches up")
	}
}

func TestPatrolScheduleSavedWhileTheClockWasAhead(t *testing.T) {
	now := time.Now()
	const interval = 15 * time.Minute

	p := NewPatrolService(nil, nil)
	if err := p.runHistoryStore.SetSchedule(now.AddDate(30, 0, 0), interval); err != nil {
		t.Fatal(err)
	}
	if next, trigger := p.initialPatrolSchedule(now, interval); !next.Equal(now.Add(interval)) || trigger != TriggerReasonScheduled {
		t.Errorf("saved schedule resumes at %v (%s), want %v", next, trigger, now.Add(interval))
	}

	p = NewPatrolService(nil, nil)
	p.runHistoryStore.Add(PatrolRunRecord{ID: "full", Type: "patrol", CompletedAt: now.AddDate(30, 0, 0)})
	if next, _ := p.initialPatrolSchedule(now, interval); !next.Equal(now.Add(interval)) {
		t.Errorf("schedule from the last run resumes at %v, want %v", next, now.Add(interval))
	}

	if next := nextPatrolDeadline(now.Add(24*time.Hour), now, interval); !next.Equal(now.Add(interval)) {
		t.Errorf("next deadline = %v, want %v", next, now.Add(interval))
	}
}
