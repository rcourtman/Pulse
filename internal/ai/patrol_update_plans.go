package ai

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
)

const (
	patrolUpdatePlanDocumentVersion = 1
	maxPatrolUpdatePlans            = 200
	patrolUpdateMinWindow           = 60
	patrolUpdateMaxBackupDays       = 30
)

var patrolUpdateWeekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

var (
	// ErrPatrolUpdatePlanInvalid is followed by a sentence for the person.
	ErrPatrolUpdatePlanInvalid  = errors.New("invalid update schedule")
	ErrPatrolUpdatePlanConflict = errors.New("the update schedule changed, reload it and try again")
)

// PatrolUpdatePlan is a person's standing instruction to keep one resource
// updated. It is the only thing that lets Patrol install updates by itself on a
// schedule, so it is written by people with authority to approve actions and
// never by a model.
type PatrolUpdatePlan struct {
	ResourceID string `json:"resource_id"`
	// Days name the local days on which a window starts. Empty is every day.
	Days        []string `json:"days"`
	StartMinute int      `json:"start_minute"`
	EndMinute   int      `json:"end_minute"`
	Timezone    string   `json:"timezone"`
	// BackupDays requires a guest backup no older than this. 0 does not ask.
	BackupDays int       `json:"backup_days"`
	CreatedBy  string    `json:"created_by,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
	Revision   uint64    `json:"revision"`

	// Stopped is set after an update failed. Patrol leaves the resource alone
	// until a person saves the schedule again.
	Stopped bool             `json:"stopped,omitempty"`
	LastRun *PatrolUpdateRun `json:"last_run,omitempty"`

	Progress PatrolUpdateProgress `json:"progress"`
}

// PatrolUpdateProgress is where Patrol is within one window.
type PatrolUpdateProgress struct {
	Window  time.Time `json:"window,omitzero"`
	Attempt int       `json:"attempt,omitempty"`
	Done    bool      `json:"done,omitempty"`
	// Checked is set once Patrol has looked for new updates in this window.
	Checked   bool      `json:"checked,omitempty"`
	NextTry   time.Time `json:"next_try,omitzero"`
	RequestID string    `json:"request_id,omitempty"`
	// ActionID is known before the update starts. A request without one never
	// got as far as changing anything.
	ActionID  string    `json:"action_id,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	// Looking is set while Patrol only looks for new updates.
	Looking bool `json:"looking,omitempty"`
	// GapSince is when Patrol first could not update it in this window.
	GapSince time.Time `json:"gap_since,omitzero"`
	// Updates says what is being installed.
	Updates string `json:"updates,omitempty"`
}

type PatrolUpdateState string

const (
	PatrolUpdateInstalled PatrolUpdateState = "installed"
	// PatrolUpdateChecked means Patrol looked for new updates.
	PatrolUpdateChecked PatrolUpdateState = "checked"
	// PatrolUpdateSkipped means nothing was changed.
	PatrolUpdateSkipped PatrolUpdateState = "skipped"
	PatrolUpdateRunning PatrolUpdateState = "running"
	PatrolUpdateFailed  PatrolUpdateState = "failed"
)

// PatrolUpdateRun is the latest thing Patrol did, or decided not to do.
type PatrolUpdateRun struct {
	At       time.Time         `json:"at"`
	State    PatrolUpdateState `json:"state"`
	Summary  string            `json:"summary"`
	ActionID string            `json:"action_id,omitempty"`
}

