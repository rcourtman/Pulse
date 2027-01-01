package ai

import (
	"testing"
	"testing/synctest"
	"time"
)

func pinnedSchedule(days int, timeOfDay, timezone string) patrolSchedule {
	return patrolSchedule{interval: time.Duration(days) * 24 * time.Hour, timeOfDay: timeOfDay, timezone: timezone}
}

func TestPatrolPinKeepsLocalTime(t *testing.T) {
	t.Parallel()
	const (
		toronto = "America/Toronto"
		london  = "Europe/London"
		nuuk    = "America/Nuuk"
		kolkata = "Asia/Kolkata"
		lord    = "Australia/Lord_Howe"
	)
	for _, tt := range []struct {
		name, zone, at string
		days           int
		now            string   // UTC
		want           []string // UTC
	}{
		{"later today", toronto, "03:00", 1, "2026-01-10T07:00:00Z", []string{"2026-01-10T08:00:00Z", "2026-01-11T08:00:00Z"}},
		{"already passed today", toronto, "03:00", 1, "2026-01-10T09:00:00Z", []string{"2026-01-11T08:00:00Z"}},
		{"exactly now waits a day", toronto, "03:00", 1, "2026-01-10T08:00:00Z", []string{"2026-01-11T08:00:00Z"}},
		{"half-hour zone", kolkata, "03:00", 1, "2026-01-10T00:00:00Z", []string{"2026-01-10T21:30:00Z", "2026-01-11T21:30:00Z"}},

		{"Toronto spring", toronto, "03:00", 1, "2026-03-07T00:00:00Z", []string{"2026-03-07T08:00:00Z", "2026-03-08T07:00:00Z", "2026-03-09T07:00:00Z"}},
		{"Toronto spring, skipped time", toronto, "02:30", 1, "2026-03-07T00:00:00Z", []string{"2026-03-07T07:30:00Z", "2026-03-08T07:00:00Z", "2026-03-09T06:30:00Z"}},
		{"Toronto autumn", toronto, "03:00", 1, "2026-10-31T00:00:00Z", []string{"2026-10-31T07:00:00Z", "2026-11-01T08:00:00Z", "2026-11-02T08:00:00Z"}},
		{"Toronto autumn, repeated time", toronto, "01:30", 1, "2026-10-31T00:00:00Z", []string{"2026-10-31T05:30:00Z", "2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"}},

		{"London spring", london, "03:00", 1, "2026-03-28T00:00:00Z", []string{"2026-03-28T03:00:00Z", "2026-03-29T02:00:00Z", "2026-03-30T02:00:00Z"}},
		{"London spring, skipped time", london, "01:30", 1, "2026-03-28T00:00:00Z", []string{"2026-03-28T01:30:00Z", "2026-03-29T01:00:00Z", "2026-03-30T00:30:00Z"}},
		{"London autumn", london, "03:00", 1, "2026-10-24T00:00:00Z", []string{"2026-10-24T02:00:00Z", "2026-10-25T03:00:00Z", "2026-10-26T03:00:00Z"}},
		{"London autumn, repeated time", london, "01:30", 1, "2026-10-24T00:00:00Z", []string{"2026-10-24T00:30:00Z", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"}},

		// Nuuk skips 23:00 to midnight, so the run lands on the next date.
		{"gap up to midnight", nuuk, "23:30", 1, "2026-03-28T00:00:00Z", []string{"2026-03-28T01:30:00Z", "2026-03-29T01:00:00Z", "2026-03-30T00:30:00Z"}},
		{"half-hour change", lord, "02:15", 1, "2026-10-02T20:00:00Z", []string{"2026-10-03T15:30:00Z", "2026-10-04T15:15:00Z"}},

		{"weekly across spring", london, "03:00", 7, "2026-03-24T12:00:00Z", []string{"2026-03-25T03:00:00Z", "2026-04-01T02:00:00Z", "2026-04-08T02:00:00Z"}},
		{"every two days onto a skipped time", toronto, "02:30", 2, "2026-03-06T00:00:00Z", []string{"2026-03-06T07:30:00Z", "2026-03-08T07:00:00Z", "2026-03-10T06:30:00Z"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schedule := pinnedSchedule(tt.days, tt.at, tt.zone)
			pin, ok := schedule.pinned()
			if !ok {
				t.Fatal("schedule is not pinned")
			}
			now, err := time.Parse(time.RFC3339, tt.now)
			if err != nil {
				t.Fatal(err)
			}
			next := schedule.restart(now)
			for i, want := range tt.want {
				if got := next.UTC().Format(time.RFC3339); got != want {
					t.Fatalf("run %d at %s, want %s", i, got, want)
				}
				if _, ours := pin.day(next); !ours {
					t.Fatalf("run %d would not be recognised after a restart", i)
				}
				next = schedule.advance(next, next)
			}
		})
	}
}

func TestPatrolPinMissedRunsKeepTheirDays(t *testing.T) {
	t.Parallel()
	due := time.Date(2026, 3, 4, 3, 0, 0, 0, time.UTC)
	now := due.AddDate(0, 0, 16)
	got := pinnedSchedule(7, "03:00", "Europe/London").advance(due, now)
	if want := due.AddDate(0, 0, 21); !got.Equal(want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
}

func TestPatrolScheduleFallsBackToInterval(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, schedule := range []patrolSchedule{
		pinnedSchedule(1, "03:00", "Mars/Olympus_Mons"),
		pinnedSchedule(1, "03:00", ""),
		pinnedSchedule(1, "3am", "Europe/London"),
	} {
		if got := schedule.restart(now); !got.Equal(now.Add(24 * time.Hour)) {
			t.Fatalf("%+v: next = %v, want a day from now", schedule, got)
		}
	}
}

// synctest starts at midnight UTC on 1 January 2000.
func newPinnedTestPatrol(t *testing.T, persistence *mockPatrolHistoryPersistence, timeOfDay, timezone string) *PatrolService {
	t.Helper()
	p := newScheduleTestPatrol(t, persistence, 24*time.Hour)
	p.config.TimeOfDay, p.config.Timezone = timeOfDay, timezone
	return p
}

func TestPatrolLoopPinnedFirstCheckWaitsForItsTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPinnedTestPatrol(t, &mockPatrolHistoryPersistence{}, "03:00", "America/Toronto")
		defer startScheduleTestLoop(p)()
		due := time.Date(2000, 1, 1, 8, 0, 0, 0, time.UTC)
		time.Sleep(time.Minute)
		synctest.Wait()
		requireNextPatrol(t, p, due)
		if !scheduleTestAttemptedAt(p).IsZero() {
			t.Fatal("first check did not wait for the set time")
		}
		time.Sleep(time.Until(due) + time.Second)
		synctest.Wait()
		if at := scheduleTestAttemptedAt(p); !at.Equal(due) {
			t.Fatalf("checked at %v, want %v", at, due)
		}
		requireNextPatrol(t, p, due.AddDate(0, 0, 1))
	})
}

