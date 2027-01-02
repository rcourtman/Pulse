package ai

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog/log"
)

// Patrol's rounds look at everything Pulse monitors, without anybody asking and
// without an AI model. They read data Pulse already has, change nothing and
// notify nobody: Alerts and watches do that. What they find is shown where the
// resource is.

const (
	patrolRoundInterval = 5 * time.Minute
	// patrolRoundSettling is the interval while data is still coming in after
	// Pulse started.
	patrolRoundSettling = time.Minute
	// patrolRoundSecurityGrace is how long security updates may wait. Most
	// systems install them within days by themselves.
	patrolRoundSecurityGrace = 7 * 24 * time.Hour
	patrolRoundRestartGrace  = 7 * 24 * time.Hour
	patrolRoundBackupAge     = 30 * 24 * time.Hour
	patrolRoundSupportNotice = 60 * 24 * time.Hour
	patrolRoundDiskFull      = 90
	patrolRoundFillDays      = 7
	// patrolRoundForget is how long Patrol remembers something that is gone.
	patrolRoundForget = 30 * 24 * time.Hour

	patrolRoundsDocumentVersion = 1
	patrolRoundRepairGrace      = 15 * time.Minute
	patrolRoundBackupTimeout    = 10 * time.Second
	patrolLogMaxEntries         = 300
)

// PatrolRoundState is what a check found.
type PatrolRoundState string

const (
	PatrolRoundOK PatrolRoundState = "ok"
	// PatrolRoundNote is worth knowing and needs nothing done.
	PatrolRoundNote      PatrolRoundState = "note"
	PatrolRoundAttention PatrolRoundState = "attention"
	// PatrolRoundUnknown means Pulse lacks the data for the check.
	PatrolRoundUnknown PatrolRoundState = "unknown"
)

// PatrolRoundCheckID names a check.
type PatrolRoundCheckID string

const (
	PatrolRoundRunning  PatrolRoundCheckID = "running"
	PatrolRoundHealth   PatrolRoundCheckID = "health"
	PatrolRoundDisk     PatrolRoundCheckID = "disk"
	PatrolRoundSecurity PatrolRoundCheckID = "security_updates"
	// PatrolRoundPackages finds an install that stopped halfway.
	PatrolRoundPackages PatrolRoundCheckID = "packages"
	PatrolRoundRestart  PatrolRoundCheckID = "restart"
	PatrolRoundSupport  PatrolRoundCheckID = "os_support"
	PatrolRoundBackup   PatrolRoundCheckID = "backup"
	PatrolRoundImage    PatrolRoundCheckID = "image"
	// PatrolRoundUpdates is made where a person set an update schedule.
	PatrolRoundUpdates PatrolRoundCheckID = "automatic_updates"
)

// PatrolRoundCheck is the result of one check of one resource.
type PatrolRoundCheck struct {
	ID      PatrolRoundCheckID `json:"id"`
	State   PatrolRoundState   `json:"state"`
	Summary string             `json:"summary"`
	// Accepted is set when a person said that this is fine. The check still
	// runs, and speaks up again once it has been fine and stops being so.
	Accepted bool `json:"accepted,omitempty"`
	// Failed is set where something was tried and did not work, such as the last
	// backup. That needs fixing, where one that is only old can wait.
	Failed bool `json:"failed,omitempty"`
	// quiet is set where somebody told Pulse not to report this. The log then
	// neither starts nor ends a problem.
	quiet bool
	// over is set on a note where the problem before it is solved.
	over bool
}

// patrolRoundBackupFailed is what an accepted failure is remembered as. Saying
// that an old backup is fine says nothing about one that fails later.
const patrolRoundBackupFailed PatrolRoundCheckID = "backup-failed"

// accepting is what a person says is fine when they say it of this check.
func (c PatrolRoundCheck) accepting() PatrolRoundCheckID {
	if c.ID == PatrolRoundBackup && c.Failed {
		return patrolRoundBackupFailed
	}
	return c.ID
}

// ends is true when this look shows that an accepted problem is over. Not seeing
// a failure is not enough, because Pulse can't always read the backup history.
func (c PatrolRoundCheck) ends(accepted PatrolRoundCheckID) bool {
	same := c.ID == accepted || c.ID == PatrolRoundBackup && accepted == patrolRoundBackupFailed
	return same && !c.quiet && (c.State == PatrolRoundOK || c.over)
}

// PatrolRoundResource is everything the last round found for one resource.
type PatrolRoundResource struct {
	ResourceID string
	Name       string
	Type       unifiedresources.ResourceType
	Checks     []PatrolRoundCheck
	// repeats is set for the agent inside a guest that is listed itself.
	repeats bool
	// on names what this belongs to, such as the machine a disk is in, and
	// device the disk there.
	on, device string
}

// A parent can be outside the inventory even when the source knows its name.
func patrolRoundLocation(resource unifiedresources.Resource) string {
	if parent := strings.TrimSpace(resource.ParentName); parent != "" {
		return parent
	}
	if vmware := resource.VMware; vmware != nil {
		return firstNonEmpty(vmware.RuntimeHostName, vmware.ConnectionName)
	}
	if proxmox := resource.Proxmox; proxmox != nil {
		if resource.Type == unifiedresources.ResourceTypeVM || resource.Type == unifiedresources.ResourceTypeSystemContainer {
			return firstNonEmpty(proxmox.NodeDisplayName, proxmox.NodeName, proxmox.Instance)
		}
		// Storage that a cluster shares belongs to no single node.
		return strings.TrimSpace(proxmox.Instance)
	}
	return ""
}

// nameApart adds the parent only when the name alone is ambiguous. One check
// can list different kinds of resources together. The agent inside a guest
// does not appear as a second machine in that list.
func nameApart(resources []PatrolRoundResource) {
	for _, more := range []func(PatrolRoundResource) (string, string){
		func(r PatrolRoundResource) (string, string) { return " on ", r.on },
		func(r PatrolRoundResource) (string, string) { return ", ", r.device },
	} {
		seen := make(map[string]int)
		for _, resource := range resources {
			if !resource.repeats {
				seen[resource.Name]++
			}
		}
		for i, resource := range resources {
			if resource.repeats || seen[resource.Name] < 2 {
				continue
			}
			if join, where := more(resource); where != "" {
				resources[i].Name += join + where
			}
		}
	}
}

// Attention returns the checks that need somebody.
func (r PatrolRoundResource) Attention() []PatrolRoundCheck {
	var found []PatrolRoundCheck
	for _, check := range r.Checks {
		if check.State == PatrolRoundAttention && !check.Accepted {
			found = append(found, check)
		}
	}
	return found
}

// State sums up the checks. What a person accepted counts as fine. A good backup
// doesn't make something fine that Pulse can't see.
func (r PatrolRoundResource) State() PatrolRoundState {
	if len(r.Attention()) > 0 {
		return PatrolRoundAttention
	}
	for _, check := range r.Checks {
		if (check.ID == PatrolRoundRunning || check.ID == PatrolRoundHealth) && check.State == PatrolRoundUnknown {
			return PatrolRoundUnknown
		}
	}
	for _, check := range r.Checks {
		if check.State != PatrolRoundUnknown {
			return PatrolRoundOK
		}
	}
	return PatrolRoundUnknown
}

// Repeats is true for the agent inside a guest that is in the round itself.
func (r PatrolRoundResource) Repeats() bool { return r.repeats }

// PatrolRound is one look at everything.
type PatrolRound struct {
	CompletedAt time.Time
	NextAt      time.Time
	// Total and Attention count what a person would count: a guest and the
	// agent inside it are one.
	Total     int
	Attention int
	Resources []PatrolRoundResource
}

var (
	ErrPatrolRoundNotFound = errors.New("Patrol has not checked this")
	ErrPatrolRoundsOff     = errors.New("patrol rounds are unavailable")
)

