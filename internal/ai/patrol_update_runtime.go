package ai

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/rs/zerolog/log"
)

const (
	patrolUpdateRetryAfter = 10 * time.Minute
	// A machine that is busy at three, with backups for example, is often free
	// at half past four. After the first tries, the rest are spread so that they
	// last through a window of two hours.
	patrolUpdateQuickAttempts   = 2
	patrolUpdateLaterRetryAfter = 15 * time.Minute
	patrolUpdateMaxAttempts     = 8
	// patrolUpdateRecheck is how often Patrol asks about an update whose agent
	// went quiet, which is normal while its machine restarts services.
	patrolUpdateRecheck = 2 * time.Minute
	patrolUpdateLost    = time.Hour
	// patrolUpdateGapGrace is how long something may be missing before Patrol
	// writes down that it could not update.
	patrolUpdateGapGrace = 5 * time.Minute
	// patrolUpdateSettle is how long agents get to report after Pulse started.
	// Until then Pulse can't tell what a machine allows.
	patrolUpdateSettle = 2 * time.Minute

	patrolUpdateFindingIDPrefix = "patrol-update:"
	PatrolUpdateFindingSource   = "patrol-update"
)

// PatrolUpdateFix is setup that lets Patrol install updates somewhere.
type PatrolUpdateFix string

const (
	PatrolUpdateFixAgent    PatrolUpdateFix = "agent"
	PatrolUpdateFixCommands PatrolUpdateFix = "commands"
	PatrolUpdateFixChecks   PatrolUpdateFix = "update_checks"
)

// PatrolUpdateStatus is what is known about the updates of one resource.
type PatrolUpdateStatus struct {
	// ResourceID is the one ID of a resource that can be asked for by several.
	ResourceID string `json:"-"`
	// Machine is the one that has this ID now.
	Machine PatrolUpdateMachine `json:"-"`
	// Changed is set when that is not the one the schedule was made for.
	Changed bool `json:"changed,omitempty"`
	// Gap says why Patrol cannot install updates here. Empty means it can.
	Gap string `json:"gap,omitempty"`
	// Fix names the setup that closes the gap, when a person can close it.
	Fix PatrolUpdateFix `json:"fix,omitempty"`
	// FixHostID is the machine whose Pulse agent needs that setup.
	FixHostID string `json:"fix_host_id,omitempty"`
	// Blocked says why it may not right now, for example a stop for everything.
	Blocked string `json:"blocked,omitempty"`
	// Passing is set when Gap or Blocked may clear up by itself, such as an agent that
	// reconnects.
	Passing bool `json:"passing,omitempty"`
	// Due is set while the window is open and Patrol still means to install.
	Due bool `json:"due,omitempty"`
	// Behind is set while the machine's last report is from before the updates
	// Patrol installed there.
	Behind bool `json:"-"`
	// Installing is set while Patrol installs updates here.
	Installing bool `json:"installing,omitempty"`
	// NeedsPro is set when the license does not cover installing.
	NeedsPro       bool `json:"needs_pro,omitempty"`
	Waiting        int  `json:"waiting"`
	KeptBack       int  `json:"kept_back,omitempty"`
	RebootRequired bool `json:"reboot_required,omitempty"`
	// Packages holds each package that is waiting as "name version", for the
	// record of what was installed.
	Packages []string `json:"-"`
	// Image is the one a container would move to.
	Image string `json:"-"`
	// Previous is the image a container runs before the update.
	Previous string `json:"-"`
	// CheckedAt is when the machine counted what is waiting, where it said so.
	CheckedAt time.Time `json:"-"`
	// CanCheck is set when nothing is waiting as far as the machine knows, and
	// it can be asked to look again. Many never refresh their package lists.
	CanCheck bool `json:"-"`
	// StaleLists is set when nothing seems to wait, but only because the
	// package lists are missing or over a month old.
	StaleLists bool `json:"stale_lists,omitempty"`
	// LocalLists limits an empty count to what APT found on disk.
	LocalLists bool `json:"local_lists,omitempty"`
	// CheckMissed means a scheduled check could not confirm that count.
	CheckMissed bool `json:"check_missed,omitempty"`
	// Guest is set when a Proxmox backup could protect the resource.
	Guest      bool      `json:"guest,omitempty"`
	LastBackup time.Time `json:"last_backup,omitzero"`
}

// PatrolUpdateSubject is one thing whose updates could be handed to Patrol.
type PatrolUpdateSubject struct {
	ResourceID string             `json:"resource_id"`
	Name       string             `json:"name"`
	Type       string             `json:"type"`
	Status     PatrolUpdateStatus `json:"status"`
	Plan       *PatrolUpdatePlan  `json:"plan,omitempty"`
	// Repeats is set for the agent inside a guest that is listed itself. It is
	// left out unless someone gave it a schedule.
	Repeats bool `json:"-"`
}

