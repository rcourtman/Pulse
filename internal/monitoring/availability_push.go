package monitoring

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

const (
	availabilityPushEvalInterval = 15 * time.Second
	// Pings sent while Pulse was down are lost. After a start, wait this long
	// before calling a deadline missed so that frequent jobs can report first.
	availabilityPushStartupWait       = 5 * time.Minute
	maxAvailabilityPushMessageRunes   = 256
	maxAvailabilityPushDurationMillis = 24 * 60 * 60 * 1000
)

type AvailabilityPushEvent string

const (
	AvailabilityPushEventSuccess AvailabilityPushEvent = "up"
	AvailabilityPushEventStart   AvailabilityPushEvent = "start"
	AvailabilityPushEventFail    AvailabilityPushEvent = "fail"
)

type AvailabilityPushPingResult struct {
	Accepted       bool      `json:"ok"`
	Ignored        bool      `json:"ignored,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	TargetID       string    `json:"targetId,omitempty"`
	Event          string    `json:"event,omitempty"`
	ReceivedAt     time.Time `json:"receivedAt,omitempty"`
	DurationMillis int64     `json:"durationMillis,omitempty"`
}

// availabilityPushState is what a push check last heard. It is saved to disk on
// every change, because nothing else remembers that a silent job is due.
type availabilityPushState struct {
	LastPingAt         time.Time
	LastStartAt        time.Time
	LastExplicitFailAt time.Time
	LastMissedDeadline time.Time
	ResumedAt          time.Time
	Running            bool
	Paused             bool
	// Status is set only in the saved copy. It carries the failure count and
	// the last error across a restart.
	Status *AvailabilityProbeStatus `json:",omitempty"`
}

// reported says whether the job has ever been heard from.
func (s availabilityPushState) reported() bool {
	return !s.LastPingAt.IsZero() || !s.LastStartAt.IsZero() || !s.LastExplicitFailAt.IsZero() || !s.ResumedAt.IsZero()
}

// scheduleFrom is the moment after which the next ping is owed.
func (s availabilityPushState) scheduleFrom() time.Time {
	from := s.LastPingAt
	if from.IsZero() {
		from = s.LastStartAt
	}
	if s.ResumedAt.After(from) {
		from = s.ResumedAt
	}
	return from
}

// resume restarts the schedule of a paused check. Pings are ignored during a
// pause, so nothing from before it says whether the job is late now.
func (s *availabilityPushState) resume(now time.Time) {
	s.Paused = false
	if s.reported() {
		s.ResumedAt = now
		s.LastExplicitFailAt = time.Time{}
		s.LastMissedDeadline = time.Time{}
	}
}

// boundToClock moves what lies ahead of the clock to now, and reports whether
// it did. The times are the server's own, so its clock has been set back since,
// and a silent job would not be late until the clock has caught up.
func (s *availabilityPushState) boundToClock(now time.Time) bool {
	moved := false
	for _, at := range []*time.Time{&s.LastPingAt, &s.LastStartAt, &s.LastExplicitFailAt, &s.ResumedAt} {
		if at.After(now.Add(time.Minute)) {
			*at, moved = now, true
		}
	}
	return moved
}

// reconcileAvailabilityPushStatesLocked drops the state of checks that are no
// longer push checks and marks paused ones. Caller must hold m.mu.
func (m *Monitor) reconcileAvailabilityPushStatesLocked(targets []config.AvailabilityTarget) bool {
	enabled := make(map[string]bool, len(targets))
	for _, target := range targets {
		if target.Protocol == config.AvailabilityProbePush {
			enabled[target.ID] = target.Enabled
		}
	}
	changed := false
	for id, state := range m.availabilityPushStates {
		if on, exists := enabled[id]; !exists {
			delete(m.availabilityPushStates, id)
			changed = true
		} else if !on && !state.Paused {
			state.Paused = true
			m.availabilityPushStates[id] = state
			changed = true
		}
	}
	return changed
}

func (m *Monitor) saveAvailabilityPushStates() {
	if m.configPersist == nil {
		return
	}
	m.availabilityPushSaveMu.Lock()
	defer m.availabilityPushSaveMu.Unlock()
	m.mu.RLock()
	saved := make(map[string]availabilityPushState, len(m.availabilityPushStates))
	for id, state := range m.availabilityPushStates {
		if status, ok := m.availabilityByLocation[id][config.AvailabilityObservationLocationLocal]; ok {
			state.Status = &status
		}
		saved[id] = state
	}
	m.mu.RUnlock()
	if err := m.configPersist.SaveAvailabilityPushState(saved); err != nil {
		log.Warn().Err(err).Msg("Failed to save push check state; a restart would forget the latest pings")
	}
}

func (m *Monitor) restoreAvailabilityPushStates() {
	var saved map[string]availabilityPushState
	if err := m.configPersist.LoadAvailabilityPushState(&saved); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn().Err(err).Msg("Failed to load push check state; push checks wait for their next ping")
		}
		return
	}
	targets, err := m.readAvailabilityTargets()
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, state := range saved {
		m.availabilityPushStates[id] = state
	}
	if err == nil {
		m.reconcileAvailabilityPushStatesLocked(targets)
	}
	for id, state := range m.availabilityPushStates {
		if state.Status != nil && !state.Paused {
			m.availabilityStatuses[id] = *state.Status
			m.availabilityByLocation[id] = map[string]AvailabilityProbeStatus{
				config.AvailabilityObservationLocationLocal: *state.Status,
			}
		}
		state.Status = nil
		m.availabilityPushStates[id] = state
	}
}

// RecordAvailabilityPushPing ingests an authenticated inbound heartbeat ping
// (up, start, or fail) for a push availability check.
func (m *Monitor) RecordAvailabilityPushPing(
	target config.AvailabilityTarget,
	event AvailabilityPushEvent,
	message string,
	durationOverrideMs *int64,
	now time.Time,
) AvailabilityPushPingResult {
	target = config.NormalizeAvailabilityTarget(target)
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if !target.Enabled {
		return AvailabilityPushPingResult{
			Accepted:   true,
			Ignored:    true,
			Reason:     "paused",
			TargetID:   target.ID,
			Event:      string(event),
			ReceivedAt: now,
		}
	}
	cleanedMessage := sanitizePushMessage(message)

	var durationMs int64
	m.mu.Lock()
	if m.availabilityPushStates == nil {
		m.availabilityPushStates = make(map[string]availabilityPushState)
	}
	state := m.availabilityPushStates[target.ID]
	if state.Paused {
		state.resume(now)
	}

	switch event {
	case AvailabilityPushEventStart:
		state.Running = true
		state.LastStartAt = now
	case AvailabilityPushEventFail:
		state.Running = false
		state.LastExplicitFailAt = now
		state.LastMissedDeadline = time.Time{}
	default:
		event = AvailabilityPushEventSuccess
		if durationOverrideMs != nil && *durationOverrideMs >= 0 {
			durationMs = *durationOverrideMs
			if durationMs > maxAvailabilityPushDurationMillis {
				durationMs = maxAvailabilityPushDurationMillis
			}
		} else if state.Running && !state.LastStartAt.IsZero() && !now.Before(state.LastStartAt) {
			durationMs = now.Sub(state.LastStartAt).Milliseconds()
			if durationMs > maxAvailabilityPushDurationMillis {
				durationMs = maxAvailabilityPushDurationMillis
			}
		}
		state.Running = false
		state.LastPingAt = now
		state.LastExplicitFailAt = time.Time{}
		state.LastMissedDeadline = time.Time{}
	}
	m.availabilityPushStates[target.ID] = state
	m.mu.Unlock()

	switch event {
	case AvailabilityPushEventSuccess:
		m.applyAvailabilityObservationDetailed(
			target,
			uuid.NewString(),
			now,
			time.Duration(durationMs)*time.Millisecond,
			AvailabilityProbeReachable,
			AvailabilityProbeReachable,
			nil,
			nil,
			nil,
			"",
			time.Time{},
		)
	case AvailabilityPushEventFail:
		errText := "Push check reported failure"
		if cleanedMessage != "" {
			errText = errText + ": " + cleanedMessage
		}
		m.applyAvailabilityObservationDetailed(
			target,
			uuid.NewString(),
			now,
			0,
			AvailabilityProbeUnreachable,
			AvailabilityProbeUnreachable,
			nil,
			errors.New(errText),
			nil,
			"",
			time.Time{},
		)
	}
	m.saveAvailabilityPushStates()

	if m.state != nil {
		m.updateResourceStore(m.currentStateWithScope())
	}

	return AvailabilityPushPingResult{
		Accepted:       true,
		TargetID:       target.ID,
		Event:          string(event),
		ReceivedAt:     now,
		DurationMillis: durationMs,
	}
}

// evaluatePushAvailabilityTarget checks whether an armed push target has missed
// its scheduled interval or cron deadline plus grace window.
func (m *Monitor) evaluatePushAvailabilityTarget(target config.AvailabilityTarget, now time.Time) {
	if m == nil {
		return
	}
	target = config.NormalizeAvailabilityTarget(target)
	if !target.Enabled || target.Protocol != config.AvailabilityProbePush || target.Push == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	// Before UTC(), which drops the monotonic reading. A board without a clock
	// battery starts hours behind, and setting its time must not end the wait.
	startingUp := now.Sub(m.startTime) < availabilityPushStartupWait
	now = now.UTC()

	m.mu.Lock()
	state := m.availabilityPushStates[target.ID]
	changed := state.Paused
	if state.Paused {
		state.resume(now)
	}
	// Right after a start it is more often the clock that is behind.
	if !startingUp && state.boundToClock(now) {
		changed = true
	}
	if changed {
		m.availabilityPushStates[target.ID] = state
	}
	m.mu.Unlock()
	if changed {
		m.saveAvailabilityPushStates()
	}

	// Newly created checks wait for their first ping or /start before arming
	// missed-heartbeat alerts, avoiding false alarms during initial job setup.
	if !state.reported() {
		return
	}
	// Preserve an active explicit /fail state until a recovery ping arrives.
	if !state.LastExplicitFailAt.IsZero() && !state.LastPingAt.After(state.LastExplicitFailAt) {
		return
	}

	deadline, missed := pushTargetMissedDeadline(target, state, now)
	if !missed || startingUp {
		return
	}

	m.mu.Lock()
	currentState := m.availabilityPushStates[target.ID]
	if currentState.LastMissedDeadline.Equal(deadline) {
		m.mu.Unlock()
		return
	}
	currentState.LastMissedDeadline = deadline
	currentState.Running = false
	m.availabilityPushStates[target.ID] = currentState
	m.mu.Unlock()

	overdue := now.Sub(deadline)
	errText := fmt.Sprintf("Missed expected push heartbeat (overdue by %s)", formatPushOverdue(overdue))
	m.applyAvailabilityObservationDetailed(
		target,
		uuid.NewString(),
		now,
		0,
		AvailabilityProbeUnreachable,
		AvailabilityProbeUnreachable,
		nil,
		errors.New(errText),
		nil,
		"",
		time.Time{},
	)
	m.saveAvailabilityPushStates()
	if m.state != nil {
		m.updateResourceStore(m.currentStateWithScope())
	}
}

func pushTargetMissedDeadline(target config.AvailabilityTarget, state availabilityPushState, now time.Time) (time.Time, bool) {
	if target.Push == nil {
		return time.Time{}, false
	}
	grace := time.Duration(target.Push.GraceSeconds) * time.Second
	if grace < 0 {
		grace = 0
	}

	switch target.Push.ScheduleType {
	case config.AvailabilityPushScheduleCron:
		sched, err := config.ParseAvailabilityCron(target.Push.CronExpression)
		if err != nil {
			return time.Time{}, false
		}
		cutoff := now.Add(-grace)
		prevScheduled, ok := sched.Prev(cutoff)
		if !ok {
			return time.Time{}, false
		}
		if !prevScheduled.After(state.scheduleFrom()) {
			return time.Time{}, false
		}
		deadline := prevScheduled.Add(grace)
		return deadline, now.After(deadline)
	default:
		interval := time.Duration(target.Push.IntervalSeconds) * time.Second
		if interval <= 0 {
			interval = time.Duration(config.DefaultAvailabilityPushIntervalSecs) * time.Second
		}
		ref := state.scheduleFrom()
		if ref.IsZero() {
			return time.Time{}, false
		}
		deadline := ref.Add(interval + grace)
		if now.After(deadline) {
			// Report the latest missed deadline, as cron schedules do, so each
			// further missed interval counts toward the failure threshold.
			deadline = deadline.Add((now.Sub(deadline) - 1).Truncate(interval))
		}
		return deadline, now.After(deadline)
	}
}

func formatPushOverdue(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		mins := int(d / time.Minute)
		secs := int((d % time.Minute) / time.Second)
		if secs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, secs)
	}
	hours := int(d / time.Hour)
	mins := int((d % time.Hour) / time.Minute)
	if mins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}

func sanitizePushMessage(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > maxAvailabilityPushMessageRunes {
		return string(runes[:maxAvailabilityPushMessageRunes])
	}
	return cleaned
}