type patrolRoundMemory struct {
	SeenAt time.Time `json:"seen_at"`
	// Security is when each waiting security update was first seen.
	Security map[string]time.Time `json:"security,omitempty"`
	Restart  time.Time            `json:"restart,omitzero"`
	// Repair is when an install was first seen to be unfinished.
	Repair time.Time `json:"repair,omitzero"`
	// Restarts is how often Docker had restarted a container that it started
	// again a moment ago.
	Restarts int                  `json:"restarts,omitempty"`
	Accepted []PatrolRoundCheckID `json:"accepted,omitempty"`
	// Open are the problems Patrol wrote in its log and that are not over.
	Open []PatrolRoundCheckID `json:"open,omitempty"`
}

// PatrolLogKind is what an entry of Patrol's log is about.
type PatrolLogKind string

const (
	PatrolLogStarted PatrolLogKind = "started"
	PatrolLogProblem PatrolLogKind = "problem"
	PatrolLogCleared PatrolLogKind = "cleared"
	// PatrolLogChanged is a problem that ended without being solved, such as an
	// unhealthy container that was stopped or an old backup that was deleted.
	PatrolLogChanged PatrolLogKind = "changed"
	PatrolLogUpdated PatrolLogKind = "updated"
	PatrolLogFailed  PatrolLogKind = "failed"
	// PatrolLogSkipped is an update Patrol was asked to install and did not.
	PatrolLogSkipped PatrolLogKind = "skipped"
)

// PatrolLogEntry is something Patrol noticed or did.
type PatrolLogEntry struct {
	At         time.Time          `json:"at"`
	Kind       PatrolLogKind      `json:"kind"`
	ResourceID string             `json:"resource_id,omitempty"`
	Name       string             `json:"name,omitempty"`
	Check      PatrolRoundCheckID `json:"check,omitempty"`
	Summary    string             `json:"summary,omitempty"`
}

type patrolRoundsDocument struct {
	Version int `json:"version"`
	// Off is set when a person turned the rounds off.
	Off       bool                         `json:"off,omitempty"`
	Resources map[string]patrolRoundMemory `json:"resources"`
	Log       []PatrolLogEntry             `json:"log,omitempty"`
}

type patrolRounds struct {
	mu     sync.Mutex
	memory map[string]patrolRoundMemory
	latest *PatrolRound
	nextAt time.Time
	off    bool
	// log is oldest first.
	log  []PatrolLogEntry
	file *crypto.SealedFile
}

func newPatrolRounds() *patrolRounds {
	return &patrolRounds{memory: make(map[string]patrolRoundMemory)}
}

// openPatrolRounds reads what Patrol remembers. startOff decides only the first
// time, before there is anything to read: whether the rounds begin turned off.
func openPatrolRounds(dataDir string, startOff bool) (*patrolRounds, error) {
	// No version is left where there is no file yet.
	var document patrolRoundsDocument
	file, err := crypto.OpenSealedFile(dataDir, "ai_patrol_rounds.enc", &document)
	if err != nil {
		return nil, err
	}
	if document.Version == 0 && document.Resources == nil {
		rounds := newPatrolRounds()
		rounds.file, rounds.off = file, startOff
		if startOff {
			// Kept, so that a later change to the AI settings doesn't turn them on.
			if err := rounds.save(); err != nil {
				return nil, err
			}
		}
		return rounds, nil
	}
	if document.Version != patrolRoundsDocumentVersion {
		return nil, fmt.Errorf("unsupported patrol rounds document version %d", document.Version)
	}
	rounds := newPatrolRounds()
	rounds.file = file
	rounds.off, rounds.log = document.Off, document.Log
	maps.Copy(rounds.memory, document.Resources)
	return rounds, nil
}

// patrolWasTurnedOff is true where a person uses AI and turned Patrol off. Patrol
// is on until somebody does that, so it is a choice, and new checks respect it.
// Without AI nobody was asked.
func patrolWasTurnedOff(persistence *config.ConfigPersistence) bool {
	settings, err := persistence.LoadAIConfigReadOnly()
	return err == nil && settings != nil && settings.Enabled && !settings.PatrolEnabled
}

// LatestRound returns the last finished round, or nil before the first.
func (p *PatrolService) LatestRound() *PatrolRound {
	if p == nil || p.rounds == nil {
		return nil
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	return p.rounds.latest
}

// makeRoundIfDue starts a round in the background, never two at once.
func (p *PatrolService) makeRoundIfDue(ctx context.Context, now time.Time) {
	if p.rounds == nil {
		return
	}
	p.rounds.mu.Lock()
	due := !p.rounds.off && !now.Before(p.rounds.nextAt)
	p.rounds.mu.Unlock()
	if !due || !p.roundRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer p.roundRunning.Store(false)
		if ctx.Err() == nil {
			p.makeRound(now)
		}
	}()
}

// MakeRoundNow makes a round for somebody who doesn't want to wait for one. One
// that is under way is as good.
func (p *PatrolService) MakeRoundNow(now time.Time) {
	if !p.RoundsOn() || !p.roundRunning.CompareAndSwap(false, true) {
		return
	}
	defer p.roundRunning.Store(false)
	p.makeRound(now)
}

// roundResources lists the resources as Pulse shows them. A Proxmox node and
// the agent on it can be two resources, and are one machine to look after.
func (p *PatrolService) roundResources() map[string]unifiedresources.Resource {
	p.mu.RLock()
	provider := p.unifiedResourceProvider
	p.mu.RUnlock()
	if provider == nil {
		return nil
	}
	listed := provider.GetAll()
	shown, ok := listed, false
	if keepsSplits, supported := provider.(interface {
		CoalesceForPresentation([]unifiedresources.Resource, map[unifiedresources.DataSource]time.Duration) ([]unifiedresources.Resource, bool)
	}); supported {
		shown, ok = keepsSplits.CoalesceForPresentation(listed, nil)
	}
	if !ok {
		shown = unifiedresources.CoalescePresentationHostResources(listed)
	}
	resources := make(map[string]unifiedresources.Resource, len(shown))
	for _, resource := range shown {
		if token := canonicalPatrolScopeToken(resource.ID); token != "" {
			resources[token] = resource
		}
	}
	return resources
}

func (p *PatrolService) makeRound(now time.Time) {
	p.refreshReadStateForRun()
	resources := p.roundResources()
	settling := p.watchRuntime.settling(now)
	interval := patrolRoundInterval
	if settling || len(resources) == 0 {
		interval = patrolRoundSettling
	}
	inside := patrolAgentsInside(resources)
	planned := p.plannedUpdateChecks(now)
	backups, allBackups := p.roundBackupPostures(resources)

	round := &PatrolRound{CompletedAt: now, NextAt: now.Add(interval)}
	for _, resource := range resources {
		if !patrolRoundCovers(resource) {
			continue
		}
		looked := PatrolRoundResource{
			ResourceID: resource.ID, Name: patrolWatchResourceName(resource), Type: resource.Type,
			on: patrolRoundLocation(resource),
		}
		if resource.PhysicalDisk != nil {
			looked.device = strings.TrimPrefix(resource.PhysicalDisk.DevPath, "/dev/")
		}
		looked.repeats = inside.guests[resource.ID]
		looked.Checks = p.checkOnRound(resource, inside.agents[resource.ID], backups[resource.ID], settling, now)
		if _, found := backups[resource.ID]; !found && !allBackups {
			p.rounds.keepOpen(resource.ID, looked.Checks, PatrolRoundBackup, "Pulse can't read its backup history right now.")
		}
		if check, found := planned[canonicalPatrolScopeToken(resource.ID)]; found {
			for i := range looked.Checks {
				waits := &looked.Checks[i]
				if waits.ID != PatrolRoundSecurity {
					continue
				}
				switch {
				case check.checkMissed && waits.State == PatrolRoundOK:
					waits.State, waits.Summary = PatrolRoundUnknown, "Pulse can't tell which updates are waiting. Patrol couldn't check for new ones."
				case check.refreshed && waits.Summary == patrolLocalListsNote:
					waits.Summary = patrolNoUpdatesWaiting
				case check.behind && (waits.State == PatrolRoundNote || waits.State == PatrolRoundAttention):
					// The count is from before the update. Look again soon.
					waits.State, waits.Summary = PatrolRoundOK, "Patrol has just installed updates. Pulse is waiting for the next report."
					round.NextAt = now.Add(patrolRoundSettling)
				case waits.State == PatrolRoundNote && check.State == PatrolRoundOK:
					// Patrol takes care of what is waiting, so nobody has to know.
					waits.State, waits.Summary = PatrolRoundOK, waits.Summary+" Patrol installs updates here."
				}
			}
			looked.Checks = append(looked.Checks, check.PatrolRoundCheck)
		}
		p.leaveAlone(resource.ID, looked.Checks, now)
		round.Resources = append(round.Resources, looked)
	}
	nameApart(round.Resources)
	slices.SortFunc(round.Resources, func(a, b PatrolRoundResource) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ResourceID, b.ResourceID))
	})

	p.rounds.finish(round, now)
}