// PatrolUpdateInstaller installs updates through the same reviewed actions that
// a person uses. The API layer provides it.
type PatrolUpdateInstaller interface {
	UpdateStatus(ctx context.Context, resourceID string) PatrolUpdateStatus
	// UpdateSubjects lists everything that has software of its own. It leaves
	// Blocked empty, because finding that out takes a while for each.
	UpdateSubjects(ctx context.Context) ([]PatrolUpdateSubject, error)
	InstallUpdates(ctx context.Context, plan PatrolUpdatePlan, request PatrolUpdateRequest) PatrolUpdateRun
}

// PatrolUpdateRequest is one attempt at installing updates.
type PatrolUpdateRequest struct {
	ID string
	// CheckOnly asks to look for new updates and to install nothing.
	CheckOnly bool
	// Contents is what Patrol decided to install. Empty where nobody can name it.
	Contents []string
	// ActionID is set to continue an attempt that Pulse lost sight of.
	ActionID string
	// Planned is told the action before it starts. An error stops it.
	Planned func(actionID string) error
	// Allowed is asked right before anything is changed.
	Allowed func(time.Time) bool
	// BackupGap rechecks a required backup against the guest at dispatch.
	BackupGap func(context.Context, PatrolUpdateStatus, time.Time) string
}

func (p *PatrolService) SetUpdateInstaller(installer PatrolUpdateInstaller) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updateInstaller = installer
	p.updatesFrom = time.Now().Add(patrolUpdateSettle)
}

func (p *PatrolService) SetUpdatePlanStore(store *PatrolUpdatePlanStore) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updatePlans = store
}

func (p *PatrolService) GetUpdatePlanStore() *PatrolUpdatePlanStore {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.updatePlans
}

// UpdateStatus says what Patrol can do about the updates of a resource.
func (p *PatrolService) UpdateStatus(ctx context.Context, resourceID string) (PatrolUpdateStatus, bool) {
	p.mu.RLock()
	installer := p.updateInstaller
	p.mu.RUnlock()
	if installer == nil {
		return PatrolUpdateStatus{}, false
	}
	var plan *PatrolUpdatePlan
	if store := p.GetUpdatePlanStore(); store != nil {
		if found, ok := store.Get(resourceID); ok {
			plan = &found
		}
	}
	return p.settledUpdateStatus(installer.UpdateStatus(ctx, resourceID), plan, time.Now()), true
}

// PatrolUpdateGone is the gap of something that is not among the resources.
const PatrolUpdateGone = "Pulse no longer sees this."

// comesBack is true right around an update. A container is replaced by a new
// one then, which Pulse sees with the next report.
func (p PatrolUpdatePlan) comesBack(now time.Time) bool {
	return p.Progress.ActionID != "" || (p.LastRun != nil && now.Sub(p.LastRun.At) < patrolUpdateGapGrace)
}

// lastKnownName is for something Pulse doesn't see now.
func (p *PatrolService) lastKnownName(plan PatrolUpdatePlan) string {
	p.mu.RLock()
	follower := p.containerFollower
	p.mu.RUnlock()
	if name := follower.nameOf(plan.ResourceID); name != "" {
		return name
	}
	return cmp.Or(plan.Progress.Name, plan.Machine.Name)
}

// settledUpdateStatus leaves out what the machine has not caught up with yet.
func (p *PatrolService) settledUpdateStatus(status PatrolUpdateStatus, plan *PatrolUpdatePlan, now time.Time) PatrolUpdateStatus {
	p.mu.RLock()
	from := p.updatesFrom
	p.mu.RUnlock()
	if status.Gap == PatrolUpdateGone {
		if plan != nil && (now.Before(from) || plan.comesBack(now)) {
			status.Gap, status.Passing = "Pulse is waiting for it to report again.", true
			status.Installing = plan.Progress.ActionID != "" && !plan.Progress.Looking
		}
		return status
	}
	if status.Fix == PatrolUpdateFixCommands && now.Before(from) {
		// An agent says whether it takes commands only once it has reconnected.
		status.Gap, status.Fix, status.FixHostID = "Pulse has just started and is waiting for its agent to report.", "", ""
	}
	if plan != nil && plan.countsInstalled(status) {
		status.Waiting, status.Packages, status.Behind = 0, nil, true
	}
	if plan != nil {
		status = plan.forItsMachine(status)
		// A failed refresh leaves the previous local count in place. Keep the
		// retry available even while we cannot vouch for that count.
		status.CheckMissed = status.CanCheck && !status.Changed && plan.Progress.Looking &&
			!plan.Progress.Checked && plan.LastRun != nil && plan.LastRun.State == PatrolUpdateSkipped
		status.LocalLists = status.LocalLists && (status.Changed || !plan.refreshedLists())
	}
	status.Due = plan != nil && plan.due(now)
	status.Installing = plan != nil && plan.Progress.ActionID != "" && !plan.Progress.Looking
	return status
}

