package ai

import (
	"cmp"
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

	// First is set on the one machine of a schedule that a person wants updated
	// before the others.
	First bool `json:"first,omitempty"`
	// CarryOn comes with a save when a person looked at what Patrol stopped at.
	// Without it, changing the hours leaves a stop as it is.
	CarryOn bool `json:"-"`

	// Stopped is set after an update failed. Patrol leaves the resource alone
	// until a person lets it carry on.
	Stopped bool `json:"stopped,omitempty"`
	// Held is why nothing gets installed, for as long as that lasts.
	Held *PatrolUpdateHeld `json:"held,omitempty"`
	// Machine is the one the schedule was made for.
	Machine PatrolUpdateMachine `json:"machine,omitzero"`
	// MachineSince is when a person let the schedule carry on for another guest.
	// A backup from before that is of the earlier one.
	MachineSince time.Time        `json:"machine_since,omitzero"`
	LastRun      *PatrolUpdateRun `json:"last_run,omitempty"`

	// Watch is set while Patrol looks whether its last update broke something.
	Watch *PatrolUpdateWatch `json:"watch,omitempty"`
	// Asked is set when a person wants the updates now, whatever the schedule.
	Asked *PatrolUpdateAsk `json:"asked,omitempty"`

	Progress PatrolUpdateProgress `json:"progress"`
}

// PatrolUpdateMachine tells one guest from another that gets the same ID later.
// It is empty for anything whose ID already does that.
type PatrolUpdateMachine struct {
	GuestUID string `json:"guest_uid,omitempty"`
	Name     string `json:"name,omitempty"`
	// AgentID is the agent inside the guest that installs the updates. It is
	// empty when the agent on the guest's Proxmox node does.
	AgentID string `json:"agent_id,omitempty"`
}

// Same says whether an update would still reach the machine that was chosen.
// Pulse links an agent to a guest by name, so an agent that starts to answer for
// a guest may run on another machine. The way through the node can't.
func (m PatrolUpdateMachine) Same(now PatrolUpdateMachine) bool {
	if m == (PatrolUpdateMachine{}) {
		return true
	}
	return (now.AgentID == "" || m.AgentID == now.AgentID) && m.sameGuest(now)
}

// sameGuest compares only what is known about both. A name can change, so it
// counts only where Proxmox gave no lasting ID.
func (m PatrolUpdateMachine) sameGuest(now PatrolUpdateMachine) bool {
	if m.GuestUID != "" && now.GuestUID != "" {
		return m.GuestUID == now.GuestUID
	}
	return m.Name == "" || now.Name == "" || m.Name == now.Name
}

// learned adds what has become known about the same machine.
func (m PatrolUpdateMachine) learned(now PatrolUpdateMachine) PatrolUpdateMachine {
	if !m.Same(now) {
		return m
	}
	return PatrolUpdateMachine{
		GuestUID: cmp.Or(now.GuestUID, m.GuestUID),
		Name:     cmp.Or(now.Name, m.Name),
		AgentID:  cmp.Or(now.AgentID, m.AgentID),
	}
}

// PatrolUpdateHeld is a reason that can last many windows.
type PatrolUpdateHeld struct {
	Since   time.Time `json:"since"`
	Summary string    `json:"summary"`
	// ByOther is set when the reason is a failed update on another machine. That
	// one needs a person, and this one doesn't.
	ByOther bool `json:"by_other,omitempty"`
}

// patrolBackupTooOld starts a reason that goes on with the age.
const patrolBackupTooOld = "Not installed, because the last backup is "

// samePatrolHold is true for the same reason a day later, when a backup is only
// a day older.
func samePatrolHold(a, b string) bool {
	return a == b || (strings.HasPrefix(a, patrolBackupTooOld) && strings.HasPrefix(b, patrolBackupTooOld))
}

// still keeps when a reason began for as long as it is the same one.
func (h *PatrolUpdateHeld) still(run PatrolUpdateRun, byOther bool) *PatrolUpdateHeld {
	held := &PatrolUpdateHeld{Since: run.At, Summary: run.Summary, ByOther: byOther}
	if h != nil && samePatrolHold(h.Summary, run.Summary) {
		held.Since = h.Since
	}
	return held
}