// leaveAlone keeps quiet about what somebody muted, retired, expects to be off
// or put in maintenance, as alerts and findings do.
func (p *PatrolService) leaveAlone(resourceID string, checks []PatrolRoundCheck, now time.Time) {
	// Reading what somebody set costs several queries, and only a check with
	// something to say can be quieted.
	if p.findings == nil || !slices.ContainsFunc(checks, patrolRoundSpeaksUp) {
		return
	}
	state, found := p.findings.OperatorStateProjectionFor(resourceID, now)
	if !found {
		return
	}
	why, onlyOff := state.quietBecause()
	if why == "" {
		return
	}
	for i := range checks {
		check := &checks[i]
		if !patrolRoundSpeaksUp(*check) || (onlyOff && check.ID != PatrolRoundRunning) {
			continue
		}
		check.State, check.Summary, check.quiet, check.Failed = PatrolRoundOK, why+" "+check.Summary, true, false
	}
}

func patrolRoundSpeaksUp(check PatrolRoundCheck) bool {
	return check.State == PatrolRoundAttention || check.State == PatrolRoundNote
}

// quietBecause says why nobody wants to hear about a resource. onlyOff is true
// where that covers no more than that it is off.
func (p ResourceOperatorStateProjection) quietBecause() (why string, onlyOff bool) {
	mode := strings.ToLower(strings.TrimSpace(p.MonitoringMode))
	switch {
	case strings.EqualFold(strings.TrimSpace(p.LifecycleState), "retired"):
		return "You marked this as retired.", false
	case mode == "muted":
		return "You muted this.", false
	case p.MaintenanceWindow != nil:
		return "This is in maintenance.", false
	case mode == "expected_offline", mode == "" && p.IntentionallyOffline:
		return "You expect this to be off.", true
	}
	return "", false
}

type patrolInsideAgents struct {
	// Index agents by guest, and mark the agents counted with their guest.
	agents map[string][]*unifiedresources.Resource
	guests map[string]bool
}

func patrolAgentsInside(resources map[string]unifiedresources.Resource) patrolInsideAgents {
	bySource := make(map[string]string)
	for _, resource := range resources {
		if resource.Type != unifiedresources.ResourceTypeVM && resource.Type != unifiedresources.ResourceTypeSystemContainer {
			continue
		}
		bySource[resource.ID] = resource.ID
		if resource.Proxmox != nil && resource.Proxmox.SourceID != "" {
			bySource[resource.Proxmox.SourceID] = resource.ID
		}
	}
	found := patrolInsideAgents{agents: make(map[string][]*unifiedresources.Resource), guests: make(map[string]bool)}
	for _, resource := range resources {
		if resource.Agent == nil {
			continue
		}
		for _, linked := range []string{resource.Agent.LinkedVMID, resource.Agent.LinkedContainerID} {
			if guest := bySource[strings.TrimSpace(linked)]; guest != "" && guest != resource.ID {
				agent := resource
				found.agents[guest] = append(found.agents[guest], &agent)
				found.guests[resource.ID] = true
			}
		}
	}
	return found
}

func patrolRoundCovers(resource unifiedresources.Resource) bool {
	switch resource.Type {
	case unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer:
		return resource.Proxmox == nil || !resource.Proxmox.Template
	case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypeAppContainer,
		unifiedresources.ResourceTypeStorage, unifiedresources.ResourceTypePhysicalDisk,
		unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG,
		unifiedresources.ResourceTypeK8sCluster, unifiedresources.ResourceTypeK8sNode:
		return true
	default:
		return false
	}
}

func (p *PatrolService) checkOnRound(resource unifiedresources.Resource, agents []*unifiedresources.Resource, backups recoverymodel.ProtectionPosture, settling bool, now time.Time) []PatrolRoundCheck {
	// Keep the existing single-agent choice for package and OS checks.
	var inside *unifiedresources.Resource
	if len(agents) != 0 {
		inside = agents[len(agents)-1]
	}
	var checks []PatrolRoundCheck
	add := func(id PatrolRoundCheckID, state PatrolRoundState, summary string) {
		checks = append(checks, PatrolRoundCheck{ID: id, State: state, Summary: summary})
	}
	guest := resource.Type == unifiedresources.ResourceTypeVM || resource.Type == unifiedresources.ResourceTypeSystemContainer
	system := guest || resource.Type == unifiedresources.ResourceTypeAgent

	if resource.Type == unifiedresources.ResourceTypeStorage || resource.Type == unifiedresources.ResourceTypePhysicalDisk {
		state, summary := patrolRoundHealth(resource)
		add(PatrolRoundHealth, state, summary)
	} else {
		state, summary := patrolRoundRunning(resource, settling)
		if state == PatrolRoundOK && resource.Docker != nil && resource.Type == unifiedresources.ResourceTypeAppContainer {
			state, summary = p.rounds.betweenRestarts(resource.ID, resource.Docker, state, summary)
		}
		add(PatrolRoundRunning, state, summary)
	}
	on := resource.Status == unifiedresources.StatusOnline || resource.Status == unifiedresources.StatusWarning

	if on && resource.Agent != nil && len(resource.Agent.RAID) > 0 {
		// A Linux software array is part of its machine, not storage of its own.
		state, summary := patrolRoundRisk(resource)
		if state == PatrolRoundOK {
			summary = "No sign of trouble."
		}
		add(PatrolRoundHealth, state, summary)
	}
	if on && (system || resource.Type == unifiedresources.ResourceTypeStorage) {
		state, summary := p.patrolRoundDisk(*withoutOldAgentReport(&resource), withoutOldAgentReports(agents), now)
		if state == PatrolRoundUnknown {
			// A disk that was full when its agent went quiet still is, for all
			// anybody knows. One that was fine may not be.
			if old, problem := p.patrolRoundDisk(resource, agents, now); old == PatrolRoundAttention {
				state, summary = old, problem
			}
		}
		add(PatrolRoundDisk, state, summary)
	}
	if system {
		updates := patrolRoundUpdates(*withoutOldAgentReport(&resource), withoutOldAgentReport(inside))
		silent := false
		if updates == nil {
			updates = patrolRoundUpdates(resource, inside)
			silent = updates != nil
		}
		if on {
			first := len(checks)
			state, summary := p.rounds.securityUpdates(resource, updates, now)
			add(PatrolRoundSecurity, state, summary)
			if updates != nil {
				state, summary := p.rounds.packages(resource.ID, updates, now)
				add(PatrolRoundPackages, state, summary)
			}
			if state, summary, asked := p.rounds.restart(resource.ID, updates, now); asked {
				add(PatrolRoundRestart, state, summary)
			}
			for i := first; silent && i < len(checks); i++ {
				if checks[i].State == PatrolRoundOK {
					checks[i].State, checks[i].Summary = PatrolRoundUnknown, "Pulse can't see its updates. The Pulse agent on it has stopped reporting."
				}
			}
		}
		if state, summary, known := patrolRoundSupport(resource, inside, updates, now); known {
			add(PatrolRoundSupport, state, summary)
		}
	}
	if guest && resource.Proxmox != nil {
		checks = append(checks, patrolRoundBackup(resource.Proxmox.LastBackup, backups, now))
	}
	if resource.Docker != nil && resource.Docker.UpdateStatus != nil && resource.Type == unifiedresources.ResourceTypeAppContainer {
		// Older agents reported no update when they couldn't inspect the
		// local image. Without its digest that comparison never happened (#2353).
		switch status := resource.Docker.UpdateStatus; {
		case strings.TrimSpace(status.Error) != "":
			add(PatrolRoundImage, PatrolRoundUnknown, PatrolImageCheckProblem(status.Error))
		case !status.UpdateAvailable && strings.TrimSpace(status.CurrentDigest) == "":
			add(PatrolRoundImage, PatrolRoundUnknown, "Pulse can't check its image for updates.")
		case status.UpdateAvailable:
			add(PatrolRoundImage, PatrolRoundNote, "A newer image is available.")
		default:
			add(PatrolRoundImage, PatrolRoundOK, "Its image is up to date.")
		}
	}
	patrolRoundWithoutNews(resource, inside, checks)
	return checks
}