// refreshedLists is true when Patrol's last run fetched the package lists
// itself. Both a check and an install end well only after a complete refresh.
func (p PatrolUpdatePlan) refreshedLists() bool {
	return p.LastRun != nil && (p.LastRun.State == PatrolUpdateChecked || p.LastRun.State == PatrolUpdateInstalled)
}

// forItsMachine stops a schedule from passing to another machine.
func (p PatrolUpdatePlan) forItsMachine(status PatrolUpdateStatus) PatrolUpdateStatus {
	if !p.Machine.Same(status.Machine) {
		status.Changed, status.Passing = true, false
		status.Blocked = "This may be another machine than the one you chose. Let Patrol carry on if it should keep this one updated."
	}
	return status
}

// mergeSchedule moves a schedule that was saved under another ID of the same
// resource. One machine has one schedule.
func mergeSchedule(store *PatrolUpdatePlanStore, plan PatrolUpdatePlan, status PatrolUpdateStatus) bool {
	if status.ResourceID == "" || canonicalPatrolScopeToken(status.ResourceID) == canonicalPatrolScopeToken(plan.ResourceID) {
		return false
	}
	if err := store.move(plan.ResourceID, status.ResourceID); err != nil {
		log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: failed to merge two schedules")
	}
	return true
}

// learnMachine remembers which machine a schedule is for. One saved before
// Pulse kept that adopts the machine that is there.
func (p *PatrolService) learnMachine(store *PatrolUpdatePlanStore, plan PatrolUpdatePlan, status PatrolUpdateStatus) {
	learned := plan.Machine.learned(status.Machine)
	// Without a way to update it, nothing says yet which agent would.
	if status.Gap != "" || learned == plan.Machine {
		return
	}
	if err := store.record(plan.ResourceID, func(current *PatrolUpdatePlan) {
		current.Machine = current.Machine.learned(status.Machine)
	}); err != nil {
		log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: failed to remember which machine a schedule is for")
	}
}

// due is true while the window is open and Patrol has tries left in it.
func (p PatrolUpdatePlan) due(now time.Time) bool {
	window, open := p.OpenWindow(now)
	return open && !p.Stopped && !(p.Progress.Done && p.Progress.Window.Equal(window))
}

// countsInstalled is true while a machine's count is from before Patrol's last
// update there, so it still counts what has been installed.
func (p PatrolUpdatePlan) countsInstalled(status PatrolUpdateStatus) bool {
	return p.LastRun != nil && p.LastRun.State == PatrolUpdateInstalled &&
		!status.CheckedAt.IsZero() && status.CheckedAt.Before(p.LastRun.At)
}

// UpdateSubjects lists everything whose updates could be handed to Patrol, with
// the schedules people set. A schedule for something that is gone is listed too,
// so that it can be removed.
func (p *PatrolService) UpdateSubjects(ctx context.Context) ([]PatrolUpdateSubject, error) {
	p.mu.RLock()
	installer, store := p.updateInstaller, p.updatePlans
	p.mu.RUnlock()
	if installer == nil || store == nil {
		return nil, errors.New("patrol updates are unavailable")
	}
	subjects, err := installer.UpdateSubjects(ctx)
	if err != nil {
		return nil, err
	}
	plans := make(map[string]PatrolUpdatePlan)
	for _, plan := range store.List() {
		plans[canonicalPatrolScopeToken(plan.ResourceID)] = plan
	}
	listed := make([]PatrolUpdateSubject, 0, len(subjects))
	for _, subject := range subjects {
		key := canonicalPatrolScopeToken(subject.ResourceID)
		if plan, found := plans[key]; found {
			subject.Plan = &plan
			delete(plans, key)
		} else if subject.Repeats {
			continue
		}
		subject.Status = p.settledUpdateStatus(subject.Status, subject.Plan, time.Now())
		listed = append(listed, subject)
	}
	for _, plan := range plans {
		status := p.settledUpdateStatus(installer.UpdateStatus(ctx, plan.ResourceID), &plan, time.Now())
		listed = append(listed, PatrolUpdateSubject{ResourceID: plan.ResourceID, Name: p.lastKnownName(plan), Status: status, Plan: &plan})
	}
	sort.Slice(listed, func(i, j int) bool {
		if left, right := strings.ToLower(listed[i].Name), strings.ToLower(listed[j].Name); left != right {
			return left < right
		}
		return listed[i].ResourceID < listed[j].ResourceID
	})
	return listed, nil
}

// startDueUpdates installs what is due in the background, one resource after
// the other, so that one bad update never hits everything at once.
func (p *PatrolService) startDueUpdates(ctx context.Context, now time.Time) {
	p.mu.RLock()
	store, installer, from := p.updatePlans, p.updateInstaller, p.updatesFrom
	p.mu.RUnlock()
	if store == nil || installer == nil || now.Before(from) || !p.updatesRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer p.updatesRunning.Store(false)
		p.installDueUpdates(ctx, store, installer, now)
	}()
}