func (p PatrolUpdatePlan) normalized() (PatrolUpdatePlan, error) {
	invalid := func(message string) (PatrolUpdatePlan, error) {
		return PatrolUpdatePlan{}, fmt.Errorf("%w: %s", ErrPatrolUpdatePlanInvalid, message)
	}
	p.ResourceID = strings.TrimSpace(p.ResourceID)
	if p.ResourceID == "" {
		return invalid("A resource is required.")
	}
	days := make([]string, 0, len(p.Days))
	for _, name := range patrolUpdateWeekdays {
		if slices.ContainsFunc(p.Days, func(day string) bool { return strings.EqualFold(strings.TrimSpace(day), name) }) {
			days = append(days, name)
		}
	}
	if len(days) != len(p.Days) {
		return invalid("Days must be different weekdays, such as mon.")
	}
	if len(days) == len(patrolUpdateWeekdays) {
		days = days[:0]
	}
	p.Days = days
	if p.StartMinute < 0 || p.StartMinute >= 24*60 || p.EndMinute < 0 || p.EndMinute >= 24*60 {
		return invalid("Times must be within a day.")
	}
	if p.windowMinutes() < patrolUpdateMinWindow {
		return invalid("Give Patrol at least an hour.")
	}
	p.Timezone = strings.TrimSpace(p.Timezone)
	if _, err := time.LoadLocation(p.Timezone); err != nil || p.Timezone == "" || p.Timezone == "Local" {
		return invalid("Pulse doesn't know that time zone.")
	}
	if p.BackupDays < 0 || p.BackupDays > patrolUpdateMaxBackupDays {
		return invalid(fmt.Sprintf("The backup age must be between 0 and %d days.", patrolUpdateMaxBackupDays))
	}
	return p, nil
}

func (p PatrolUpdatePlan) windowMinutes() int {
	return (p.EndMinute - p.StartMinute + 24*60) % (24 * 60)
}

// OpenWindow returns when the window that contains now started.
func (p PatrolUpdatePlan) OpenWindow(now time.Time) (time.Time, bool) {
	location, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.Time{}, false
	}
	local := now.In(location)
	// A window that runs past midnight belongs to the day it started on.
	for _, back := range []int{0, 1} {
		day := local.AddDate(0, 0, -back)
		start := time.Date(day.Year(), day.Month(), day.Day(), 0, p.StartMinute, 0, 0, location)
		end := time.Date(day.Year(), day.Month(), day.Day(), 0, p.StartMinute+p.windowMinutes(), 0, 0, location)
		if local.Before(start) || !local.Before(end) {
			continue
		}
		if len(p.Days) == 0 || slices.Contains(p.Days, patrolUpdateWeekdays[start.Weekday()]) {
			return start.UTC(), true
		}
	}
	return time.Time{}, false
}

// Schedule says when Patrol may install, for a sentence.
func (p PatrolUpdatePlan) Schedule() string {
	when := "every day"
	if len(p.Days) > 0 {
		names := make([]string, 0, len(p.Days))
		for index, day := range patrolUpdateWeekdays {
			if slices.Contains(p.Days, day) {
				names = append(names, time.Weekday(index).String())
			}
		}
		when = "every " + strings.Join(names, ", ")
	}
	clock := func(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }
	return fmt.Sprintf("%s between %s and %s (%s)", when, clock(p.StartMinute), clock(p.EndMinute), p.Timezone)
}

type patrolUpdatePlanDocument struct {
	Version int                `json:"version"`
	Plans   []PatrolUpdatePlan `json:"plans"`
}

// PatrolUpdatePlanStore keeps update schedules, one per resource.
type PatrolUpdatePlanStore struct {
	mu    sync.RWMutex
	plans map[string]PatrolUpdatePlan
	file  *crypto.SealedFile
}

func NewInMemoryPatrolUpdatePlanStore() *PatrolUpdatePlanStore {
	return &PatrolUpdatePlanStore{plans: make(map[string]PatrolUpdatePlan)}
}

func NewPatrolUpdatePlanStore(dataDir string) (*PatrolUpdatePlanStore, error) {
	document := patrolUpdatePlanDocument{Version: patrolUpdatePlanDocumentVersion}
	// Encrypted, so that write access to the data directory alone cannot add a
	// standing instruction.
	file, err := crypto.OpenSealedFile(dataDir, "ai_patrol_updates.enc", &document)
	if err != nil {
		return nil, err
	}
	if document.Version != patrolUpdatePlanDocumentVersion {
		return nil, fmt.Errorf("unsupported patrol update document version %d", document.Version)
	}
	store := &PatrolUpdatePlanStore{plans: make(map[string]PatrolUpdatePlan), file: file}
	for _, plan := range document.Plans {
		store.plans[canonicalPatrolScopeToken(plan.ResourceID)] = plan
	}
	return store, nil
}