// withoutOldAgentReport drops the disks and updates an agent saw before it
// stopped reporting. The machine can still be online when Proxmox says it runs,
// but what its agent said last is no news about now.
func withoutOldAgentReport(resource *unifiedresources.Resource) *unifiedresources.Resource {
	if resource == nil || resource.Agent == nil || !resource.Agent.Stale {
		return resource
	}
	current, agent := *resource, *resource.Agent
	agent.Disks, agent.PackageUpdates = nil, nil
	current.Agent = &agent
	return &current
}

func withoutOldAgentReports(agents []*unifiedresources.Resource) []*unifiedresources.Resource {
	current := make([]*unifiedresources.Resource, 0, len(agents))
	for _, agent := range agents {
		current = append(current, withoutOldAgentReport(agent))
	}
	return current
}

// patrolRoundWithoutNews stops the last thing Pulse heard from counting as fine
// once nothing that reports on a resource answers any more. Problems it already
// knew of stay, and so do the checks that don't need a fresh report.
func patrolRoundWithoutNews(resource unifiedresources.Resource, inside *unifiedresources.Resource, checks []PatrolRoundCheck) {
	if !patrolRoundGoneQuiet(resource) || (inside != nil && !patrolRoundGoneQuiet(*inside)) {
		return
	}
	for i := range checks {
		check := &checks[i]
		if check.State != PatrolRoundOK || check.ID == PatrolRoundBackup || check.ID == PatrolRoundSupport {
			continue
		}
		if check.ID == PatrolRoundRunning && resource.Status == unifiedresources.StatusOnline {
			// An availability check still reaches it.
			continue
		}
		check.State, check.Summary = PatrolRoundUnknown, "Pulse isn't getting fresh data about this right now."
	}
}

// patrolRoundGoneQuiet is true when every source that reported a resource has
// stopped. Pulse then keeps showing what they said last.
func patrolRoundGoneQuiet(resource unifiedresources.Resource) bool {
	quiet := false
	for source, sighting := range resource.SourceStatus {
		switch {
		case source == unifiedresources.SourceAvailability:
		case strings.EqualFold(sighting.Status, "stale"):
			quiet = true
		case !sighting.LastSeen.IsZero():
			return false
		}
	}
	return quiet
}

func patrolRoundRunning(resource unifiedresources.Resource, settling bool) (PatrolRoundState, string) {
	if resource.Type == unifiedresources.ResourceTypeAppContainer && resource.Docker != nil {
		switch docker := resource.Docker; {
		case strings.EqualFold(docker.ContainerState, "restarting"):
			return PatrolRoundAttention, "It keeps restarting."
		case strings.EqualFold(docker.Health, "unhealthy"):
			return PatrolRoundAttention, "Its own health check is failing."
		case strings.EqualFold(docker.ContainerState, "exited") && docker.OOMKilled != nil && *docker.OOMKilled:
			return PatrolRoundAttention, "It stopped because it ran out of memory."
		case strings.EqualFold(docker.ContainerState, "exited") && docker.ExitCode != 0 && docker.ExitCode != 137 && docker.ExitCode != 143:
			// 137 and 143 are how a container ends when somebody stops it.
			return PatrolRoundAttention, fmt.Sprintf("It stopped with an error (exit code %d).", docker.ExitCode)
		}
	}
	if (resource.Status == unifiedresources.StatusWarning || resource.Status == unifiedresources.StatusOffline && !settling) && resource.Kubernetes.NodeNotReady() {
		return PatrolRoundAttention, "Kubernetes says this node isn't ready."
	}
	switch resource.Status {
	case unifiedresources.StatusOnline, unifiedresources.StatusWarning:
		return PatrolRoundOK, "Up and running."
	case unifiedresources.StatusOffline:
		switch {
		case settling:
			return PatrolRoundUnknown, "Pulse has just started and is waiting for fresh data."
		case patrolWatchReportsItself(resource), resource.Type == unifiedresources.ResourceTypeK8sNode, resource.Type == unifiedresources.ResourceTypeK8sCluster:
			return PatrolRoundAttention, "Pulse can't reach it."
		default:
			// Often on purpose. Someone who wants to know can ask for a watch.
			return PatrolRoundNote, "Not running."
		}
	default:
		return PatrolRoundUnknown, "Pulse can't tell whether this is running."
	}
}

// betweenRestarts looks twice at a container that Docker restarted a moment ago.
// Docker waits at most a minute between restarts, so one that keeps crashing is
// running in most reports.
func (r *patrolRounds) betweenRestarts(resourceID string, docker *unifiedresources.DockerData, state PatrolRoundState, summary string) (PatrolRoundState, string) {
	restarts := 0
	if alerts.DockerRestartedMomentsAgo(docker.RestartCount, docker.StartedAt, docker.UptimeSeconds) {
		restarts = docker.RestartCount
	}
	var before int
	var open bool
	r.remember(resourceID, func(memory *patrolRoundMemory) {
		before, memory.Restarts = memory.Restarts, restarts
		open = slices.Contains(memory.Open, PatrolRoundRunning)
	})
	switch {
	case restarts == 0:
		return state, summary
	case before > 0 && restarts > before:
		return PatrolRoundAttention, "It keeps restarting."
	case open:
		return PatrolRoundUnknown, "It restarted a moment ago. Pulse is waiting to see whether it keeps running."
	}
	return state, summary
}

func patrolRoundHealth(resource unifiedresources.Resource) (PatrolRoundState, string) {
	severity, summary := resource.IncidentSeverity, strings.TrimSpace(resource.IncidentSummary)
	if resource.IncidentCode == "capacity_runway_low" {
		// The disk space check answers for this. Look for something else.
		severity, summary = "", ""
		for _, incident := range resource.Incidents {
			if incident.Code != resource.IncidentCode && (summary == "" || (severity != storagehealth.RiskCritical && incident.Severity == storagehealth.RiskCritical)) {
				severity, summary = incident.Severity, strings.TrimSpace(incident.Summary)
			}
		}
	}
	riskState, riskSummary := patrolRoundRisk(resource)
	switch {
	case (severity == storagehealth.RiskWarning || severity == storagehealth.RiskCritical) && summary != "":
		return PatrolRoundAttention, strings.TrimSuffix(summary, ".") + "."
	case riskState != PatrolRoundOK:
		return riskState, riskSummary
	case resource.Status == unifiedresources.StatusOffline:
		return PatrolRoundNote, "Not available."
	case resource.Status == unifiedresources.StatusUnknown:
		return PatrolRoundUnknown, "Health status unavailable."
	default:
		return PatrolRoundOK, "No sign of trouble."
	}
}