// patrolUpdateOrder starts with what a person wants to go first, and then takes
// what was updated longest ago. When a window is too short for everything, it is
// not always the same machine that misses out.
func patrolUpdateOrder(plans []PatrolUpdatePlan) []PatrolUpdatePlan {
	updated := func(plan PatrolUpdatePlan) time.Time {
		if run := plan.LastRun; run != nil && run.State != PatrolUpdateSkipped {
			return run.At
		}
		return time.Time{}
	}
	slices.SortStableFunc(plans, func(a, b PatrolUpdatePlan) int {
		if a.First != b.First {
			if a.First {
				return -1
			}
			return 1
		}
		return updated(a).Compare(updated(b))
	})
	return plans
}

func (p *PatrolService) installDueUpdates(ctx context.Context, store *PatrolUpdatePlanStore, installer PatrolUpdateInstaller, now time.Time) {
	began := time.Now()
	for _, plan := range patrolUpdateOrder(store.List()) {
		if ctx.Err() != nil {
			return
		}
		// The resources before this one may have taken a while, and this
		// schedule may have been changed or removed meanwhile.
		if plan, found := store.Get(plan.ResourceID); found {
			if plan.Watch != nil {
				// Nothing new goes in before it is known how the last one went.
				p.watchUpdate(ctx, store, installer, plan, now.Add(time.Since(began)))
				if plan, found = store.Get(plan.ResourceID); !found || plan.Watch != nil {
					continue
				}
			}
			p.installUpdates(ctx, store, installer, plan, now.Add(time.Since(began)))
		}
	}
}

