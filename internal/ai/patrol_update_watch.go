package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// A package manager is content once the packages are in place. Whether what a
// person runs there still works shows only afterwards, so Patrol keeps looking
// for a while at everything that worked before the update.

const (
	// patrolUpdateWatchFrom leaves services time to restart.
	patrolUpdateWatchFrom = 2 * time.Minute
	patrolUpdateWatchFor  = 15 * time.Minute
	// patrolUpdateWatchMax is how long Patrol waits for data it needs to tell.
	patrolUpdateWatchMax = 30 * time.Minute
	// patrolUpdateTroubleFor is how long something has to be wrong, so that a
	// slow start is not taken for a broken update.
	patrolUpdateTroubleFor = 3 * time.Minute
	// patrolUpdateSameFor is how long one machine's update says something about
	// the same packages on another.
	patrolUpdateSameFor = 24 * time.Hour

	// patrolUpdatePreparing is longer than an update takes to become an action.
	patrolUpdatePreparing = 10 * time.Minute

	patrolUpdateSignRunning = "running"
	patrolUpdateSignApp     = "app"
	patrolUpdateSignCheck   = "check:"
)

// PatrolUpdateWatch is Patrol looking whether an update broke something.
type PatrolUpdateWatch struct {
	From time.Time `json:"from"`
	// Worked are the signs of life that were good before the update.
	Worked []string `json:"worked"`
	// TroubleSince is when the first of them went bad and stayed bad.
	TroubleSince time.Time `json:"trouble_since,omitzero"`
}

// troubledSince returns a copy, because saved schedules are handed out.
func (w PatrolUpdateWatch) troubledSince(at time.Time) *PatrolUpdateWatch {
	w.TroubleSince = at
	return &w
}

type patrolUpdateSign struct {
	state PatrolRoundState
	// trouble is a sentence about a sign that is bad.
	trouble string
}

// updateSigns reads every sign that a resource works. What was seen before
// since says nothing about now.
func (p *PatrolService) updateSigns(resource unifiedresources.Resource, since, now time.Time) map[string]patrolUpdateSign {
	signs := make(map[string]patrolUpdateSign)
	name := patrolWatchResourceName(resource)

	seen := resource.LastSeen
	if seen.IsZero() {
		seen = resource.UpdatedAt
	}
	// A machine that reports for itself goes quiet when it is down.
	quiet := resource.Status == unifiedresources.StatusOffline && patrolWatchReportsItself(resource)
	running := patrolUpdateSign{state: PatrolRoundUnknown}
	if quiet || (seen.After(since) && now.Sub(seen) <= patrolWatchMaxReadingAge) {
		switch state, summary := patrolRoundRunning(resource, p.watchRuntime.settling(now)); state {
		case PatrolRoundOK:
			running.state = PatrolRoundOK
		case PatrolRoundNote:
			running = patrolUpdateSign{PatrolRoundAttention, name + " is not running."}
		case PatrolRoundAttention:
			running = patrolUpdateSign{PatrolRoundAttention, summary}
		}
	}
	signs[patrolUpdateSignRunning] = running

	for _, check := range unifiedresources.AvailabilityChecksForResource(resource) {
		if !check.Enabled || check.TargetID == "" {
			continue
		}
		sign := patrolUpdateSign{state: PatrolRoundUnknown}
		if check.LastChecked != nil && check.LastChecked.After(since) {
			switch {
			case check.Available:
				sign.state = PatrolRoundOK
			case check.ConsecutiveFailures >= max(check.FailureThreshold, 1):
				label := strings.TrimSpace(check.Name)
				if label == "" {
					label = check.Address
				}
				sign = patrolUpdateSign{PatrolRoundAttention, fmt.Sprintf("The availability check “%s” is failing.", label)}
			}
		}
		signs[patrolUpdateSignCheck+check.TargetID] = sign
	}

	if connection, found := p.GetAppStore().Get(resource.ID); found {
		sign := patrolUpdateSign{state: PatrolRoundUnknown}
		state := p.appRuntime.latest(connection, now)
		switch {
		case !state.readAt.After(since) || now.Sub(state.readAt) > patrolWatchMaxReadingAge:
		case state.err == nil:
			sign.state = PatrolRoundOK
		case state.err.Code == PatrolAppUnreachable:
			kind, _ := patrolAppKindOf(connection.App)
			sign = patrolUpdateSign{PatrolRoundAttention, kind.Name + " is not answering."}
		}
		signs[patrolUpdateSignApp] = sign
	}
	return signs
}