// patrolRoundRisk reads what Pulse concluded from a disk's own health report or
// a pool's state. Proxmox disks and ZFS pools carry it here, not as an incident.
func patrolRoundRisk(resource unifiedresources.Resource) (PatrolRoundState, string) {
	state, found := PatrolRoundOK, ""
	consider := func(code string, severity storagehealth.RiskLevel, summary string) {
		summary = strings.TrimSpace(summary)
		if state == PatrolRoundAttention || summary == "" {
			return
		}
		if severity != storagehealth.RiskWarning && severity != storagehealth.RiskCritical {
			return
		}
		switch code {
		case "capacity_runway_low":
			// The disk space check answers for this.
		case "raid_rebuilding", "zfs_resilver_active", "unraid_sync_active", "unraid_no_parity":
			// Work in progress, or a layout somebody chose.
			if state == PatrolRoundOK {
				state, found = PatrolRoundNote, strings.TrimSuffix(summary, ".")+"."
			}
		default:
			state, found = PatrolRoundAttention, strings.TrimSuffix(summary, ".")+"."
		}
	}
	if resource.PhysicalDisk != nil && resource.PhysicalDisk.Risk != nil {
		for _, reason := range resource.PhysicalDisk.Risk.Reasons {
			consider(reason.Code, reason.Severity, reason.Summary)
		}
	}
	if resource.Storage != nil && resource.Storage.Risk != nil {
		for _, reason := range resource.Storage.Risk.Reasons {
			consider(reason.Code, reason.Severity, reason.Summary)
		}
	}
	if resource.Agent != nil {
		for _, array := range resource.Agent.RAID {
			if array.Risk == nil {
				continue
			}
			for _, reason := range array.Risk.Reasons {
				consider(reason.Code, reason.Severity, reason.Summary)
			}
		}
	}
	return state, found
}

func (p *PatrolService) patrolRoundDisk(resource unifiedresources.Resource, agents []*unifiedresources.Resource, now time.Time) (PatrolRoundState, string) {
	used, disk, ok := patrolWatchDiskUse(resource)
	// A guest's root can be fine while a filesystem only its agent sees fills up.
	// Compare every linked agent: none gets a separate place in the total.
	fullest, guestUsed := &resource, used
	for _, agent := range agents {
		if agent.Status != unifiedresources.StatusOnline && agent.Status != unifiedresources.StatusWarning {
			continue
		}
		if percent, mount, valid := patrolWatchDiskUse(*agent); valid && (!ok || percent > used) {
			fullest, used, disk, ok = agent, percent, mount, true
		}
	}
	// With no live reading, retain the previous last-known fallback.
	if !ok && len(agents) > 0 {
		fullest = agents[len(agents)-1]
		used, disk, ok = patrolWatchDiskUse(*fullest)
	}
	if !ok {
		hint := ""
		if resource.Type != unifiedresources.ResourceTypeStorage {
			hint = " " + patrolWatchDataHint(*fullest)
		}
		return PatrolRoundUnknown, "Pulse can't see disk use here." + hint
	}
	where := patrolDiskLocation(disk)
	if used >= patrolRoundDiskFull {
		return PatrolRoundAttention, fmt.Sprintf("The disk%s is %.0f%% full.", where, used)
	}
	summary := fmt.Sprintf("%.0f%% full%s.", used, where)
	// History is only worth reading once a disk has something in it.
	if used < 50 {
		return PatrolRoundOK, summary
	}
	spec := PatrolWatchSpec{Kind: PatrolWatchDiskFilling, Days: patrolRoundFillDays}
	// A fuller but stable mount must not hide a guest already running out.
	if fullest != &resource && guestUsed >= 50 {
		if sample := p.sampleDiskFilling(resource, "", spec, now); sample.state == PatrolWatchTripped {
			return PatrolRoundAttention, sample.summary
		}
	}
	sample := p.sampleDiskFilling(*fullest, "", spec, now)
	if sample.state == PatrolWatchTripped {
		return PatrolRoundAttention, sample.summary
	}
	return PatrolRoundOK, summary
}

// patrolRoundUpdates finds who looked at a system's packages: the agent on it,
// or the one on the Proxmox node of a container.
func patrolRoundUpdates(resource unifiedresources.Resource, inside *unifiedresources.Resource) *unifiedresources.AgentPackageUpdateMeta {
	candidates := make([]*unifiedresources.AgentPackageUpdateMeta, 0, 3)
	if resource.Agent != nil {
		candidates = append(candidates, resource.Agent.PackageUpdates)
	}
	if inside != nil {
		candidates = append(candidates, inside.Agent.PackageUpdates)
	}
	if resource.Proxmox != nil {
		candidates = append(candidates, resource.Proxmox.PackageUpdates)
	}
	for _, updates := range candidates {
		if updates != nil && updates.Supported && strings.TrimSpace(updates.Error) == "" {
			return updates
		}
	}
	return nil
}

// PatrolImageCheckProblem says why Pulse doesn't know whether a container's image
// is up to date. It is empty when there was no problem.
func PatrolImageCheckProblem(reported string) string {
	switch strings.TrimSpace(reported) {
	case "":
		return ""
	case "digest-pinned image":
		return "Its image is pinned to one exact version, so there is no newer one to look for."
	case "local image":
		return "Its image was built or loaded on its host, so Pulse has nowhere to look for a newer one."
	case "authentication required":
		return "Pulse can't check its image for updates, because the registry asks for a login."
	case "rate limited":
		return "Pulse can't check its image for updates, because the registry gets too many requests from its host. Pulse tries again later."
	}
	return "Pulse can't check its image for updates."
}

// PatrolContainerCheckProblem says why the agent on a Proxmox node could not
// look at a container's packages. It is empty when there was no problem.
func PatrolContainerCheckProblem(reported string) string {
	switch strings.TrimSpace(reported) {
	case "":
		return ""
	case agentshost.APTInspectionTimedOut:
		return "Pulse can't check it for updates. Its Proxmox machine took too long to answer. Pulse tries again within the hour."
	case agentshost.APTInspectionNeedsService:
		return "Pulse can't check it for updates. The Pulse agent on its Proxmox machine looks into containers only when it runs as the pulse-agent systemd service, and there it does not."
	}
	return "Pulse can't check it for updates. Its package manager reports a problem."
}

// PatrolMachineCheckProblem says why a machine's own agent could not look at its
// packages. It is empty when there was no problem.
func PatrolMachineCheckProblem(reported string) string {
	switch strings.TrimSpace(reported) {
	case "":
		return ""
	case agentshost.APTInspectionTimedOut:
		return "Pulse can't check it for updates. The machine took too long to answer. Pulse tries again within the hour."
	}
	return "Pulse can't check it for updates. The last check failed, and the Pulse agent's log on the machine has the details."
}

const (
	patrolNoUpdatesWaiting = "No updates waiting."
	patrolLocalListsNote   = "The local package lists show no updates. Pulse can't tell when they were last refreshed."
)

// PatrolLocalListsOnly says when an empty APT simulation has no evidence
// of a refresh. A failed apt-get update can leave the old lists readable.
func PatrolLocalListsOnly(updates *unifiedresources.AgentPackageUpdateMeta) bool {
	return updates != nil && updates.PendingCount == 0 && updates.KeptBackCount == 0 && !updates.StaleLists &&
		updates.APTRefreshMarkerAt.IsZero()
}