func (p *PatrolService) installUpdates(ctx context.Context, store *PatrolUpdatePlanStore, installer PatrolUpdateInstaller, plan PatrolUpdatePlan, now time.Time) {
	progress := plan.Progress
	if now.Before(progress.NextTry) {
		return
	}
	if progress.ActionID == "" {
		progress.RequestID = ""
	}
	resuming := progress.RequestID != ""
	if !resuming {
		window, open := plan.OpenWindow(now)
		if !open || plan.Stopped {
			return
		}
		if !progress.Window.Equal(window) {
			progress = PatrolUpdateProgress{Window: window}
		}
		if progress.Done {
			return
		}
	}

	held, byOther := plan.Held, false
	save := func(run *PatrolUpdateRun, stopped bool) {
		if run != nil {
			switch run.State {
			case PatrolUpdateSkipped:
				held = held.still(*run, byOther)
			case PatrolUpdateInstalled, PatrolUpdateFailed:
				held = nil
			}
		}
		if err := store.record(plan.ResourceID, func(current *PatrolUpdatePlan) {
			current.Progress, current.Held = progress, held
			if run != nil {
				current.LastRun = run
			}
			current.Stopped = current.Stopped || stopped
			if run != nil && run.State == PatrolUpdateInstalled {
				current.Watch = &PatrolUpdateWatch{From: run.At, Worked: progress.Worked}
			}
		}); err != nil {
			log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: failed to save progress")
		}
	}

	backupGap := func(ctx context.Context, status PatrolUpdateStatus, at time.Time) string {
		return p.updateBackupGap(ctx, plan, status, at)
	}
	checkOnly := false
	if !resuming {
		status := installer.UpdateStatus(ctx, plan.ResourceID)
		if mergeSchedule(store, plan, status) {
			return
		}
		status = plan.forItsMachine(status)
		p.learnMachine(store, plan, status)
		reason := ""
		checkOnly = status.CanCheck && !progress.Checked
		if status.Gap == "" && !status.Passing {
			progress.GapSince = time.Time{}
		} else if progress.GapSince.IsZero() {
			progress.GapSince = now
		}
		passing := (status.Gap != "" && status.Fix == "") || (status.Passing && status.Waiting > 0)
		switch {
		case passing && now.Sub(progress.GapSince) < patrolUpdateGapGrace:
			// An agent that restarts has nothing to report for a moment.
			progress.NextTry = now.Add(patrolUpdateRecheck)
			save(nil, false)
			return
		case status.Gap != "":
			reason = "Patrol could not update it. " + status.Gap
		case plan.countsInstalled(status):
			progress.NextTry = now.Add(patrolUpdateRecheck)
			save(nil, false)
			return
		case status.NeedsPro:
			reason = "Not installed, because installing updates needs Pulse Pro."
		case status.Changed:
			reason = "Not installed. " + status.Blocked
		case status.Waiting == 0 && !checkOnly:
			// Nothing to do, and nothing worth writing down. Someone who asked
			// meant what was waiting then, not what turns up in the next hours.
			progress.Done = plan.asked(now) && (!progress.Checked || now.Sub(progress.Window) >= patrolUpdateRetryAfter)
			progress.NextTry = now.Add(patrolUpdateRetryAfter)
			held = nil
			save(nil, false)
			return
		case status.Blocked != "":
			reason = "Patrol could not update it. " + status.Blocked
		case !checkOnly:
			if reason = backupGap(ctx, status, now); reason != "" {
				break
			}
			var wait bool
			if wait, reason = p.sameUpdates(store, plan.ResourceID, status.Contents(), now); wait || (reason == "" && p.waitsForFirst(ctx, store, installer, plan, status.Contents(), now)) {
				progress.NextTry, progress.Waited = now.Add(patrolUpdateRecheck), true
				save(nil, false)
				return
			}
			progress.Waited, byOther = false, reason != ""
		}
		if reason != "" {
			progress.NextTry, progress.Waited = now.Add(patrolUpdateRetryAfter), false
			run := PatrolUpdateRun{At: now, State: PatrolUpdateSkipped, Summary: reason}
			save(&run, false)
			if !byOther {
				p.logSkippedUpdate(plan, run, progress.Window)
			}
			return
		}
		progress.Updates, progress.Packages, progress.Worked, progress.Previous, progress.Backup = "", nil, nil, "", time.Time{}
		if !checkOnly {
			progress.Updates, progress.Packages, progress.Previous = status.installedSentence(), status.Contents(), status.Previous
			progress.Worked = p.workingSigns(plan.ResourceID, now)
			progress.Backup = status.LastBackup
		}
		progress.Name = p.updateSubjectName(plan.ResourceID, "")
		progress.Attempt++
		progress.StartedAt = now
		progress.Looking = checkOnly
		progress.RequestID = fmt.Sprintf("patrol-update:%s:%d", plan.ResourceID, now.UnixNano())
		p.rememberContainers(plan.ResourceID)
		// Saved before anything happens, so that a restart asks about this
		// update instead of starting another. Without that, do not start.
		if err := store.record(plan.ResourceID, func(current *PatrolUpdatePlan) { current.Progress = progress }); err != nil {
			log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: not starting without a saved record")
			return
		}
	}

	run := installer.InstallUpdates(ctx, plan, PatrolUpdateRequest{
		ID:        progress.RequestID,
		CheckOnly: checkOnly,
		Contents:  progress.Packages,
		ActionID:  progress.ActionID,
		BackupGap: backupGap,
		Planned: func(actionID string) error {
			progress.ActionID = actionID
			return store.record(plan.ResourceID, func(current *PatrolUpdatePlan) { current.Progress = progress })
		},
		Allowed: func(at time.Time) bool {
			if resuming {
				// It never started, and the backup and what went wrong elsewhere
				// were looked at before Pulse stopped. The next try looks again.
				return false
			}
			current, found := store.Get(plan.ResourceID)
			if !found || current.Stopped || current.Revision != plan.Revision {
				return false
			}
			window, open := current.OpenWindow(at)
			return open && window.Equal(progress.Window)
		},
	})
	if run.At.IsZero() {
		run.At = now
	}
	if run.State == PatrolUpdateRunning && now.Sub(progress.StartedAt) >= patrolUpdateLost {
		run.State = PatrolUpdateFailed
		run.Summary = "Patrol lost contact during the update and can't tell whether it finished."
	}
	if run.State == PatrolUpdateInstalled && progress.Updates != "" {
		run.Summary = progress.Updates
	}
	if run.State == PatrolUpdateInstalled || run.State == PatrolUpdateFailed {
		// An update that failed partway says as much to the other machines as
		// one that broke something afterwards.
		run.Packages = progress.Packages
	}
	switch run.State {
	case PatrolUpdateRunning:
		progress.NextTry = now.Add(patrolUpdateRecheck)
	case PatrolUpdateChecked:
		// The machine's next report says whether there is something to install.
		progress.RequestID, progress.ActionID, progress.NextTry = "", "", now.Add(patrolUpdateRecheck)
		progress.Checked, progress.Attempt = true, 0
	case PatrolUpdateSkipped:
		wait := patrolUpdateRetryAfter
		if progress.Attempt > patrolUpdateQuickAttempts {
			wait = patrolUpdateLaterRetryAfter
		}
		progress.RequestID, progress.ActionID, progress.NextTry = "", "", now.Add(wait)
		progress.Done = progress.Attempt >= patrolUpdateMaxAttempts
	default:
		progress.RequestID, progress.ActionID, progress.NextTry, progress.Done = "", "", time.Time{}, true
	}
	if last := plan.LastRun; run.State == PatrolUpdateChecked && last != nil && last.State == PatrolUpdateInstalled {
		// What was installed says more than that Patrol looked again since.
		save(nil, false)
	} else {
		save(&run, run.State == PatrolUpdateFailed)
	}
	if run.State == PatrolUpdateSkipped {
		p.logSkippedUpdate(plan, run, progress.Window)
	} else {
		p.logUpdate(plan.ResourceID, progress.Name, run)
	}
	if run.State == PatrolUpdateFailed {
		name := p.updateSubjectName(plan.ResourceID, progress.Name)
		title := "Patrol stopped installing updates"
		if name != "" {
			title += " on " + name
		}
		failed := plan
		failed.Progress = progress
		p.raiseUpdateFinding(plan, run, name, title, failed.backupBefore(installer.UpdateStatus(ctx, plan.ResourceID)))
	}
	if run.State == PatrolUpdateInstalled || run.State == PatrolUpdateFailed {
		// What the last round said about waiting updates is no longer true.
		p.MakeRoundNow(time.Now())
	}
}