// PatrolUpdateAsk is a person who doesn't want to wait for the next window.
type PatrolUpdateAsk struct {
	At time.Time `json:"at"`
	By string    `json:"by,omitempty"`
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
	// Waited is set while another machine tries the same updates first.
	Waited bool `json:"waited,omitempty"`
	// Looking is set while Patrol only looks for new updates.
	Looking bool `json:"looking,omitempty"`
	// GapSince is when Patrol first could not update it in this window.
	GapSince time.Time `json:"gap_since,omitzero"`
	// Name is what the resource was called. A container is gone for a moment
	// when it has just been updated.
	Name string `json:"name,omitempty"`
	// Updates says what is being installed.
	Updates string `json:"updates,omitempty"`
	// Packages names all of it.
	Packages []string `json:"packages,omitempty"`
	// Worked are the signs of life that were good before the update.
	Worked []string `json:"worked,omitempty"`
	// Previous is the image a container ran before the update.
	Previous string `json:"previous,omitempty"`
	// Backup is when the last backup from before the update was made. One made
	// after it can hold what the update broke.
	Backup time.Time `json:"backup,omitzero"`
}

// underWay is true while an update is being prepared or carried out. A request
// that never became an action is left over from a stop of Pulse.
func (p PatrolUpdateProgress) underWay(now time.Time) bool {
	return p.ActionID != "" || (p.RequestID != "" && now.Sub(p.StartedAt) < patrolUpdatePreparing)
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
	// Packages are the ones Patrol installed or tried to, as "name version", or
	// the image a container got.
	Packages []string `json:"packages,omitempty"`
	// StillWorked is set once what worked before still did a while later.
	StillWorked bool `json:"still_worked,omitempty"`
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

func (p PatrolUpdatePlan) sameSchedule(other PatrolUpdatePlan) bool {
	return slices.Equal(p.Days, other.Days) && p.StartMinute == other.StartMinute && p.EndMinute == other.EndMinute &&
		p.Timezone == other.Timezone && p.BackupDays == other.BackupDays
}

func (p PatrolUpdatePlan) windowMinutes() int {
	return (p.EndMinute - p.StartMinute + 24*60) % (24 * 60)
}

// patrolUpdateAskFor is how long Patrol tries when a person asked for it now.
// Many machines take turns, so the last of them may have to wait a while.
const patrolUpdateAskFor = 4 * time.Hour

// OpenWindow returns when the window that contains now started. A person who
// asks for the updates now opens one of its own.
func (p PatrolUpdatePlan) OpenWindow(now time.Time) (time.Time, bool) {
	if p.asked(now) {
		return p.Asked.At, true
	}
	return p.scheduledWindow(now)
}

func (p PatrolUpdatePlan) asked(now time.Time) bool {
	if p.Asked == nil || now.Before(p.Asked.At) || !now.Before(p.Asked.At.Add(patrolUpdateAskFor)) {
		return false
	}
	// It is over once Patrol has done it, and does not cover what comes later.
	return !(p.Progress.Done && p.Progress.Window.Equal(p.Asked.At))
}

// AskedBy says who asked for the updates now, while Patrol is acting on that.
func (p PatrolUpdatePlan) AskedBy(now time.Time) (string, bool) {
	if !p.asked(now) {
		return "", false
	}
	return p.Asked.By, true
}

func (p PatrolUpdatePlan) scheduledWindow(now time.Time) (time.Time, bool) {
	location, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.Time{}, false
	}
	local := now.In(location)
	// A window that runs past midnight belongs to the day it started on.
	for back := range 2 {
		if start, _, open := p.windowOn(local, back); open {
			return start, true
		}
	}
	return time.Time{}, false
}

// lastWindow is the start of the last scheduled window that is over.
func (p PatrolUpdatePlan) lastWindow(now time.Time) (time.Time, bool) {
	location, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.Time{}, false
	}
	local := now.In(location)
	for back := range 9 {
		if start, end, _ := p.windowOn(local, back); !end.IsZero() && !now.Before(end) {
			return start, true
		}
	}
	return time.Time{}, false
}