func (r *patrolRounds) securityUpdates(resource unifiedresources.Resource, updates *unifiedresources.AgentPackageUpdateMeta, now time.Time) (PatrolRoundState, string) {
	if updates == nil {
		switch agent := resource.Agent; {
		case agent != nil && (agent.APTCheckState == "disabled" || agent.APTCheckState == "disabled-after-upgrade"):
			return PatrolRoundUnknown, "Checks are off. See Settings > Infrastructure > Package update checks (APT)."
		case agent != nil && agent.PackageUpdates != nil && PatrolMachineCheckProblem(agent.PackageUpdates.Error) != "":
			return PatrolRoundUnknown, PatrolMachineCheckProblem(agent.PackageUpdates.Error)
		case agent != nil:
			return PatrolRoundUnknown, "No update report. Pulse checks Debian, Ubuntu and other APT systems."
		case resource.Proxmox != nil && resource.Proxmox.PackageUpdates != nil && resource.Proxmox.PackageUpdates.Error != "":
			return PatrolRoundUnknown, PatrolContainerCheckProblem(resource.Proxmox.PackageUpdates.Error)
		case resource.Type == unifiedresources.ResourceTypeSystemContainer:
			return PatrolRoundUnknown, "The Pulse agent on the Proxmox host needs commands and package update checks enabled."
		case resource.Type == unifiedresources.ResourceTypeAgent:
			return PatrolRoundUnknown, "This machine needs a Pulse agent with package update checks enabled."
		default:
			return PatrolRoundUnknown, "The guest needs its own Pulse agent with package update checks enabled."
		}
	}
	waiting := make(map[string]bool)
	for _, pkg := range updates.Packages {
		if pkg.Security {
			waiting[pkg.Name] = true
		}
	}
	var oldest time.Time
	r.remember(resource.ID, func(memory *patrolRoundMemory) {
		if len(waiting) == 0 {
			// Missing lists cannot tell us that a package went away.
			if !updates.StaleLists {
				memory.Security = nil
			}
			return
		}
		seen := make(map[string]time.Time, len(waiting))
		for name := range waiting {
			first := memory.Security[name]
			if first.IsZero() {
				first = now
			}
			seen[name] = first
			if oldest.IsZero() || first.Before(oldest) {
				oldest = first
			}
		}
		memory.Security = seen
	})
	// APT counts the packages it left out separately. It doesn't say why
	// they were kept back or whether any of them are security updates.
	kept := ""
	if updates.KeptBackCount > 0 {
		kept = " APT kept " + patrolCount(updates.KeptBackCount, "update", "updates") + " back."
	}
	if len(waiting) == 0 {
		if updates.PendingCount > 0 {
			if kept != "" {
				return PatrolRoundOK, patrolCount(updates.PendingCount, "update", "updates") + " waiting." + kept
			}
			return PatrolRoundOK, fmt.Sprintf("No security updates waiting. %s.", patrolCount(updates.PendingCount, "other update", "other updates"))
		}
		if updates.StaleLists {
			return PatrolRoundUnknown, "Pulse can't tell which updates are waiting, because its package lists are missing or over a month old. Patrol fetches new ones when it keeps this updated, or run apt-get update."
		}
		if updates.NeedsRepair {
			return PatrolRoundUnknown, "Pulse can't confirm which updates are waiting while an install is unfinished."
		}
		if kept != "" {
			return PatrolRoundOK, strings.TrimSpace(kept)
		}
		if PatrolLocalListsOnly(updates) {
			return PatrolRoundOK, patrolLocalListsNote
		}
		return PatrolRoundOK, patrolNoUpdatesWaiting
	}
	summary := patrolCount(len(waiting), "security update", "security updates") + " waiting"
	if age := now.Sub(oldest); age >= patrolRoundSecurityGrace {
		return PatrolRoundAttention, fmt.Sprintf("%s, for %s now.", summary, formatPatrolWatchAge(age)) + kept
	}
	return PatrolRoundNote, summary + "." + kept
}

// PatrolPackagesNeedRepair is why nothing can be installed on a machine where an
// install stopped halfway.
const PatrolPackagesNeedRepair = "An earlier install did not finish, so nothing can be installed until its packages are repaired. Run dpkg --audit on it to see which ones."

// packages gives an install that is running now time to finish.
func (r *patrolRounds) packages(resourceID string, updates *unifiedresources.AgentPackageUpdateMeta, now time.Time) (PatrolRoundState, string) {
	var since time.Time
	r.remember(resourceID, func(memory *patrolRoundMemory) {
		switch {
		case !updates.NeedsRepair:
			memory.Repair = time.Time{}
		case memory.Repair.IsZero():
			memory.Repair = now
		}
		since = memory.Repair
	})
	switch {
	case !updates.NeedsRepair:
		return PatrolRoundOK, "Its packages are fully installed."
	case now.Sub(since) < patrolRoundRepairGrace:
		return PatrolRoundNote, "Packages are being installed, or an install stopped halfway."
	}
	return PatrolRoundAttention, PatrolPackagesNeedRepair
}

func (r *patrolRounds) restart(resourceID string, updates *unifiedresources.AgentPackageUpdateMeta, now time.Time) (PatrolRoundState, string, bool) {
	if updates == nil {
		return "", "", false
	}
	var since time.Time
	var cleared bool
	r.remember(resourceID, func(memory *patrolRoundMemory) {
		switch {
		case !updates.RebootRequired:
			// One passing check closes the log entry and ends any acceptance.
			// An absent check means we couldn't look.
			cleared = slices.Contains(memory.Open, PatrolRoundRestart) || slices.Contains(memory.Accepted, PatrolRoundRestart)
			memory.Restart = time.Time{}
		case memory.Restart.IsZero():
			memory.Restart = now
		}
		since = memory.Restart
	})
	if !updates.RebootRequired {
		return PatrolRoundOK, "It no longer needs a restart.", cleared
	}
	if age := now.Sub(since); age >= patrolRoundRestartGrace {
		return PatrolRoundAttention, "It has needed a restart for " + formatPatrolWatchAge(age) + " to finish installing updates.", true
	}
	return PatrolRoundNote, "It needs a restart to finish installing updates.", true
}

func patrolRoundSupport(resource unifiedresources.Resource, inside *unifiedresources.Resource, updates *unifiedresources.AgentPackageUpdateMeta, now time.Time) (PatrolRoundState, string, bool) {
	type system struct{ name, version string }
	var candidates []system
	if resource.Proxmox != nil && resource.Type == unifiedresources.ResourceTypeAgent && resource.Proxmox.PVEVersion != "" {
		candidates = append(candidates, system{"Proxmox VE", patrolPVEVersion(resource.Proxmox.PVEVersion)})
	}
	if resource.Agent != nil {
		candidates = append(candidates, system{resource.Agent.OSName, resource.Agent.OSVersion})
	}
	if inside != nil {
		candidates = append(candidates, system{inside.Agent.OSName, inside.Agent.OSVersion})
	}
	if updates != nil {
		candidates = append(candidates, system{updates.OSName, updates.OSVersion})
	}
	if resource.Proxmox != nil {
		candidates = append(candidates, system{resource.Proxmox.OSName, resource.Proxmox.OSVersion})
	}
	for _, candidate := range candidates {
		label, end, known := patrolOSRelease(candidate.name, candidate.version)
		if !known {
			continue
		}
		date := end.Format("2 January 2006")
		switch {
		case !now.Before(end.AddDate(0, 0, 1)):
			return PatrolRoundAttention, fmt.Sprintf("%s stopped getting free security fixes on %s. Upgrade it to a newer release.", label, date), true
		case end.Sub(now) < patrolRoundSupportNotice:
			return PatrolRoundNote, fmt.Sprintf("%s gets free security fixes until %s. Plan its upgrade.", label, date), true
		default:
			return PatrolRoundOK, fmt.Sprintf("%s gets security fixes until %s.", label, end.Format("January 2006")), true
		}
	}
	return "", "", false
}