func (s *PatrolUpdatePlanStore) Get(resourceID string) (PatrolUpdatePlan, bool) {
	if s == nil {
		return PatrolUpdatePlan{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	plan, found := s.plans[canonicalPatrolScopeToken(resourceID)]
	return plan, found
}

func (s *PatrolUpdatePlanStore) List() []PatrolUpdatePlan {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	plans := make([]PatrolUpdatePlan, 0, len(s.plans))
	for _, plan := range s.plans {
		plans = append(plans, plan)
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].ResourceID < plans[j].ResourceID })
	return plans
}

// Save stores a person's schedule. Saving clears a stop after a failure. A run
// that is under way stays tracked.
func (s *PatrolUpdatePlanStore) Save(plan PatrolUpdatePlan, now time.Time) (PatrolUpdatePlan, error) {
	if s == nil {
		return PatrolUpdatePlan{}, errors.New("patrol update storage is unavailable")
	}
	plan, err := plan.normalized()
	if err != nil {
		return PatrolUpdatePlan{}, err
	}
	key := canonicalPatrolScopeToken(plan.ResourceID)
	err = s.change(func(plans map[string]PatrolUpdatePlan) error {
		current, exists := plans[key]
		if exists && plan.Revision != current.Revision {
			return ErrPatrolUpdatePlanConflict
		}
		if !exists && (plan.Revision != 0 || len(plans) >= maxPatrolUpdatePlans) {
			if plan.Revision != 0 {
				return ErrPatrolUpdatePlanConflict
			}
			return fmt.Errorf("%w: Patrol can keep at most %d things updated.", ErrPatrolUpdatePlanInvalid, maxPatrolUpdatePlans)
		}
		plan.Revision, plan.UpdatedAt = current.Revision+1, now.UTC()
		plan.Stopped, plan.LastRun, plan.Progress = false, current.LastRun, PatrolUpdateProgress{}
		if current.Progress.RequestID != "" {
			plan.Progress = current.Progress
		}
		plans[key] = plan
		return nil
	})
	return plan, err
}

func (s *PatrolUpdatePlanStore) Delete(resourceID string) error {
	if s == nil {
		return errors.New("patrol update storage is unavailable")
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		delete(plans, canonicalPatrolScopeToken(resourceID))
		return nil
	})
}

// record keeps what Patrol did. A schedule that was removed meanwhile stays
// removed, and one that was edited keeps its new settings.
func (s *PatrolUpdatePlanStore) record(resourceID string, apply func(*PatrolUpdatePlan)) error {
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		key := canonicalPatrolScopeToken(resourceID)
		plan, found := plans[key]
		if !found {
			return nil
		}
		apply(&plan)
		plans[key] = plan
		return nil
	})
}

// move gives a schedule to another resource, unless that has its own. One with
// an update under way stays, because the update is tracked by its old resource.
func (s *PatrolUpdatePlanStore) move(from, to string) error {
	if plan, found := s.Get(from); !found || plan.Progress.RequestID != "" {
		return nil
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		oldKey, newKey := canonicalPatrolScopeToken(from), canonicalPatrolScopeToken(to)
		plan := plans[oldKey]
		if plan.Progress.RequestID != "" {
			return nil
		}
		if _, taken := plans[newKey]; !taken {
			plan.ResourceID = to
			plans[newKey] = plan
		}
		delete(plans, oldKey)
		return nil
	})
}

// change saves first, so memory never holds something the disk does not.
func (s *PatrolUpdatePlanStore) change(apply func(map[string]PatrolUpdatePlan) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]PatrolUpdatePlan, len(s.plans)+1)
	for key, plan := range s.plans {
		next[key] = plan
	}
	if err := apply(next); err != nil {
		return err
	}
	document := patrolUpdatePlanDocument{Version: patrolUpdatePlanDocumentVersion, Plans: make([]PatrolUpdatePlan, 0, len(next))}
	for _, plan := range next {
		document.Plans = append(document.Plans, plan)
	}
	sort.Slice(document.Plans, func(i, j int) bool { return document.Plans[i].ResourceID < document.Plans[j].ResourceID })
	if err := s.file.Save(document); err != nil {
		return err
	}
	s.plans = next
	return nil
}