// Contents is what an update brings, to tell the same one on another machine.
func (s PatrolUpdateStatus) Contents() []string {
	if s.Image != "" {
		return []string{s.Image}
	}
	return s.Packages
}

// installedSentence says what is about to be installed, for when it has been.
func (s PatrolUpdateStatus) installedSentence() string {
	if s.Waiting == 0 || len(s.Packages) == 0 {
		return ""
	}
	const named = 3
	names := make([]string, 0, named)
	for _, pkg := range s.Packages[:min(named, len(s.Packages))] {
		name, _, _ := strings.Cut(pkg, " ")
		names = append(names, name)
	}
	sentence := "Installed " + patrolCount(s.Waiting, "update", "updates") + ": "
	if more := s.Waiting - len(names); more > 0 {
		return sentence + strings.Join(names, ", ") + fmt.Sprintf(" and %d more.", more)
	}
	if last := len(names) - 1; last > 0 {
		return sentence + strings.Join(names[:last], ", ") + " and " + names[last] + "."
	}
	return sentence + names[0] + "."
}

// logSkippedUpdate writes down why nothing was installed, once for as long as it
// is the same reason. A person who asked for the updates now gets an answer in
// any case.
func (p *PatrolService) logSkippedUpdate(plan PatrolUpdatePlan, run PatrolUpdateRun, window time.Time) {
	if held := plan.Held; held != nil && samePatrolHold(held.Summary, run.Summary) {
		last := plan.LastRun
		if !plan.asked(run.At) || (last != nil && last.State == PatrolUpdateSkipped && !last.At.Before(window)) {
			return
		}
	}
	log.Info().Str("resource_id", plan.ResourceID).Str("reason", run.Summary).Msg("Patrol did not update a resource")
	p.logUpdate(plan.ResourceID, "", run)
}

// updateSubjectName is what a resource is called now, or was before the update.
func (p *PatrolService) updateSubjectName(resourceID, before string) string {
	if resource, found := p.watchResources()[canonicalPatrolScopeToken(resourceID)]; found {
		return patrolWatchResourceName(resource)
	}
	return before
}

// patrolPlannedCheck is what a round says about an update schedule.
type patrolPlannedCheck struct {
	PatrolRoundCheck
	// behind is set while the machine has not reported since Patrol's update.
	behind      bool
	checkMissed bool
	// refreshed is set when Patrol fetched the package lists itself.
	refreshed bool
}

// plannedUpdateChecks says for each schedule whether Patrol can do what it was
// asked. An instruction that can't be carried out needs somebody.
func (p *PatrolService) plannedUpdateChecks(now time.Time) map[string]patrolPlannedCheck {
	p.mu.RLock()
	installer, store, from := p.updateInstaller, p.updatePlans, p.updatesFrom
	p.mu.RUnlock()
	if installer == nil || store == nil || len(store.List()) == 0 {
		return nil
	}
	subjects, err := p.UpdateSubjects(context.Background())
	if err != nil {
		log.Warn().Err(err).Msg("Patrol could not check its update schedules")
		return nil
	}
	checks := make(map[string]patrolPlannedCheck)
	for _, subject := range subjects {
		// A failed update already has a finding of its own.
		if subject.Plan == nil || subject.Plan.Stopped {
			continue
		}
		check := PatrolRoundCheck{ID: PatrolRoundUpdates}
		if now.Before(from) {
			check.State, check.Summary = PatrolRoundUnknown, "Pulse has just started and is waiting for fresh data."
		} else {
			if mergeSchedule(store, *subject.Plan, subject.Status) {
				continue
			}
			p.learnMachine(store, *subject.Plan, subject.Status)
			check.State, check.Summary = subject.Plan.keptUp(subject.Status, now)
		}
		checks[canonicalPatrolScopeToken(subject.ResourceID)] = patrolPlannedCheck{
			PatrolRoundCheck: check, behind: subject.Status.Behind, checkMissed: subject.Status.CheckMissed,
			refreshed: !subject.Status.Changed && subject.Plan.refreshedLists(),
		}
	}
	return checks
}

