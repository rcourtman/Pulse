package ai

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	patrolUpdateRetryAfter  = 10 * time.Minute
	patrolUpdateMaxAttempts = 3
	// patrolUpdateRecheck is how often Patrol asks about an update whose agent
	// went quiet, which is normal while its machine restarts services.
	patrolUpdateRecheck = 2 * time.Minute
	patrolUpdateLost    = time.Hour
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
	// Gap says why Patrol cannot install updates here. Empty means it can.
	Gap string `json:"gap,omitempty"`
	// Fix names the setup that closes the gap, when a person can close it.
	Fix PatrolUpdateFix `json:"fix,omitempty"`
	// FixHostID is the machine whose Pulse agent needs that setup.
	FixHostID string `json:"fix_host_id,omitempty"`
	// Blocked says why it may not right now, for example a stop for everything.
	Blocked string `json:"blocked,omitempty"`
	// NeedsPro is set when the license does not cover installing.
	NeedsPro       bool `json:"needs_pro,omitempty"`
	Waiting        int  `json:"waiting"`
	RebootRequired bool `json:"reboot_required,omitempty"`
	// CanCheck is set when nothing is waiting as far as the machine knows, and
	// it can be asked to look again. Many never refresh their package lists.
	CanCheck bool `json:"-"`
	// StaleLists is set when nothing seems to wait, but only because the
	// package lists are missing or over a month old.
	StaleLists bool `json:"stale_lists,omitempty"`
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
	// ActionID is set to continue an attempt that Pulse lost sight of.
	ActionID string
	// Planned is told the action before it starts. An error stops it.
	Planned func(actionID string) error
	// Allowed is asked right before anything is changed.
	Allowed func(time.Time) bool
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
	return installer.UpdateStatus(ctx, resourceID), true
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
		listed = append(listed, subject)
	}
	for _, plan := range plans {
		status := installer.UpdateStatus(ctx, plan.ResourceID)
		listed = append(listed, PatrolUpdateSubject{ResourceID: plan.ResourceID, Status: status, Plan: &plan})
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

func (p *PatrolService) installDueUpdates(ctx context.Context, store *PatrolUpdatePlanStore, installer PatrolUpdateInstaller, now time.Time) {
	began := time.Now()
	for _, plan := range store.List() {
		if ctx.Err() != nil {
			return
		}
		// The resources before this one may have taken a while, and this
		// schedule may have been changed or removed meanwhile.
		if plan, found := store.Get(plan.ResourceID); found {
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

	save := func(run *PatrolUpdateRun, stopped bool) {
		if err := store.record(plan.ResourceID, func(current *PatrolUpdatePlan) {
			current.Progress = progress
			if run != nil {
				current.LastRun = run
			}
			current.Stopped = current.Stopped || stopped
		}); err != nil {
			log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: failed to save progress")
		}
	}

	checkOnly := false
	if !resuming {
		status := installer.UpdateStatus(ctx, plan.ResourceID)
		reason := status.Gap
		checkOnly = status.CanCheck && !progress.Checked
		switch {
		case reason != "":
		case status.NeedsPro:
			reason = "Not installed, because installing updates needs Pulse Pro."
		case status.Waiting == 0 && !checkOnly:
			// Nothing to do, and nothing worth writing down.
			progress.NextTry = now.Add(patrolUpdateRetryAfter)
			save(nil, false)
			return
		case status.Blocked != "":
			reason = status.Blocked
		case !checkOnly:
			reason = plan.backupGap(status, now)
		}
		if reason != "" {
			progress.NextTry = now.Add(patrolUpdateRetryAfter)
			save(&PatrolUpdateRun{At: now, State: PatrolUpdateSkipped, Summary: reason}, false)
			return
		}
		progress.Attempt++
		progress.StartedAt = now
		progress.RequestID = fmt.Sprintf("patrol-update:%s:%d", plan.ResourceID, now.UnixNano())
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
		ActionID:  progress.ActionID,
		Planned: func(actionID string) error {
			progress.ActionID = actionID
			return store.record(plan.ResourceID, func(current *PatrolUpdatePlan) { current.Progress = progress })
		},
		Allowed: func(at time.Time) bool {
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
	switch run.State {
	case PatrolUpdateRunning:
		progress.NextTry = now.Add(patrolUpdateRecheck)
	case PatrolUpdateChecked:
		// The machine's next report says whether there is something to install.
		progress.RequestID, progress.ActionID, progress.NextTry = "", "", now.Add(patrolUpdateRecheck)
		progress.Checked, progress.Attempt = true, 0
	case PatrolUpdateSkipped:
		progress.RequestID, progress.ActionID, progress.NextTry = "", "", now.Add(patrolUpdateRetryAfter)
		progress.Done = progress.Attempt >= patrolUpdateMaxAttempts
	default:
		progress.RequestID, progress.ActionID, progress.NextTry, progress.Done = "", "", time.Time{}, true
	}
	save(&run, run.State == PatrolUpdateFailed)
	p.logUpdate(plan.ResourceID, run)
	if run.State == PatrolUpdateFailed {
		p.raiseUpdateFinding(plan, run)
	}
}

// backupGap says which backup is missing before Patrol may change a guest.
func (p PatrolUpdatePlan) backupGap(status PatrolUpdateStatus, now time.Time) string {
	if p.BackupDays == 0 || !status.Guest {
		return ""
	}
	if status.LastBackup.IsZero() {
		return "Not installed, because Pulse has not seen a backup of this guest."
	}
	if now.Sub(status.LastBackup) > time.Duration(p.BackupDays)*24*time.Hour {
		return fmt.Sprintf("Not installed, because the last backup is %s old.", formatPatrolWatchAge(now.Sub(status.LastBackup)))
	}
	return ""
}

func (p *PatrolService) raiseUpdateFinding(plan PatrolUpdatePlan, run PatrolUpdateRun) {
	finding := &Finding{
		ID:         fmt.Sprintf("%s%s:%d", patrolUpdateFindingIDPrefix, plan.ResourceID, run.At.Unix()),
		Key:        "patrol-update-failed",
		Severity:   FindingSeverityWarning,
		Category:   FindingCategoryReliability,
		ResourceID: plan.ResourceID,
		Title:      "Updates did not finish",
		Description: run.Summary + " Patrol will not install more updates here until you save its schedule again." +
			" You asked Patrol to keep this updated " + plan.Schedule() + ".",
		Source:     PatrolUpdateFindingSource,
		DetectedAt: run.At,
		LastSeenAt: run.At,
	}
	if resource, found := p.watchResources()[canonicalPatrolScopeToken(plan.ResourceID)]; found {
		finding.ResourceName = patrolWatchResourceName(resource)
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

// SaveUpdatePlan stores a person's schedule. Saving is also how they tell
// Patrol to carry on after an update failed.
func (p *PatrolService) SaveUpdatePlan(plan PatrolUpdatePlan, now time.Time) (PatrolUpdatePlan, error) {
	saved, err := p.GetUpdatePlanStore().Save(plan, now)
	if err == nil {
		p.resolveSettledUpdateFindings()
	}
	return saved, err
}

func (p *PatrolService) DeleteUpdatePlan(resourceID string) error {
	err := p.GetUpdatePlanStore().Delete(resourceID)
	if err == nil {
		p.resolveSettledUpdateFindings()
	}
	return err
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
			p.resolveWatchFinding(finding.ID, "The update schedule was changed.")
		}
	}
}
