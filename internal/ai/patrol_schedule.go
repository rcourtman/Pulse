package ai

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

// patrolSchedule is when the main Patrol timer fires: every interval, or, with
// a time of day, at that local time every whole number of days.
type patrolSchedule struct {
	interval  time.Duration
	timeOfDay string
	timezone  string
}

func (c PatrolConfig) schedule() patrolSchedule {
	return patrolSchedule{interval: c.GetInterval(), timeOfDay: c.TimeOfDay, timezone: c.Timezone}
}

// pinned returns the local time to run at, or ok=false when the schedule is a
// plain interval. An unreadable time or zone falls back to the interval, so
// Patrol keeps running rather than stopping.
func (s patrolSchedule) pinned() (pin patrolPin, ok bool) {
	if s.timeOfDay == "" {
		return patrolPin{}, false
	}
	minute, err := config.ParsePatrolTimeOfDay(s.timeOfDay)
	if err == nil {
		pin.location, err = config.LoadPatrolTimezone(s.timezone)
	}
	if err != nil {
		log.Warn().Err(err).Msg("Patrol time of day cannot be used; running on the interval instead")
		return patrolPin{}, false
	}
	pin.minute, pin.days = minute, int(s.interval/(24*time.Hour))
	return pin, pin.days > 0
}

// restart is the first deadline after an operator changes the schedule.
func (s patrolSchedule) restart(now time.Time) time.Time {
	if pin, ok := s.pinned(); ok {
		return pin.first(now)
	}
	return now.Add(s.interval)
}

// advance is the deadline after due. Missed ones are not replayed.
func (s patrolSchedule) advance(due, now time.Time) time.Time {
	if pin, ok := s.pinned(); ok {
		return pin.after(due, now)
	}
	return nextPatrolDeadline(due, now, s.interval)
}

// patrolPin is a local wall-clock time, every given number of days.
type patrolPin struct {
	minute   int
	days     int
	location *time.Location
}

// on returns when the pinned time comes round on a calendar day. A time the
// clock repeats counts once, the first time. A time the clock skips becomes
// the moment after the gap.
func (p patrolPin) on(year int, month time.Month, day int) time.Time {
	// Use UTC for the clock face alone. Constructing a skipped or repeated
	// time in the local zone lets time.Date pick either side of the change.
	face := time.Date(year, month, day, 0, p.minute, 0, 0, time.UTC)
	// Every zone is within a day of UTC.
	for at := face.Add(-24 * time.Hour); ; {
		zone := at.In(p.location)
		_, seconds := zone.Zone()
		_, end := zone.ZoneBounds()
		candidate := face.Add(-time.Duration(seconds) * time.Second)
		if candidate.Before(at) {
			return at
		}
		if end.IsZero() || candidate.Before(end) {
			return candidate
		}
		at = end.UTC()
	}
}

// day returns the calendar day a deadline belongs to, or ok=false when it is
// not one of this pin's times. A late time skipped by the clock can fall just
// after midnight and still belongs to the day before.
func (p patrolPin) day(deadline time.Time) (day time.Time, ok bool) {
	year, month, date := deadline.In(p.location).Date()
	for back := range 2 {
		if p.on(year, month, date-back).Equal(deadline) {
			return time.Date(year, month, date-back, 0, 0, 0, 0, time.UTC), true
		}
	}
	return time.Time{}, false
}

func (p patrolPin) first(now time.Time) time.Time {
	year, month, date := now.In(p.location).Date()
	for day := date - 1; ; day++ {
		if next := p.on(year, month, day); next.After(now) {
			return next
		}
	}
}

func (p patrolPin) after(due, now time.Time) time.Time {
	day, ok := p.day(due)
	if !ok {
		return p.first(now)
	}
	for {
		day = day.AddDate(0, 0, p.days)
		if next := p.on(day.Date()); next.After(due) && next.After(now) {
			return next
		}
	}
}