func (p PatrolUpdatePlan) keptUp(status PatrolUpdateStatus, now time.Time) (PatrolRoundState, string) {
	switch {
	case status.NeedsPro:
		return PatrolRoundAttention, "Patrol no longer keeps it updated, because installing updates needs Pulse Pro."
	case status.Fix != "":
		return PatrolRoundAttention, "Patrol can't keep it updated. " + status.Gap
	case status.Changed:
		return PatrolRoundAttention, "Patrol no longer keeps it updated. " + status.Blocked
	}
	// Anything else may sort itself out while a window is open.
	window, open := p.OpenWindow(now)
	pending := status.Gap != "" || status.Waiting > 0 || status.CanCheck
	// What held in an earlier window still does until this one shows otherwise.
	if held := p.Held; pending && held != nil && (!open || held.Since.Before(window)) {
		if held.ByOther {
			return PatrolRoundNote, held.Summary
		}
		return PatrolRoundAttention, held.Summary
	}
	if status.Gap != "" {
		return PatrolRoundUnknown, "Patrol can't tell whether it is up to date. " + status.Gap
	}
	if status.CheckMissed {
		return PatrolRoundUnknown, "Patrol couldn't check for new updates last time."
	}
	if !open && status.Waiting > 0 && p.missedWindow(now) {
		return PatrolRoundNote, "Patrol did not get to its updates in the last window. It tries again in the next one. If this keeps happening, choose longer hours."
	}
	return PatrolRoundOK, "Patrol keeps it updated."
}

// missedWindow is true when Patrol installed nothing in the last window because it
// was not running, was busy elsewhere or was still waiting for its turn.
func (p PatrolUpdatePlan) missedWindow(now time.Time) bool {
	last, found := p.lastWindow(now)
	if !found || last.Before(p.UpdatedAt) || p.Progress.Window.After(last) {
		return false
	}
	return p.Progress.Window.Before(last) || p.Progress.Waited
}

// patrolBackupClockSkew is how far a Proxmox clock may run ahead.
const patrolBackupClockSkew = 5 * time.Minute

// Guest sync gives us a completion date. Require the successful point in
// recovery history to meet the same age and machine limits at both checks.
func (p *PatrolService) updateBackupGap(ctx context.Context, plan PatrolUpdatePlan, status PatrolUpdateStatus, now time.Time) string {
	if gap := plan.backupGap(status, now); gap != "" || plan.BackupDays == 0 {
		return gap
	}
	p.mu.RLock()
	read := p.backupPostures
	p.mu.RUnlock()
	const unknown = "Not installed, because Pulse can't check the latest backup of this guest."
	if read == nil {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, patrolRoundBackupTimeout)
	defer cancel()
	postures, complete := read(ctx, []string{plan.ResourceID})
	latest, found := postures[plan.ResourceID]
	if !complete || !found || ctx.Err() != nil {
		return unknown
	}
	if latest.LatestBackupFailed || latest.Reason == recoverymodel.ProtectionReasonSourceFailed {
		return "Not installed, because the latest backup of this guest failed."
	}
	if latest.LatestBackupDamaged() {
		return "Not installed, because the latest backup of this guest failed verification."
	}
	if latest.LastSuccessfulPointAt == nil {
		return unknown
	}
	switch latest.Reason {
	case recoverymodel.ProtectionReasonHistoryUnreadable, recoverymodel.ProtectionReasonNoHistory,
		recoverymodel.ProtectionReasonNoBackup, recoverymodel.ProtectionReasonSnapshotsOnly:
		return unknown
	}
	status.LastBackup = *latest.LastSuccessfulPointAt
	return plan.backupGap(status, now)
}

// backupGap says which backup is missing before Patrol may change a guest.
func (p PatrolUpdatePlan) backupGap(status PatrolUpdateStatus, now time.Time) string {
	if p.BackupDays == 0 {
		return ""
	}
	if !status.Guest {
		return "Not installed, because the schedule asks for a recent backup and Pulse can't see one here."
	}
	// A date ahead of the clock says nothing about how old the backup is.
	if status.LastBackup.IsZero() || status.LastBackup.After(now.Add(patrolBackupClockSkew)) {
		return "Not installed, because Pulse has not seen a backup of this guest."
	}
	if status.LastBackup.Before(p.MachineSince) {
		return "Not installed, because Pulse has not seen a backup of it since you chose this guest."
	}
	if now.Sub(status.LastBackup) > time.Duration(p.BackupDays)*24*time.Hour {
		return patrolBackupTooOld + formatPatrolWatchAge(now.Sub(status.LastBackup)) + " old."
	}
	return ""
}