// workingSigns names what works right before an update. Something that was
// already broken is not blamed on it.
func (p *PatrolService) workingSigns(resourceID string, now time.Time) []string {
	resource, found := p.watchResources()[canonicalPatrolScopeToken(resourceID)]
	if !found {
		return nil
	}
	var working []string
	for id, sign := range p.updateSigns(resource, time.Time{}, now) {
		if sign.state == PatrolRoundOK {
			working = append(working, id)
		}
	}
	slices.Sort(working)
	return working
}

// watchUpdate looks at a resource after Patrol updated it. If something that
// worked before stays broken, the update counts as failed.
func (p *PatrolService) watchUpdate(ctx context.Context, store *PatrolUpdatePlanStore, installer PatrolUpdateInstaller, plan PatrolUpdatePlan, now time.Time) {
	watch := plan.Watch
	if watch == nil || plan.LastRun == nil || now.Before(watch.From.Add(patrolUpdateWatchFrom)) {
		return
	}
	var trouble []string
	// Without a sign to look at, nothing says that it still works.
	unknown := len(watch.Worked) == 0
	resource, found := p.watchResources()[canonicalPatrolScopeToken(plan.ResourceID)]
	if found {
		signs := p.updateSigns(resource, watch.From, now)
		for _, id := range watch.Worked {
			switch sign := signs[id]; sign.state {
			case PatrolRoundOK:
			case PatrolRoundAttention:
				trouble = append(trouble, sign.trouble)
			default:
				unknown = true
			}
		}
	} else {
		unknown = true
	}

	watched := now.Sub(watch.From)
	// change applies only to the update that was looked at.
	change := func(apply func(*PatrolUpdatePlan)) bool {
		applied := false
		if err := store.record(plan.ResourceID, func(current *PatrolUpdatePlan) {
			if current.Watch != nil && current.LastRun != nil && current.Watch.From.Equal(watch.From) {
				apply(current)
				applied = true
			}
		}); err != nil {
			log.Error().Err(err).Str("resource_id", plan.ResourceID).Msg("Patrol updates: failed to save what an update did")
			return false
		}
		return applied
	}
	finish := func(works bool, says string) {
		run := *plan.LastRun
		run.StillWorked = works
		run.Summary += says
		if change(func(current *PatrolUpdatePlan) { current.LastRun, current.Watch = &run, nil }) {
			p.amendUpdate(run)
		}
	}
	switch {
	case len(trouble) > 0 && watch.TroubleSince.IsZero():
		change(func(current *PatrolUpdatePlan) { current.Watch = watch.troubledSince(now) })
	case len(trouble) > 0 && now.Sub(watch.TroubleSince) >= patrolUpdateTroubleFor:
		run := *plan.LastRun
		run.At, run.State = now, PatrolUpdateFailed
		run.Summary += " Since then: " + strings.Join(trouble, " ")
		if change(func(current *PatrolUpdatePlan) {
			current.LastRun, current.Watch, current.Stopped = &run, nil, true
		}) {
			name := p.updateSubjectName(plan.ResourceID, plan.Progress.Name)
			title := "Something stopped working after an update"
			if name != "" {
				title = name + " stopped working after an update"
			}
			p.logUpdate(plan.ResourceID, name, run)
			p.raiseUpdateFinding(plan, run, name, title,
				"It worked before Patrol installed the updates. "+plan.wayBack(installer.UpdateStatus(ctx, plan.ResourceID)))
			p.MakeRoundNow(time.Now())
		}
	case len(trouble) > 0:
	case !watch.TroubleSince.IsZero():
		change(func(current *PatrolUpdatePlan) { current.Watch = watch.troubledSince(time.Time{}) })
	case watched < patrolUpdateWatchFor:
	case !unknown:
		finish(true, " It still worked 15 minutes later.")
	case watched >= patrolUpdateWatchMax:
		finish(false, " Patrol could not tell afterwards whether everything still worked.")
	}
}

// wayBack says what a person can return to.
func (p PatrolUpdatePlan) wayBack(status PatrolUpdateStatus) string {
	if p.Progress.Previous != "" {
		return "To go back, run the container from the image it used before: " + p.Progress.Previous + ". "
	}
	return p.backupBefore(status)
}