func TestPatrolLoopPinnedOverdueRestartRunsOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(12 * time.Hour)
		missed := time.Date(2000, 1, 1, 3, 0, 0, 0, time.UTC)
		persistence := &mockPatrolHistoryPersistence{nextScheduledAt: missed, scheduleInterval: 24 * time.Hour}
		p := newPinnedTestPatrol(t, persistence, "03:00", "Europe/London")
		defer startScheduleTestLoop(p)()
		want := time.Now().Add(initialPatrolStartDelay)
		time.Sleep(time.Hour)
		synctest.Wait()
		if at := scheduleTestAttemptedAt(p); !at.Equal(want) {
			t.Fatalf("missed check ran at %v, want %v", at, want)
		}
		requireNextPatrol(t, p, missed.AddDate(0, 0, 1))
	})
}

// The saved deadline of another time or zone must not run.
func TestPatrolLoopPinnedIgnoresAnotherTimesDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(12 * time.Hour)
		persistence := &mockPatrolHistoryPersistence{nextScheduledAt: time.Now().Add(-time.Hour), scheduleInterval: 24 * time.Hour}
		p := newPinnedTestPatrol(t, persistence, "03:00", "Europe/London")
		defer startScheduleTestLoop(p)()
		time.Sleep(time.Minute)
		synctest.Wait()
		if !scheduleTestAttemptedAt(p).IsZero() {
			t.Fatal("ran for a deadline that was not its own")
		}
		requireNextPatrol(t, p, time.Date(2000, 1, 2, 3, 0, 0, 0, time.UTC))
	})
}

func TestPatrolPinReportedBeforeTheLoopPicksItUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPinnedTestPatrol(t, &mockPatrolHistoryPersistence{}, "", "")
		p.running = true
		defer startScheduleTestLoop(p)()
		cfg := p.config
		cfg.TimeOfDay, cfg.Timezone = "03:00", "Europe/London"
		p.SetConfig(cfg)
		due := time.Date(2000, 1, 1, 3, 0, 0, 0, time.UTC)
		requireNextPatrol(t, p, due)
		time.Sleep(time.Minute)
		synctest.Wait()
		requireNextPatrol(t, p, due)
	})
}

func TestPatrolLoopPinnedScheduleChangesApplyLive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		persistence := &mockPatrolHistoryPersistence{nextScheduledAt: time.Now().Add(20 * time.Hour), scheduleInterval: 24 * time.Hour}
		p := newScheduleTestPatrol(t, persistence, 24*time.Hour)
		defer startScheduleTestLoop(p)()
		time.Sleep(time.Minute)
		synctest.Wait()

		set := func(timeOfDay, timezone string, want time.Time) {
			t.Helper()
			cfg := p.config
			cfg.TimeOfDay, cfg.Timezone = timeOfDay, timezone
			p.SetConfig(cfg)
			synctest.Wait()
			requireNextPatrol(t, p, want)
		}
		set("03:00", "Europe/London", time.Date(2000, 1, 1, 3, 0, 0, 0, time.UTC))
		set("03:00", "America/Toronto", time.Date(2000, 1, 1, 8, 0, 0, 0, time.UTC))
		set("04:30", "America/Toronto", time.Date(2000, 1, 1, 9, 30, 0, 0, time.UTC))

		// Saving the same settings later leaves the time alone.
		time.Sleep(2 * time.Hour)
		set("04:30", "America/Toronto", time.Date(2000, 1, 1, 9, 30, 0, 0, time.UTC))
		set("", "", time.Now().Add(24*time.Hour))
	})
}