// windowOn returns the first opening and final closing on a scheduled day.
// When the clock goes back the window can open twice, with a closed stretch
// between. Both openings share the same start so Patrol installs only once.
func (p PatrolUpdatePlan) windowOn(local time.Time, daysBack int) (start, end time.Time, open bool) {
	// Use UTC for the clock face alone. Constructing a skipped or repeated
	// time in the local zone lets time.Date pick either side of the change.
	year, month, day := local.Date()
	from := time.Date(year, month, day-daysBack, 0, p.StartMinute, 0, 0, time.UTC)
	if len(p.Days) != 0 && !slices.Contains(p.Days, patrolUpdateWeekdays[from.Weekday()]) {
		return
	}
	to := from.Add(time.Duration(p.windowMinutes()) * time.Minute)

	// Every zone is within a day of UTC. For each offset, keep only the
	// part of the selected hours during which that offset was in effect.
	for at := from.Add(-24 * time.Hour); at.Before(to.Add(24 * time.Hour)); {
		zone := at.In(local.Location())
		_, seconds := zone.Zone()
		_, next := zone.ZoneBounds()
		offset := time.Duration(seconds) * time.Second
		a, b := from.Add(-offset), to.Add(-offset)
		if a.Before(at) {
			a = at
		}
		if !next.IsZero() && next.Before(b) {
			b = next.UTC()
		}
		if a.Before(b) {
			if start.IsZero() {
				start = a
			}
			end = b
			open = open || (!local.Before(a) && local.Before(b))
		}
		if !next.After(at) {
			break
		}
		at = next.UTC()
	}
	return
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

// Save stores a person's schedule. A stop after a failure, and the machine the
// schedule is for, change only when the person lets Patrol carry on. A run that
// is under way stays tracked.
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
		plan.Stopped = current.Stopped && !plan.CarryOn
		if !plan.CarryOn && !current.Machine.Same(plan.Machine) {
			plan.Machine = current.Machine
		}
		plan.CarryOn, plan.Held = false, nil
		plan.LastRun, plan.Watch, plan.Progress = current.LastRun, current.Watch, PatrolUpdateProgress{}
		if current.Progress.RequestID != "" {
			plan.Progress = current.Progress
		}
		plan.MachineSince = current.MachineSince
		if !current.Machine.sameGuest(plan.Machine) {
			plan.MachineSince = plan.UpdatedAt
		}
		if plan.First {
			// Only one can go first.
			for otherKey, other := range plans {
				if other.First && other.sameSchedule(plan) {
					other.First = false
					plans[otherKey] = other
				}
			}
		}
		plans[key] = plan
		return nil
	})
	return plan, err
}

// Ask opens a window right now, for a person who doesn't want to wait.
func (s *PatrolUpdatePlanStore) Ask(resourceID, by string, revision uint64, now time.Time) error {
	if s == nil {
		return errors.New("patrol update storage is unavailable")
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		key := canonicalPatrolScopeToken(resourceID)
		plan, found := plans[key]
		switch {
		case !found:
			return fmt.Errorf("%w: Patrol doesn't keep this updated yet.", ErrPatrolUpdatePlanInvalid)
		case plan.Revision != revision:
			return ErrPatrolUpdatePlanConflict
		case plan.Stopped:
			return fmt.Errorf("%w: Patrol stopped here after an update went wrong. Let it carry on first.", ErrPatrolUpdatePlanInvalid)
		case plan.Progress.underWay(now):
			return fmt.Errorf("%w: Patrol is already working on it.", ErrPatrolUpdatePlanInvalid)
		case plan.Watch != nil:
			return fmt.Errorf("%w: Patrol is still checking the last update here.", ErrPatrolUpdatePlanInvalid)
		}
		plan.Asked, plan.Progress = &PatrolUpdateAsk{At: now.UTC(), By: by}, PatrolUpdateProgress{}
		plans[key] = plan
		return nil
	})
}

// Delete removes the schedules under all these IDs, which mean one resource.
func (s *PatrolUpdatePlanStore) Delete(resourceIDs ...string) error {
	if s == nil {
		return errors.New("patrol update storage is unavailable")
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		for _, id := range resourceIDs {
			delete(plans, canonicalPatrolScopeToken(id))
		}
		return nil
	})
}

// forgetAsked withdraws every request to update now. What was asked before all
// changes were stopped is not meant to start when they are allowed again.
func (s *PatrolUpdatePlanStore) forgetAsked() error {
	if s == nil {
		return nil
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		for key, plan := range plans {
			plan.Asked = nil
			plans[key] = plan
		}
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
	if plan, found := s.Get(from); !found || plan.Progress.ActionID != "" {
		return nil
	}
	return s.change(func(plans map[string]PatrolUpdatePlan) error {
		oldKey, newKey := canonicalPatrolScopeToken(from), canonicalPatrolScopeToken(to)
		plan := plans[oldKey]
		if plan.Progress.ActionID != "" {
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