// patrolPVEVersion reads "pve-manager/8.4.1/abcdef" as well as "8.4.1".
func patrolPVEVersion(version string) string {
	if _, rest, found := strings.Cut(version, "pve-manager/"); found {
		return rest
	}
	return version
}

// PatrolBackupPostures returns what Pulse concluded about the backups of these
// guests, by resource ID. The second result is false when not all could be read.
type PatrolBackupPostures func(ctx context.Context, resourceIDs []string) (map[string]recoverymodel.ProtectionPosture, bool)

func (p *PatrolService) SetBackupPostures(postures PatrolBackupPostures) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backupPostures = postures
}

func (p *PatrolService) roundBackupPostures(resources map[string]unifiedresources.Resource) (map[string]recoverymodel.ProtectionPosture, bool) {
	var guests []string
	for _, resource := range resources {
		if resource.Type == unifiedresources.ResourceTypeVM || resource.Type == unifiedresources.ResourceTypeSystemContainer {
			guests = append(guests, resource.ID)
		}
	}
	return p.guestBackupPostures(guests)
}

// withBackupPostures adds the guests' backup verdicts to a run. Without them
// the run judges every guest by the default age.
func (p *PatrolService) withBackupPostures(snap patrolRuntimeState) patrolRuntimeState {
	var guests []string
	for _, guest := range patrolGuestInventoryRows(snap, nil, nil) {
		guests = append(guests, guest.id)
	}
	snap.backupPostures, _ = p.guestBackupPostures(guests)
	return snap
}

func (p *PatrolService) guestBackupPostures(guests []string) (map[string]recoverymodel.ProtectionPosture, bool) {
	p.mu.RLock()
	postures := p.backupPostures
	p.mu.RUnlock()
	if postures == nil || len(guests) == 0 {
		return nil, true
	}
	slices.Sort(guests)
	ctx, cancel := context.WithTimeout(context.Background(), patrolRoundBackupTimeout)
	defer cancel()
	return postures(ctx, guests)
}

// patrolRoundBackup says how old the last good backup is, unless a later one
// failed. That needs somebody long before the last good one is too old.
func patrolRoundBackup(last time.Time, posture recoverymodel.ProtectionPosture, now time.Time) PatrolRoundCheck {
	says := func(state PatrolRoundState, summary string) PatrolRoundCheck {
		return PatrolRoundCheck{ID: PatrolRoundBackup, State: state, Summary: summary}
	}
	if posture.State == recoverymodel.ProtectionStateExcluded {
		return says(PatrolRoundOK, "You left it out of the backup checks.")
	}
	// Guest sync records completion even when the copy failed verification.
	// Never let that completion timestamp stand in as a good backup.
	if posture.LastDamagedAt != nil {
		if posture.LastSuccessfulPointAt != nil {
			last = *posture.LastSuccessfulPointAt
		} else {
			last = time.Time{}
		}
	} else if good := posture.LastSuccessfulPointAt; good != nil && good.After(last) {
		last = *good
	}
	failed := posture.LatestBackupFailed || posture.Reason == recoverymodel.ProtectionReasonSourceFailed
	if failed && last.After(now.Add(patrolBackupClockSkew)) {
		// A date well ahead of Pulse's clock says nothing about a backup's age.
		check := says(PatrolRoundAttention, "Its last backup failed. The last good one is dated in the future.")
		check.Failed = true
		return check
	}
	// A good backup after the failure means that the last one worked.
	overcome := failed && posture.LatestFailureAt != nil && last.After(*posture.LatestFailureAt)
	if posture.LatestBackupDamaged() &&
		!(failed && !overcome && posture.LatestFailureAt != nil && posture.LatestFailureAt.After(*posture.LastDamagedAt)) {
		message := "Its last backup failed verification."
		if !last.IsZero() {
			message += " The last good one is " + formatPatrolWatchAge(now.Sub(last)) + " old."
		}
		check := says(PatrolRoundAttention, message)
		check.Failed = true
		return check
	}
	if failed && !overcome {
		check := says(PatrolRoundAttention, "Its last backup failed, and Pulse can't see an earlier good one.")
		if !last.IsZero() {
			check.Summary = "Its last backup failed. The last good one is " + formatPatrolWatchAge(now.Sub(last)) + " old."
		}
		check.Failed = true
		return check
	}
	if last.IsZero() {
		return says(PatrolRoundNote, "Pulse can't see a backup of it.")
	}
	if last.After(now.Add(patrolBackupClockSkew)) {
		return says(PatrolRoundNote, "Its last backup is dated in the future, so Pulse can't tell how old it is. Check the clocks.")
	}
	age := now.Sub(last)
	maxAge := time.Duration(posture.FreshnessWindowSeconds) * time.Second
	if maxAge <= 0 {
		maxAge = patrolRoundBackupAge
	}
	if age > maxAge {
		return says(PatrolRoundAttention, "Its last backup is "+formatPatrolWatchAge(age)+" old.")
	}
	if overcome {
		check := says(PatrolRoundNote, "One of its backups failed. A later one worked.")
		check.over = true
		return check
	}
	if age < 2*time.Hour {
		return says(PatrolRoundOK, "Just backed up.")
	}
	return says(PatrolRoundOK, "Last backup "+formatPatrolWatchAge(age)+" ago.")
}

func patrolCount(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

// remember changes what Patrol knows about a resource. The round saves it.
func (r *patrolRounds) remember(resourceID string, change func(*patrolRoundMemory)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	memory := r.memory[resourceID]
	change(&memory)
	r.memory[resourceID] = memory
}

// keepOpen stops a problem from counting as over while Pulse can't look.
func (r *patrolRounds) keepOpen(resourceID string, checks []PatrolRoundCheck, id PatrolRoundCheckID, summary string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.memory[resourceID].Open, id) {
		return
	}
	for i := range checks {
		if check := &checks[i]; check.ID == id && (check.State == PatrolRoundOK || check.State == PatrolRoundNote) {
			check.State, check.Summary = PatrolRoundUnknown, summary
		}
	}
}

func (r *patrolRounds) finish(round *PatrolRound, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.off {
		return
	}
	first := len(r.log) == 0
	if first && len(round.Resources) > 0 {
		r.write(PatrolLogEntry{At: now, Kind: PatrolLogStarted})
	}
	next := make(map[string]patrolRoundMemory, len(r.memory))
	for i := range round.Resources {
		looked := &round.Resources[i]
		memory := r.memory[looked.ResourceID]
		// Accepting covers a problem until it is over.
		memory.Accepted = slices.DeleteFunc(slices.Clone(memory.Accepted), func(id PatrolRoundCheckID) bool {
			return slices.ContainsFunc(looked.Checks, func(check PatrolRoundCheck) bool {
				return check.ends(id)
			})
		})
		memory.SeenAt = now
		memory.Open = r.follow(looked, memory.Open, first, now)
		if len(memory.Security) > 0 || !memory.Restart.IsZero() || !memory.Repair.IsZero() || memory.Restarts > 0 || len(memory.Accepted) > 0 || len(memory.Open) > 0 {
			next[looked.ResourceID] = memory
		}
	}
	for id, memory := range r.memory {
		if _, kept := next[id]; !kept && memory.SeenAt.Before(now) && !memory.SeenAt.IsZero() && now.Sub(memory.SeenAt) < patrolRoundForget &&
			!slices.ContainsFunc(round.Resources, func(looked PatrolRoundResource) bool { return looked.ResourceID == id }) {
			next[id] = memory
		}
	}
	r.memory = next
	r.latest, r.nextAt = round, round.NextAt
	r.markAccepted()
	if err := r.save(); err != nil {
		log.Warn().Err(err).Msg("Patrol could not save its rounds")
	}
}