// backupBefore names the last backup of a guest from before its update. It
// gives the date, because people may read this days later.
func (p PatrolUpdatePlan) backupBefore(status PatrolUpdateStatus) string {
	if !status.Guest || !p.Machine.Same(status.Machine) {
		return ""
	}
	// A saved completion may be ahead of our clock. Check both sources
	// against the same guest and start time, including on resumed runs.
	valid := func(at time.Time) bool {
		return !at.IsZero() && !at.Before(p.MachineSince) && at.Before(p.Progress.StartedAt)
	}
	made := p.Progress.Backup
	if !valid(made) {
		made = status.LastBackup
	}
	if !valid(made) {
		return "Pulse has not seen a backup of it from before the update. "
	}
	if location, err := time.LoadLocation(p.Timezone); err == nil {
		made = made.In(location)
	}
	// The completion time alone cannot tell us about later verification.
	return "Pulse recorded a backup before the update on " + made.Format("2 January 2006 at 15:04:05 -07:00") + ". Check its verification in Proxmox before restoring. Do not use a failed copy. "
}

// waitsForFirst is true while the machine that a person wants updated first can
// still get the same updates. When that one can't go, the others don't wait.
func (p *PatrolService) waitsForFirst(ctx context.Context, store *PatrolUpdatePlanStore, installer PatrolUpdateInstaller, plan PatrolUpdatePlan, packages []string, now time.Time) bool {
	if plan.First {
		return false
	}
	for _, first := range store.List() {
		// Somebody who wants only this one updated now doesn't mean the first.
		if !first.First || !first.sameSchedule(plan) || !first.due(now) || (plan.asked(now) && !first.asked(now)) {
			continue
		}
		window, _ := first.OpenWindow(now)
		if held := first.LastRun; held != nil && held.State == PatrolUpdateSkipped && !held.At.Before(window) {
			continue
		}
		status := first.forItsMachine(installer.UpdateStatus(ctx, first.ResourceID))
		if status.Gap != "" || status.Blocked != "" || status.NeedsPro {
			continue
		}
		looking := status.CanCheck && !first.Progress.Checked
		// Its next report says what the look for updates found.
		looked := first.Progress.Checked && now.Sub(first.Progress.StartedAt) < patrolUpdateRetryAfter
		if looking || looked || first.Progress.RequestID != "" ||
			slices.ContainsFunc(status.Contents(), func(pkg string) bool { return slices.Contains(packages, pkg) }) {
			return true
		}
	}
	return false
}

// sameUpdates compares what waits here with what Patrol installs elsewhere or
// did lately. The first machine to get a package goes ahead alone: the others
// wait until Patrol has looked at it, and get nothing if it broke. When Patrol
// could not tell, the next machine goes ahead alone too.
func (p *PatrolService) sameUpdates(store *PatrolUpdatePlanStore, resourceID string, packages []string, now time.Time) (wait bool, reason string) {
	proven := make(map[string]bool)
	var running []string
	var watched, broke []PatrolUpdatePlan
	for _, other := range store.List() {
		if canonicalPatrolScopeToken(other.ResourceID) == canonicalPatrolScopeToken(resourceID) {
			continue
		}
		if other.Progress.ActionID != "" && !other.Progress.Looking {
			running = append(running, other.Progress.Packages...)
		}
		run := other.LastRun
		// One that Patrol stopped at still needs somebody, however long ago.
		if run == nil || len(run.Packages) == 0 || (now.Sub(run.At) > patrolUpdateSameFor && !other.Stopped) {
			continue
		}
		switch {
		case other.Watch != nil:
			watched = append(watched, other)
		case other.Stopped:
			broke = append(broke, other)
		case run.StillWorked:
			for _, pkg := range run.Packages {
				proven[pkg] = true
			}
		}
	}
	shares := func(other PatrolUpdatePlan, unproven bool) bool {
		return slices.ContainsFunc(other.LastRun.Packages, func(pkg string) bool {
			return slices.Contains(packages, pkg) && !(unproven && proven[pkg])
		})
	}
	for _, other := range broke {
		if shares(other, false) {
			name := "another machine"
			if resource, found := p.watchResources()[canonicalPatrolScopeToken(other.ResourceID)]; found {
				name = patrolWatchResourceName(resource)
			}
			return false, "Not installed, because some of the same updates went wrong on " + name + "."
		}
	}
	if slices.ContainsFunc(running, func(pkg string) bool { return slices.Contains(packages, pkg) && !proven[pkg] }) {
		return true, ""
	}
	return slices.ContainsFunc(watched, func(other PatrolUpdatePlan) bool { return shares(other, true) }), ""
}