func (p *PatrolService) raiseUpdateFinding(plan PatrolUpdatePlan, run PatrolUpdateRun, name, title, help string) {
	others := ""
	if len(p.GetUpdatePlanStore().List()) > 1 && len(run.Packages) > 0 {
		others = " Until then, no other machine gets these updates from Patrol either."
	}
	finding := &Finding{
		ID:           fmt.Sprintf("%s%s:%d", patrolUpdateFindingIDPrefix, plan.ResourceID, run.At.Unix()),
		Key:          "patrol-update-failed",
		Severity:     FindingSeverityWarning,
		Category:     FindingCategoryReliability,
		ResourceID:   plan.ResourceID,
		ResourceName: name,
		Title:        title,
		Description: run.Summary + " " + help + "Patrol will not install more updates here until you let it carry on, on the Patrol page under Your instructions." + others +
			" You asked Patrol to keep this updated " + plan.Schedule() + ".",
		Source:     PatrolUpdateFindingSource,
		DetectedAt: run.At,
		LastSeenAt: run.At,
	}
	if resource, found := p.watchResources()[canonicalPatrolScopeToken(plan.ResourceID)]; found {
		finding.ResourceType = string(resource.Type)
		if resource.Proxmox != nil {
			finding.Node = resource.Proxmox.NodeName
		}
	}
	p.recordFinding(finding)
}

// IsPatrolRequestedFinding reports whether a finding exists because of an
// instruction from a person, and not because Patrol noticed something.
func IsPatrolRequestedFinding(f *Finding) bool {
	return IsPatrolWatchFinding(f) || (f != nil && strings.HasPrefix(f.ID, patrolUpdateFindingIDPrefix))
}

// SaveUpdatePlan stores a person's schedule. With CarryOn it is also how they
// tell Patrol to go on after an update failed.
func (p *PatrolService) SaveUpdatePlan(plan PatrolUpdatePlan, now time.Time) (PatrolUpdatePlan, error) {
	saved, err := p.GetUpdatePlanStore().Save(plan, now)
	if err == nil {
		p.rememberContainers(saved.ResourceID)
		p.resolveSettledUpdateFindings()
		p.LookAgainSoon()
	}
	return saved, err
}

// UpdateNow installs what is waiting without waiting for the next window. All
// other conditions of the schedule still hold.
func (p *PatrolService) UpdateNow(resourceID, by string, revision uint64, now time.Time) error {
	return p.GetUpdatePlanStore().Ask(resourceID, by, revision, now)
}

// ForgetAskedUpdates withdraws every request to update now.
func (p *PatrolService) ForgetAskedUpdates() error {
	return p.GetUpdatePlanStore().forgetAsked()
}

// DeleteUpdatePlan ends the updates of a resource, under every ID it is known by.
func (p *PatrolService) DeleteUpdatePlan(ctx context.Context, resourceID string) error {
	store, ids := p.GetUpdatePlanStore(), []string{resourceID}
	if status, available := p.UpdateStatus(ctx, resourceID); available && status.ResourceID != "" {
		ids = append(ids, status.ResourceID)
		for _, plan := range store.List() {
			if other, _ := p.UpdateStatus(ctx, plan.ResourceID); other.ResourceID == status.ResourceID {
				ids = append(ids, plan.ResourceID)
			}
		}
	}
	err := store.Delete(ids...)
	if err == nil {
		p.resolveSettledUpdateFindings()
		p.LookAgainSoon()
	}
	return err
}

// LookAgainSoon makes the next round due, so that what it says doesn't stay
// behind for minutes after someone changed a schedule or set a resource aside.
func (p *PatrolService) LookAgainSoon() {
	if p == nil || p.rounds == nil {
		return
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	p.rounds.nextAt = time.Time{}
}

// moveUpdateFindings keeps the finding of a failed update open on a container
// that was recreated, for as long as Patrol still holds back its updates.
func (p *PatrolService) moveUpdateFindings(from, to string) {
	if plan, found := p.GetUpdatePlanStore().Get(to); !found || !plan.Stopped {
		return
	}
	for _, finding := range p.findings.GetAll(nil) {
		if finding.ResolvedAt != nil || !strings.HasPrefix(finding.ID, patrolUpdateFindingIDPrefix) ||
			canonicalPatrolScopeToken(finding.ResourceID) != canonicalPatrolScopeToken(from) {
			continue
		}
		// People were already told, so this one isn't announced again.
		finding.ID = fmt.Sprintf("%s%s:%d", patrolUpdateFindingIDPrefix, to, finding.DetectedAt.Unix())
		finding.ResourceID = to
		p.findings.Add(finding)
		if stored := p.findings.Get(finding.ID); stored != nil && p.unifiedFindingCallback != nil {
			p.unifiedFindingCallback(stored)
		}
	}
}

// resolveSettledUpdateFindings closes the findings of failed updates that no
// longer hold a schedule back. Nothing else would ever clear them.
func (p *PatrolService) resolveSettledUpdateFindings() {
	store := p.GetUpdatePlanStore()
	for _, finding := range p.findings.GetAll(nil) {
		if finding.ResolvedAt != nil || !strings.HasPrefix(finding.ID, patrolUpdateFindingIDPrefix) {
			continue
		}
		if plan, found := store.Get(finding.ResourceID); !found || !plan.Stopped {
			p.resolveOwnFinding(finding.ID, "The update schedule was changed.")
		}
	}
}