// follow writes down which problems are new and which are over. A check that
// had no data, or wasn't made, says neither. What the very first round finds
// isn't new, so it is only remembered.
func (r *patrolRounds) follow(looked *PatrolRoundResource, open []PatrolRoundCheckID, first bool, now time.Time) []PatrolRoundCheckID {
	open = slices.Clone(open)
	for _, check := range looked.Checks {
		if check.quiet {
			continue
		}
		at := slices.Index(open, check.ID)
		entry := PatrolLogEntry{At: now, ResourceID: looked.ResourceID, Name: looked.Name, Check: check.ID, Summary: check.Summary}
		switch {
		case check.State == PatrolRoundAttention && at < 0:
			open = append(open, check.ID)
			entry.Kind = PatrolLogProblem
		case (check.State == PatrolRoundOK || check.State == PatrolRoundNote) && at >= 0:
			open = slices.Delete(open, at, at+1)
			entry.Kind = PatrolLogCleared
			if check.State == PatrolRoundNote && !check.over && (check.ID == PatrolRoundRunning || check.ID == PatrolRoundHealth || check.ID == PatrolRoundBackup) {
				entry.Kind = PatrolLogChanged
			}
		default:
			continue
		}
		if !first && !looked.repeats && !r.saidSkipped(entry) {
			r.write(entry)
		}
	}
	return open
}

// saidSkipped is true when the log already says so as an update Patrol skipped.
func (r *patrolRounds) saidSkipped(entry PatrolLogEntry) bool {
	if entry.Kind != PatrolLogProblem || entry.Check != PatrolRoundUpdates {
		return false
	}
	for _, earlier := range slices.Backward(r.log) {
		if canonicalPatrolScopeToken(earlier.ResourceID) == canonicalPatrolScopeToken(entry.ResourceID) {
			return earlier.Kind == PatrolLogSkipped && samePatrolHold(earlier.Summary, entry.Summary)
		}
	}
	return false
}

// write adds an entry. What Patrol changed is kept apart from what it noticed,
// so that a busy week can't push out the record of updates.
func (r *patrolRounds) write(entry PatrolLogEntry) {
	r.log = append(r.log, entry)
	same := 0
	for _, other := range r.log {
		if other.Kind.aboutUpdates() == entry.Kind.aboutUpdates() {
			same++
		}
	}
	if same > patrolLogMaxEntries {
		oldest := slices.IndexFunc(r.log, func(other PatrolLogEntry) bool {
			return other.Kind.aboutUpdates() == entry.Kind.aboutUpdates()
		})
		r.log = slices.Concat(r.log[:oldest], r.log[oldest+1:])
	}
}

func (k PatrolLogKind) aboutUpdates() bool {
	return k == PatrolLogUpdated || k == PatrolLogFailed || k == PatrolLogSkipped
}

// logUpdate writes down how installing updates went.
func (p *PatrolService) logUpdate(resourceID, before string, run PatrolUpdateRun) {
	entry := PatrolLogEntry{At: run.At, ResourceID: resourceID, Name: p.updateSubjectName(resourceID, before), Summary: run.Summary}
	switch run.State {
	case PatrolUpdateInstalled:
		entry.Kind = PatrolLogUpdated
	case PatrolUpdateFailed:
		entry.Kind = PatrolLogFailed
	case PatrolUpdateSkipped:
		entry.Kind = PatrolLogSkipped
	default:
		return
	}
	if p.rounds == nil {
		return
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	p.rounds.write(entry)
	if err := p.rounds.save(); err != nil {
		log.Warn().Err(err).Msg("Patrol could not save its log")
	}
}

// amendUpdate adds how an update turned out to what the log says about it.
func (p *PatrolService) amendUpdate(run PatrolUpdateRun) {
	if p.rounds == nil {
		return
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	for i := range p.rounds.log {
		// The time finds it: a container that was updated has a new ID.
		if entry := &p.rounds.log[i]; entry.Kind == PatrolLogUpdated && entry.At.Equal(run.At) {
			entry.Summary = run.Summary
			if err := p.rounds.save(); err != nil {
				log.Warn().Err(err).Msg("Patrol could not save its log")
			}
			return
		}
	}
}

// moveLog keeps what the log says about a container with it when it is
// recreated, so that each entry still leads there.
func (p *PatrolService) moveLog(from, to string) {
	if p.rounds == nil {
		return
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	changed := false
	for i := range p.rounds.log {
		if canonicalPatrolScopeToken(p.rounds.log[i].ResourceID) == canonicalPatrolScopeToken(from) {
			p.rounds.log[i].ResourceID, changed = to, true
		}
	}
	if changed {
		if err := p.rounds.save(); err != nil {
			log.Warn().Err(err).Msg("Patrol could not save its log")
		}
	}
}

// Log returns what Patrol noticed and did, newest first.
func (p *PatrolService) Log() []PatrolLogEntry {
	if p == nil || p.rounds == nil {
		return nil
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	entries := slices.Clone(p.rounds.log)
	slices.Reverse(entries)
	return entries
}

// markAccepted applies what people accepted to the latest round. A round that
// was handed out is never changed, so this builds a new one.
func (r *patrolRounds) markAccepted() {
	if r.latest == nil {
		return
	}
	round := *r.latest
	round.Resources = slices.Clone(round.Resources)
	round.Total, round.Attention = 0, 0
	for i := range round.Resources {
		looked := &round.Resources[i]
		looked.Checks = slices.Clone(looked.Checks)
		for j := range looked.Checks {
			check := &looked.Checks[j]
			check.Accepted = check.State == PatrolRoundAttention && slices.Contains(r.memory[looked.ResourceID].Accepted, check.accepting())
		}
		if looked.repeats {
			continue
		}
		round.Total++
		if len(looked.Attention()) > 0 {
			round.Attention++
		}
	}
	r.latest = &round
}

func (r *patrolRounds) save() error {
	return r.file.Save(patrolRoundsDocument{Version: patrolRoundsDocumentVersion, Off: r.off, Resources: r.memory, Log: r.log})
}

// RoundsOn says whether Patrol makes its rounds.
func (p *PatrolService) RoundsOn() bool {
	if p == nil || p.rounds == nil {
		return false
	}
	p.rounds.mu.Lock()
	defer p.rounds.mu.Unlock()
	return !p.rounds.off
}

// SetRoundsOn turns the rounds on or off. Off keeps what Patrol remembers, but
// shows nothing.
func (p *PatrolService) SetRoundsOn(on bool) error {
	if p == nil || p.rounds == nil {
		return ErrPatrolRoundsOff
	}
	r := p.rounds
	r.mu.Lock()
	defer r.mu.Unlock()
	previous := r.off
	r.off = !on
	if err := r.save(); err != nil {
		r.off = previous
		return err
	}
	if !on {
		r.latest, r.nextAt = nil, time.Time{}
	}
	return nil
}

// AcceptRoundCheck records that a person is fine with a problem, or no longer.
func (p *PatrolService) AcceptRoundCheck(resourceID string, check PatrolRoundCheckID, accepted bool) error {
	if p == nil || p.rounds == nil {
		return ErrPatrolRoundsOff
	}
	r := p.rounds
	r.mu.Lock()
	defer r.mu.Unlock()
	var fine PatrolRoundCheckID
	if r.latest != nil {
		for _, looked := range r.latest.Resources {
			for _, found := range looked.Checks {
				if looked.ResourceID == resourceID && found.ID == check && found.State == PatrolRoundAttention {
					fine = found.accepting()
				}
			}
		}
	}
	if fine == "" {
		return ErrPatrolRoundNotFound
	}
	previous := r.memory[resourceID]
	memory := previous
	memory.SeenAt = r.latest.CompletedAt
	memory.Accepted = slices.DeleteFunc(slices.Clone(memory.Accepted), func(id PatrolRoundCheckID) bool { return id == fine })
	if accepted {
		memory.Accepted = append(memory.Accepted, fine)
	}
	r.memory[resourceID] = memory
	if err := r.save(); err != nil {
		r.memory[resourceID] = previous
		return err
	}
	r.markAccepted()
	return nil
}
