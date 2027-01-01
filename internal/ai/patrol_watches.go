package ai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// A Patrol watch is a saved instruction that Patrol checks itself, from data
// Pulse already collects. It needs no AI model: the instruction is read by
// ReadPatrolInstruction, and a watch that trips raises an alert for the
// resource it is about. Everything after that is an ordinary alert.
//
// It is stored as an ordinary Patrol objective whose observer uses the format
// below, so it shares the objective store, its limits and its API.
const patrolObserverWatchFormat = "pulse-watch/v1"

const (
	// Watches raised findings before they raised alerts. One that is still open
	// is closed when watches start.
	patrolWatchFindingIDPrefix = "patrol-watch:"
	patrolWatchResolveReplaced = "patrol_watch:replaced_by_alert"

	patrolWatchSampleInterval     = 30 * time.Second
	patrolWatchDiskSampleInterval = 5 * time.Minute
	patrolWatchLease              = 30 * time.Minute
	patrolWatchMaxReadingAge      = 5 * time.Minute
	// patrolWatchSettleTime is how long after starting Pulse a machine may still
	// be listed as offline only because it has not reported again yet.
	patrolWatchSettleTime = 2 * time.Minute

	patrolWatchHistoryWindow = 7 * 24 * time.Hour
	patrolWatchHistoryMin    = 24 * time.Hour
	// A straight line through the history predicts at most this many times as
	// far ahead as the history reaches back.
	patrolWatchForecastReach = 5
	patrolWatchForecastFit   = 0.6
	patrolWatchNearlyFull    = 95.0

	// patrolWatchMaxNamed is how many resources a watch on everything names.
	patrolWatchMaxNamed = 3
	// patrolWatchGoneAfter is how long a resource must be missing before Patrol
	// takes it as removed. A host that drops out takes its guests with it.
	patrolWatchGoneAfter = 15 * time.Minute
)

// PatrolWatchState is what a watch found at its last check.
type PatrolWatchState string

const (
	// PatrolWatchChecking means there is no verdict yet: the first check has not
	// run, or a check failed and Patrol is confirming it.
	PatrolWatchChecking PatrolWatchState = "checking"
	PatrolWatchOK       PatrolWatchState = "ok"
	PatrolWatchTripped  PatrolWatchState = "tripped"
	// PatrolWatchUnknown means the check ran but the data it needs is missing.
	PatrolWatchUnknown PatrolWatchState = "unknown"
)

// PatrolWatchReading is the latest result of a watch.
type PatrolWatchReading struct {
	Kind      PatrolWatchKind  `json:"kind"`
	State     PatrolWatchState `json:"state"`
	Summary   string           `json:"summary"`
	CheckedAt *time.Time       `json:"checked_at,omitempty"`
	// TrippedAt is when the alert about the current problem began.
	TrippedAt *time.Time `json:"tripped_at,omitempty"`
}

// PatrolWatchHistory returns a resource's disk use, in percent, over the given
// time. It is how a watch sees history without knowing where it is kept.
type PatrolWatchHistory func(resourceID string, window time.Duration) []MetricPoint

// PatrolAlerts is where a watch that trips raises its alert. The alert manager
// implements it.
type PatrolAlerts interface {
	RaiseRequestedAlert(request alerts.RequestedAlert, now time.Time) (since time.Time, told bool)
	RecoverRequestedAlert(requestID, resourceID string, now time.Time)
	RequestedAlertsOpen(requestID string) map[string]time.Time
	RetireRequestedAlerts(wanted func(requestID, resourceID string) bool)
	SendsNotifications() bool
	ToldAbout(alertID string) bool
}

type patrolWatchProbe struct {
	Runtime string          `json:"runtime"`
	Watch   PatrolWatchSpec `json:"watch"`
}

type patrolWatchRuntime struct {
	mu        sync.Mutex
	startedAt time.Time
	// nextDue and readings are keyed by objective ID, failures by objective ID
	// and resource.
	nextDue  map[string]time.Time
	readings map[string]PatrolWatchReading
	failures map[string]int
	// unreadable remembers, by objective ID, the wording Patrol could not read
	// as a watch, so that a sweep every few seconds doesn't try it again.
	unreadable map[string]patrolUnreadableBrief
	// ran remembers, by objective ID and resource, what a watch on everything
	// has seen running, and missing since when it can't find a resource that
	// has an open alert.
	ran     map[string]bool
	missing map[string]time.Time
}

type patrolUnreadableBrief struct {
	brief, resourceName string
	everything          bool
}

func newPatrolWatchRuntime() *patrolWatchRuntime {
	return &patrolWatchRuntime{
		nextDue:  make(map[string]time.Time),
		readings: make(map[string]PatrolWatchReading),
		failures: make(map[string]int),

		unreadable: make(map[string]patrolUnreadableBrief),
		ran:        make(map[string]bool),
		missing:    make(map[string]time.Time),
	}
}

// readBrief is patrolWatchForBrief for a saved instruction.
func (r *patrolWatchRuntime) readBrief(objectiveID, brief, resourceName string, everything bool) (PatrolWatchSpec, bool) {
	read := patrolWatchForBrief
	if everything {
		read = func(brief, _ string) (PatrolWatchSpec, bool) { return patrolWatchForEverything(brief) }
	}
	if r == nil {
		return read(brief, resourceName)
	}
	wording := patrolUnreadableBrief{brief: brief, resourceName: resourceName, everything: everything}
	r.mu.Lock()
	known, found := r.unreadable[objectiveID]
	r.mu.Unlock()
	if found && known == wording {
		return PatrolWatchSpec{}, false
	}
	spec, ok := read(brief, resourceName)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ok {
		delete(r.unreadable, objectiveID)
	} else {
		r.unreadable[objectiveID] = wording
	}
	return spec, ok
}

// forgetUnreadable drops what was remembered about instructions that are gone.
func (r *patrolWatchRuntime) forgetUnreadable(objectives []PatrolObjective) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.unreadable {
		if !slices.ContainsFunc(objectives, func(objective PatrolObjective) bool { return objective.ID == id }) {
			delete(r.unreadable, id)
		}
	}
}

func (s PatrolWatchSpec) sampleInterval() time.Duration {
	if s.Kind == PatrolWatchDiskFilling || s.Kind == PatrolWatchDisk {
		return patrolWatchDiskSampleInterval
	}
	if s.readsApp() {
		return patrolAppSampleInterval
	}
	return patrolWatchSampleInterval
}

// confirmations is how many checks in a row must fail before Patrol says so.
func (s PatrolWatchSpec) confirmations() int {
	switch s.Kind {
	case PatrolWatchCPU, PatrolWatchMemory:
		return max(1, int(time.Duration(s.Minutes)*time.Minute/s.sampleInterval()))
	default:
		return 2
	}
}

func (s PatrolWatchSpec) valid() bool {
	percent := s.Threshold >= 1 && s.Threshold < 100
	switch s.Kind {
	case PatrolWatchRunning, PatrolWatchSeeding, PatrolWatchBlocking:
		return true
	case PatrolWatchDownloads:
		return s.Hours >= 1 && s.Hours <= patrolWatchMaxStuckHours
	case PatrolWatchDiskFilling:
		return s.Days >= 1 && s.Days <= patrolWatchMaxFillDays
	case PatrolWatchDisk:
		return percent
	case PatrolWatchCPU, PatrolWatchMemory:
		return percent && s.Minutes >= 1 && s.Minutes <= patrolWatchMaxMinutes
	case PatrolWatchTemperature:
		return s.Threshold >= 20 && s.Threshold <= 150
	default:
		return false
	}
}

// SetWatchHistory supplies the history a disk watch predicts from.
func (p *PatrolService) SetWatchHistory(history PatrolWatchHistory) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.watchHistory = history
}

// SetAlerts supplies the alerts of the organization Patrol works for.
func (p *PatrolService) SetAlerts(alerts PatrolAlerts) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.watchAlerts = alerts
}

func (p *PatrolService) patrolAlerts() PatrolAlerts {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.watchAlerts
}

// StartWatches begins checking saved watches. They use no AI model, so they run
// whether or not Patrol itself has been started. Calling it again does nothing.
func (p *PatrolService) StartWatches(ctx context.Context) {
	p.mu.Lock()
	if p.watchStop != nil {
		p.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	p.watchStop = stop
	p.mu.Unlock()
	p.watchRuntime.mu.Lock()
	p.watchRuntime.startedAt = time.Now()
	p.watchRuntime.mu.Unlock()
	p.closeWatchFindings()
	go p.objectiveObserverLoop(ctx, stop)
}

// StopWatches stops checking saved watches.
func (p *PatrolService) StopWatches() {
	p.mu.Lock()
	stop := p.watchStop
	p.watchStop = nil
	p.mu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	p.appRuntime.closeAll()
	if p.findings != nil {
		if err := p.findings.ForceSave(); err != nil {
			log.Error().Err(err).Msg("Patrol watches: failed to save findings on stop")
		}
	}
}

// PatrolInstructionReading is a part of an instruction together with whether
// Patrol can act on it for a particular resource.
type PatrolInstructionReading struct {
	Kind PatrolInstructionKind `json:"kind"`
	// Text is the part in the person's own words.
	Text string `json:"text"`
	// Brief is what Patrol would save. Empty when it would save nothing.
	Brief string `json:"brief,omitempty"`
	// Detail says how a watch works, or why Patrol cannot do this part.
	Detail string `json:"detail"`
	Ready  bool   `json:"ready"`
}

// ReadInstruction explains what Patrol would do with an instruction about one
// resource. It saves nothing.
func (p *PatrolService) ReadInstruction(text, resourceID string) ([]PatrolInstructionReading, bool) {
	resource, found := p.watchResources()[canonicalPatrolScopeToken(resourceID)]
	if !found {
		return nil, false
	}
	modelReady := p.modelReady()

	parts := ReadPatrolInstruction(text, resource.Name)
	readings := make([]PatrolInstructionReading, 0, len(parts))
	for _, part := range parts {
		reading := PatrolInstructionReading{Kind: part.Kind, Text: part.Text}
		switch part.Kind {
		case PatrolInstructionWatch:
			reading.Brief = part.Watch.Brief()
			gap := patrolWatchGap(resource, *part.Watch)
			if part.Watch.readsApp() {
				_, gap = p.appConnectionFor(resource.ID, *part.Watch)
			}
			if gap != "" {
				reading.Detail = gap
				break
			}
			reading.Ready = true
			reading.Detail = part.Watch.describe()
		case PatrolInstructionDo:
			reading.Detail = "Patrol won't do this from an instruction. To have it install updates, set a time under Updates."
		default:
			if part.Forbids {
				reading.Detail = "An instruction can't stop Pulse from changing something. To block every automated fix here, choose Manage and turn on Never auto-remediate."
				break
			}
			if modelReady {
				reading.Brief = part.Text
				reading.Ready = true
				reading.Detail = "Your AI model will work out how to watch this. Patrol shows here whether it could."
				break
			}
			reading.Detail = "Patrol can't watch this by itself. With an AI model connected, it can try to work out how."
		}
		readings = append(readings, reading)
	}
	return readings, true
}

func (s PatrolWatchSpec) describe() string {
	switch s.Kind {
	case PatrolWatchRunning:
		return "Checked every 30 seconds. Tells you after 2 checks in a row find it stopped."
	case PatrolWatchDiskFilling:
		return "Checked every 5 minutes, using up to 7 days of history. Also tells you at 95% full."
	case PatrolWatchDisk:
		return "Checked every 5 minutes. Tells you after 2 checks in a row are over the limit."
	case PatrolWatchTemperature:
		return "Checked every 30 seconds. Tells you after 2 checks in a row are over the limit."
	case PatrolWatchDownloads:
		return fmt.Sprintf("Checked every minute. Tells you when something is waiting and nothing has moved for %s, or when the download client or indexers fail.", formatPatrolWatchHours(s.Hours))
	case PatrolWatchSeeding:
		return "Checked every minute. Tells you when no finished torrent is seeding, one has an error, or qBittorrent is offline."
	case PatrolWatchBlocking:
		return "Checked every minute. Tells you when blocking is turned off for good or DNS stops answering. A timed pause is fine."
	default:
		return fmt.Sprintf("Checked every 30 seconds. Tells you when every check for %s is over the limit.", formatPatrolWatchMinutes(s.Minutes))
	}
}

// patrolWatchGap says what is missing before a watch could work, or nothing.
func patrolWatchGap(resource unifiedresources.Resource, spec PatrolWatchSpec) string {
	switch spec.Kind {
	case PatrolWatchDiskFilling, PatrolWatchDisk:
		if _, _, ok := patrolWatchDiskUse(resource); !ok {
			return "Pulse can't see disk use here. " + patrolWatchDataHint(resource)
		}
	case PatrolWatchCPU:
		if _, ok := patrolResourceMetricValue(resource, "cpu_percent"); !ok {
			return "Pulse can't see CPU use here."
		}
	case PatrolWatchMemory:
		if resource.Metrics == nil || resource.Metrics.Memory == nil || unifiedMemoryUnavailable(resource.Metrics.Memory) {
			return "Pulse can't see memory use here. " + patrolWatchDataHint(resource)
		}
	case PatrolWatchTemperature:
		if _, ok := patrolResourceMetricValue(resource, "temperature_celsius"); !ok {
			return "Pulse has no temperature reading here."
		}
	}
	return ""
}

func patrolWatchDataHint(resource unifiedresources.Resource) string {
	if resource.Type == unifiedresources.ResourceTypeVM {
		return "Turn on the QEMU guest agent or install the Pulse agent inside the VM."
	}
	if resource.Type == unifiedresources.ResourceTypeAppContainer {
		return "Ask for this on the machine it runs on instead."
	}
	return "Install the Pulse agent to add it."
}

func (p *PatrolService) watchResources() map[string]unifiedresources.Resource {
	p.mu.RLock()
	provider := p.unifiedResourceProvider
	p.mu.RUnlock()
	return patrolUnifiedResourcesByID(patrolRuntimeState{unifiedResourceProvider: provider})
}

// InstallWatch turns a saved instruction into a running watch when Patrol can
// read all of it without AI. Anything else is returned unchanged.
func (p *PatrolService) InstallWatch(objective PatrolObjective, now time.Time) PatrolObjective {
	if p == nil || !patrolWatchInstallable(objective) {
		return objective
	}
	p.rememberContainers(objective.Scope.ResourceIDs...)
	return p.installWatch(objective, p.watchResources(), now)
}

func patrolWatchInstallable(objective PatrolObjective) bool {
	rejected := objective.Status == PatrolObjectiveActive && objective.Observer != nil && objective.Observer.State == PatrolObserverRejected
	return rejected || patrolObjectiveNeedsPlanning(objective)
}

func (p *PatrolService) installWatch(objective PatrolObjective, resources map[string]unifiedresources.Resource, now time.Time) PatrolObjective {
	store := p.GetObjectiveStore()
	if store == nil {
		return objective
	}
	name := ""
	if len(objective.Scope.ResourceIDs) == 1 {
		name = resources[canonicalPatrolScopeToken(objective.Scope.ResourceIDs[0])].Name
	}
	spec, ok := p.watchRuntime.readBrief(objective.ID, objective.Brief, name, patrolWatchesEverything(objective))
	// Extra context may change what was meant, so leave that to a model.
	if !ok || strings.TrimSpace(objective.OptionalContext) != "" {
		return objective
	}
	probe, err := json.Marshal(patrolWatchProbe{Runtime: patrolObserverWatchFormat, Watch: spec})
	if err != nil {
		return objective
	}
	updated, err := store.ProposeObserver(objective.ID, ProposePatrolObserverInput{
		ExpectedRevision: objective.Revision,
		EvidenceFit:      PatrolObserverEvidenceFitDirect,
		Interpretation:   spec.Brief(),
		TriggerKinds:     []PatrolObserverTriggerKind{PatrolObserverTriggerInterval},
		ProbeJSON:        string(probe),
		WakeEvidence:     spec.describe(),
		RequirementsJSON: "{}",
		Actor:            "patrol:watch",
	}, now)
	for err == nil && updated.Observer.State != PatrolObserverInstalled {
		next := *clonePatrolObserver(updated.Observer)
		if artifact, found := store.GetObserverArtifact(objective.ID); found {
			next.Artifact = &artifact
		}
		if next.State == PatrolObserverProposed {
			next.State = PatrolObserverValidated
		} else {
			next.State = PatrolObserverInstalled
		}
		updated, err = store.RecordObserver(objective.ID, updated.Revision, next, "patrol:watch", now)
	}
	if err != nil {
		if !errors.Is(err, ErrPatrolObjectiveConflict) {
			log.Warn().Err(err).Str("objective_id", objective.ID).Msg("Patrol watch could not be started")
		}
		if current, found := store.Get(objective.ID, now); found {
			return current
		}
		return objective
	}
	return updated
}

// patrolWatchSpecFor returns the watch an objective runs, if it is one. Only
// Pulse installs watches: a model that proposes this format stays at proposed,
// and the observer runtime then rejects it.
func patrolWatchSpecFor(store *PatrolObjectiveStore, objective PatrolObjective) (PatrolWatchSpec, bool) {
	if store == nil || objective.Observer == nil || objective.Observer.State != PatrolObserverInstalled {
		return PatrolWatchSpec{}, false
	}
	artifact, ok := store.GetObserverArtifact(objective.ID)
	if !ok {
		return PatrolWatchSpec{}, false
	}
	var probe patrolWatchProbe
	if err := json.Unmarshal(artifact.Probe, &probe); err != nil || probe.Runtime != patrolObserverWatchFormat || !probe.Watch.valid() {
		return PatrolWatchSpec{}, false
	}
	return probe.Watch, true
}

// WatchReading returns the latest result of an objective that is a watch.
func (p *PatrolService) WatchReading(objective PatrolObjective) (PatrolWatchReading, bool) {
	if p == nil || p.watchRuntime == nil || objective.Status != PatrolObjectiveActive {
		return PatrolWatchReading{}, false
	}
	spec, ok := patrolWatchSpecFor(p.GetObjectiveStore(), objective)
	if !ok {
		return PatrolWatchReading{}, false
	}
	p.watchRuntime.mu.Lock()
	defer p.watchRuntime.mu.Unlock()
	if reading, found := p.watchRuntime.readings[objective.ID]; found && reading.Kind == spec.Kind {
		return reading, true
	}
	return PatrolWatchReading{Kind: spec.Kind, State: PatrolWatchChecking, Summary: "First check is about to run."}, true
}

// WaitsForModel is true for an instruction Patrol can't watch by itself while
// there is no AI model to work out how.
func (p *PatrolService) WaitsForModel(objective PatrolObjective) bool {
	return p != nil && patrolObjectiveNeedsPlanning(objective) && !p.modelReady()
}

func (p *PatrolService) modelReady() bool {
	p.mu.RLock()
	service := p.aiService
	patrolEnabled := p.config.Enabled && strings.TrimSpace(p.config.RuntimeBlockedReason) == ""
	p.mu.RUnlock()
	return patrolEnabled && service != nil && service.IsEnabled()
}

// processWatches checks every watch that is due and returns the objectives that
// are not watches, for the model-designed observers to handle.
func (p *PatrolService) processWatches(store *PatrolObjectiveStore, objectives []PatrolObjective, now time.Time) ([]PatrolObjective, []patrolObserverHealthUpdate) {
	if p.watchRuntime == nil {
		return objectives, nil
	}
	var resources map[string]unifiedresources.Resource
	inventory := func() map[string]unifiedresources.Resource {
		if resources == nil {
			p.refreshReadStateForRun()
			resources = p.watchResources()
		}
		return resources
	}

	rest := make([]PatrolObjective, 0, len(objectives))
	active := make(map[string]bool)
	wanted := make(map[string]PatrolObjective)
	var health []patrolObserverHealthUpdate
	for _, objective := range objectives {
		// Saved before this build could read it, or while Patrol was not running.
		if patrolWatchInstallable(objective) {
			objective = p.installWatch(objective, inventory(), now)
		}
		spec, ok := patrolWatchSpecFor(store, objective)
		if !ok {
			rest = append(rest, objective)
			continue
		}
		if objective.Status != PatrolObjectiveActive {
			continue
		}
		active[objective.ID] = true
		wanted[objective.ID] = objective
		if !p.watchRuntime.claim(objective.ID, now, spec.sampleInterval()) {
			continue
		}
		state := p.checkWatch(objective, spec, inventory(), now)
		if validUntil := objective.Observer.ValidUntil; state != PatrolWatchUnknown && (validUntil == nil || validUntil.Sub(now) <= patrolWatchLease/2) {
			health = append(health, patrolObserverHealthUpdate{
				ObjectiveID: objective.ID, ObserverID: objective.Observer.ID, Version: objective.Observer.Version,
				ValidUntil: now.Add(patrolWatchLease), EvidenceAt: now,
			})
		}
	}
	p.watchRuntime.retain(active)
	p.watchRuntime.forgetUnreadable(objectives)
	if alerts := p.patrolAlerts(); alerts != nil {
		// Nothing checks a deleted, paused or moved watch any more, so its
		// alert could never clear.
		alerts.RetireRequestedAlerts(func(objectiveID, resourceID string) bool {
			objective, found := wanted[objectiveID]
			if !found {
				return false
			}
			if patrolWatchesEverything(objective) {
				return !p.watchRuntime.gone(objectiveID, resourceID, resources, now)
			}
			return slices.ContainsFunc(objective.Scope.ResourceIDs, func(id string) bool {
				return canonicalPatrolScopeToken(id) == canonicalPatrolScopeToken(resourceID)
			})
		})
	}
	return rest, health
}

func (r *patrolWatchRuntime) claim(objectiveID string, now time.Time, interval time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if due, found := r.nextDue[objectiveID]; found && now.Before(due) {
		return false
	}
	r.nextDue[objectiveID] = now.Add(interval)
	return true
}

func (r *patrolWatchRuntime) retain(active map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.nextDue {
		if !active[id] {
			delete(r.nextDue, id)
			delete(r.readings, id)
		}
	}
	inactive := func(key string) bool {
		id, _, _ := strings.Cut(key, "\x00")
		return !active[id]
	}
	maps.DeleteFunc(r.failures, func(key string, _ int) bool { return inactive(key) })
	maps.DeleteFunc(r.ran, func(key string, _ bool) bool { return inactive(key) })
	maps.DeleteFunc(r.missing, func(key string, _ time.Time) bool { return inactive(key) })
}

// recordFailure counts checks in a row that failed for one resource. A check
// that passes ends the row and returns how long it was.
func (r *patrolWatchRuntime) recordFailure(objectiveID, resourceID string, failed bool) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := objectiveID + "\x00" + resourceID
	if !failed {
		failures := r.failures[key]
		delete(r.failures, key)
		return failures
	}
	r.failures[key]++
	return r.failures[key]
}

// patrolWatchSample is one check of one resource.
type patrolWatchSample struct {
	state   PatrolWatchState
	summary string
	// title and description say what is wrong when state is tripped.
	title       string
	description string
	// value is the reading, and mountpoint where it was taken, for a watch with
	// a limit.
	value      float64
	mountpoint string
}

func (p *PatrolService) checkWatch(objective PatrolObjective, spec PatrolWatchSpec, resources map[string]unifiedresources.Resource, now time.Time) PatrolWatchState {
	alerts := p.patrolAlerts()
	open := make(map[string]bool)
	if alerts != nil {
		for resourceID := range alerts.RequestedAlertsOpen(objective.ID) {
			open[canonicalPatrolScopeToken(resourceID)] = true
		}
	}
	summaries := make(map[PatrolWatchState][]string)
	everything := patrolWatchesEverything(objective)
	resourceIDs := objective.Scope.ResourceIDs
	if everything {
		resourceIDs = p.everythingWatched(objective.ID, spec, resources, open)
	}
	several := everything || len(resourceIDs) > 1
	var trippedAt *time.Time
	for _, resourceID := range resourceIDs {
		resource, found := resources[canonicalPatrolScopeToken(resourceID)]
		sample := patrolWatchSample{state: PatrolWatchUnknown, summary: "Pulse can't see this right now."}
		if found {
			sample = p.sampleWatch(resource, spec, now)
		}
		switch sample.state {
		case PatrolWatchTripped:
			failures := p.watchRuntime.recordFailure(objective.ID, resourceID, true)
			if !open[canonicalPatrolScopeToken(resourceID)] && failures < spec.confirmations() {
				// Not reported yet, so neither a problem nor fine.
				sample.state = PatrolWatchChecking
				sample.summary += " Checking again before telling you."
				break
			}
			if alerts == nil {
				break
			}
			since, told := alerts.RaiseRequestedAlert(patrolWatchAlert(objective, resource, spec, sample), now)
			if told && (trippedAt == nil || since.Before(*trippedAt)) {
				trippedAt = &since
			}
			if !alerts.SendsNotifications() {
				sample.summary += " Alert notifications are off, so Pulse won't message you."
			}
		case PatrolWatchOK:
			failed := p.watchRuntime.recordFailure(objective.ID, resourceID, false) > 0
			if alerts != nil && (failed || open[canonicalPatrolScopeToken(resourceID)]) {
				alerts.RecoverRequestedAlert(objective.ID, resource.ID, now)
			}
		}
		// Missing data neither confirms nor clears a problem.
		summary := sample.summary
		if several {
			name := resource.Name
			if name == "" {
				name = resourceID
			}
			summary = name + ": " + summary
		}
		summaries[sample.state] = append(summaries[sample.state], summary)
	}

	reading := PatrolWatchReading{Kind: spec.Kind, CheckedAt: &now, TrippedAt: trippedAt}
	order := []PatrolWatchState{PatrolWatchTripped, PatrolWatchUnknown, PatrolWatchChecking, PatrolWatchOK}
	if everything {
		// Somewhere in a whole setup a reading is nearly always missing. That
		// says little about the rest.
		order = []PatrolWatchState{PatrolWatchTripped, PatrolWatchChecking, PatrolWatchOK, PatrolWatchUnknown}
		if len(resourceIDs) == 0 {
			reading.State = PatrolWatchUnknown
			reading.Summary = "Pulse has no readings for this yet."
		}
	}
	for _, state := range order {
		found := summaries[state]
		if len(found) == 0 {
			continue
		}
		reading.State = state
		switch {
		case state == PatrolWatchOK && several:
			reading.Summary = fmt.Sprintf("All %d are fine.", len(found))
			if len(found) == 1 {
				reading.Summary = found[0]
			}
			if missing := len(summaries[PatrolWatchUnknown]); missing > 0 {
				reading.Summary += fmt.Sprintf(" No current reading for %d more.", missing)
			}
		case everything && len(found) > patrolWatchMaxNamed:
			reading.Summary = fmt.Sprintf("%s And %d more.", strings.Join(found[:patrolWatchMaxNamed], " "), len(found)-patrolWatchMaxNamed)
		default:
			reading.Summary = strings.Join(found, " ")
		}
		break
	}
	p.watchRuntime.mu.Lock()
	p.watchRuntime.readings[objective.ID] = reading
	p.watchRuntime.mu.Unlock()
	return reading.State
}

// patrolWatchesEverything is true for an instruction that names no resources.
func patrolWatchesEverything(objective PatrolObjective) bool {
	return len(objective.Scope.ResourceIDs) == 0
}

// everythingWatched lists what a watch on everything can check at the moment,
// by name. It leaves out resources that never had the reading, and ones that
// were already stopped, so that neither looks like a problem.
func (p *PatrolService) everythingWatched(objectiveID string, spec PatrolWatchSpec, resources map[string]unifiedresources.Resource, open map[string]bool) []string {
	watched := make([]unifiedresources.Resource, 0, len(resources))
	for token, resource := range resources {
		if open[token] || p.watchCovers(objectiveID, spec, resource) {
			watched = append(watched, resource)
		}
	}
	slices.SortFunc(watched, func(a, b unifiedresources.Resource) int {
		return cmp.Or(cmp.Compare(patrolWatchResourceName(a), patrolWatchResourceName(b)), cmp.Compare(a.ID, b.ID))
	})
	ids := make([]string, 0, len(watched))
	for _, resource := range watched {
		ids = append(ids, resource.ID)
	}
	return ids
}

func (p *PatrolService) watchCovers(objectiveID string, spec PatrolWatchSpec, resource unifiedresources.Resource) bool {
	if spec.readsApp() {
		_, gap := p.appConnectionFor(resource.ID, spec)
		return gap == ""
	}
	offline := resource.Status == unifiedresources.StatusOffline
	if spec.Kind != PatrolWatchRunning {
		return !offline && patrolWatchGap(resource, spec) == ""
	}
	switch resource.Type {
	case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer,
		unifiedresources.ResourceTypeAppContainer, unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG:
	default:
		return false
	}
	return p.watchRuntime.hasRun(objectiveID, resource)
}

// hasRun reports whether a watch has seen a resource running.
func (r *patrolWatchRuntime) hasRun(objectiveID string, resource unifiedresources.Resource) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := objectiveID + "\x00" + canonicalPatrolScopeToken(resource.ID)
	if resource.Status == unifiedresources.StatusOnline || resource.Status == unifiedresources.StatusWarning {
		r.ran[key] = true
	}
	return r.ran[key]
}

// gone reports whether a resource has been missing long enough to count as
// removed. Without an inventory to look in there is nothing to say.
func (r *patrolWatchRuntime) gone(objectiveID, resourceID string, resources map[string]unifiedresources.Resource, now time.Time) bool {
	if len(resources) == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	token := canonicalPatrolScopeToken(resourceID)
	key := objectiveID + "\x00" + token
	if _, found := resources[token]; found {
		delete(r.missing, key)
		return false
	}
	since, known := r.missing[key]
	if !known {
		since = now
		r.missing[key] = now
	}
	if now.Sub(since) < patrolWatchGoneAfter {
		return false
	}
	delete(r.missing, key)
	return true
}

func (p *PatrolService) sampleWatch(resource unifiedresources.Resource, spec PatrolWatchSpec, now time.Time) patrolWatchSample {
	if spec.readsApp() {
		// The app answers for itself, however Pulse sees the machine it is on.
		return p.sampleApp(resource, spec, now)
	}
	name := patrolWatchResourceName(resource)
	unknown := func(summary string) patrolWatchSample {
		return patrolWatchSample{state: PatrolWatchUnknown, summary: summary}
	}
	seen := resource.LastSeen
	if seen.IsZero() {
		seen = resource.UpdatedAt
	}
	offline := resource.Status == unifiedresources.StatusOffline
	if spec.Kind == PatrolWatchRunning && offline && p.watchRuntime.settling(now) {
		return unknown("Pulse has just started and is waiting for fresh data.")
	}
	// A machine that reports for itself goes quiet when it stops, so for those
	// the silence behind an offline status is the evidence, not a gap in it.
	silenceIsEvidence := spec.Kind == PatrolWatchRunning && offline && patrolWatchReportsItself(resource)
	if !silenceIsEvidence && !seen.IsZero() && now.Sub(seen) > patrolWatchMaxReadingAge {
		return unknown("Pulse has had no fresh data for " + formatPatrolWatchAge(now.Sub(seen)) + ".")
	}

	if spec.Kind == PatrolWatchRunning {
		switch resource.Status {
		case unifiedresources.StatusOffline:
			if patrolWatchReportsItself(resource) {
				return patrolWatchSample{
					state: PatrolWatchTripped, summary: "Offline.",
					title:       name + " has gone offline",
					description: "Pulse can no longer reach " + name + ". It may have stopped or lost its connection.",
				}
			}
			return patrolWatchSample{
				state: PatrolWatchTripped, summary: "Stopped.",
				title: name + " has stopped",
			}
		case unifiedresources.StatusOnline, unifiedresources.StatusWarning:
			return patrolWatchSample{state: PatrolWatchOK, summary: "Running."}
		default:
			return unknown("Pulse can't tell whether this is running.")
		}
	}
	// A stopped guest reports zeros, which are not readings.
	if offline {
		return unknown("Not running, so there is nothing to measure.")
	}
	if gap := patrolWatchGap(resource, spec); gap != "" {
		return unknown(strings.TrimSpace(gap))
	}

	switch spec.Kind {
	case PatrolWatchDiskFilling:
		return p.sampleDiskFilling(resource, name, spec, now)
	case PatrolWatchDisk:
		used, disk, _ := patrolWatchDiskUse(resource)
		where := patrolDiskLocation(disk)
		sample := patrolWatchSample{
			state: PatrolWatchOK, summary: fmt.Sprintf("%.0f%% full%s.", used, where),
			value: used, mountpoint: disk.Mountpoint,
		}
		if used > spec.Threshold {
			sample.state = PatrolWatchTripped
			sample.title = fmt.Sprintf("%s disk is over %s%%", name, formatPatrolWatchNumber(spec.Threshold))
			sample.description = fmt.Sprintf("The disk%s is %.0f%% full.", where, used)
		}
		return sample
	case PatrolWatchTemperature:
		value, _ := patrolResourceMetricValue(resource, "temperature_celsius")
		sample := patrolWatchSample{state: PatrolWatchOK, summary: fmt.Sprintf("%.0f°C.", value), value: value}
		if value > spec.Threshold {
			sample.state = PatrolWatchTripped
			sample.title = fmt.Sprintf("%s is over %s°C", name, formatPatrolWatchNumber(spec.Threshold))
			sample.description = fmt.Sprintf("The temperature is %.0f°C.", value)
		}
		return sample
	default:
		label, metric := "CPU", "cpu_percent"
		if spec.Kind == PatrolWatchMemory {
			label, metric = "Memory", "memory_percent"
			if resource.Type == unifiedresources.ResourceTypeVM || resource.Type == unifiedresources.ResourceTypeSystemContainer {
				if evidence := unifiedresources.GuestMemoryEvidenceForResource(&resource, now); !evidence.PressureKnown {
					return unknown("Pulse can't tell how much of this memory is really in use. " + patrolWatchDataHint(resource))
				}
			}
		}
		value, _ := patrolResourceMetricValue(resource, metric)
		sample := patrolWatchSample{state: PatrolWatchOK, summary: fmt.Sprintf("%s at %.0f%%.", label, value), value: value}
		if value > spec.Threshold {
			sample.state = PatrolWatchTripped
			sample.title = fmt.Sprintf("%s %s has stayed over %s%%", name, patrolWatchMetricLabel(label), formatPatrolWatchNumber(spec.Threshold))
			sample.description = fmt.Sprintf("%s use is %.0f%% and has been over %s%% for at least %s.", label, value, formatPatrolWatchNumber(spec.Threshold), formatPatrolWatchMinutes(spec.Minutes))
		}
		return sample
	}
}

// patrolWatchReportsItself is true for a machine Pulse hears from directly,
// rather than through the host it runs on.
func patrolWatchReportsItself(resource unifiedresources.Resource) bool {
	switch resource.Type {
	case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG:
		return true
	default:
		return false
	}
}

func (r *patrolWatchRuntime) settling(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.startedAt.IsZero() && now.Sub(r.startedAt) < patrolWatchSettleTime
}

func patrolWatchMetricLabel(label string) string {
	if label == "Memory" {
		return "memory"
	}
	return label
}

func patrolWatchResourceName(resource unifiedresources.Resource) string {
	if name := strings.TrimSpace(resource.Name); name != "" {
		return name
	}
	return resource.ID
}

func (p *PatrolService) sampleDiskFilling(resource unifiedresources.Resource, name string, spec PatrolWatchSpec, now time.Time) patrolWatchSample {
	used, disk, _ := patrolWatchDiskUse(resource)
	where := patrolDiskLocation(disk)
	level := fmt.Sprintf("%.0f%% full%s", used, where)
	if used >= patrolWatchNearlyFull {
		return patrolWatchSample{
			state: PatrolWatchTripped, summary: level + ".",
			title:       name + " disk is nearly full",
			description: fmt.Sprintf("The disk%s is %.0f%% full.", where, used),
		}
	}
	p.mu.RLock()
	history := p.watchHistory
	p.mu.RUnlock()
	overall, _ := patrolResourceMetricValue(resource, "disk_percent")
	if history == nil {
		return patrolWatchSample{state: PatrolWatchOK, summary: level + ". Patrol has no history to predict from."}
	}
	trend := patrolDiskTrendFrom(history(resource.ID, patrolWatchHistoryWindow), overall)
	// The history is for the resource metric, not necessarily the fullest
	// mount. HostDiskUsagePercent records the first reported filesystem.
	if trend.filling {
		level = fmt.Sprintf("%.0f%% full", overall)
		if agent := resource.Agent; resource.Type == unifiedresources.ResourceTypeAgent && agent != nil && len(agent.Disks) > 0 {
			first := agent.Disks[0]
			if name := cmp.Or(first.Mountpoint, first.Device); name != "" && first.Usage == overall {
				level += " on " + name
			}
		}
	}
	switch {
	case trend.span < patrolWatchHistoryMin:
		return patrolWatchSample{state: PatrolWatchOK, summary: level + ". Patrol needs a day of history before it can predict."}
	case !trend.filling && where != "" && used-overall >= 1:
		// The history is of another filesystem, or of all of them together.
		return patrolWatchSample{state: PatrolWatchOK, summary: level + ". Patrol can't predict when that fills, because Pulse keeps no history of it."}
	case !trend.filling:
		return patrolWatchSample{state: PatrolWatchOK, summary: level + " and not filling up."}
	case trend.daysToFull > float64(spec.Days):
		return patrolWatchSample{state: PatrolWatchOK, summary: fmt.Sprintf("%s. At this rate it fills in about %s.", level, formatPatrolWatchDays(trend.daysToFull))}
	}
	days := formatPatrolWatchDays(trend.daysToFull)
	return patrolWatchSample{
		state:       PatrolWatchTripped,
		summary:     fmt.Sprintf("%s. At this rate it fills in about %s.", level, days),
		title:       fmt.Sprintf("%s disk will fill up in about %s", name, days),
		description: fmt.Sprintf("The disk is %.0f%% full and has been growing by about %.1f%% a day.", overall, trend.perDay),
	}
}

type patrolDiskTrend struct {
	span       time.Duration
	perDay     float64
	daysToFull float64
	// known is true when there is enough history to say how it changes.
	known bool
	// filling is true when growth is steady enough to predict from.
	filling bool
}

// patrolDiskTrendFrom fits a straight line to disk use against real time, so
// uneven sampling does not skew it.
func patrolDiskTrendFrom(points []MetricPoint, current float64) patrolDiskTrend {
	if len(points) < 2 {
		return patrolDiskTrend{}
	}
	points = append([]MetricPoint(nil), points...)
	sort.Slice(points, func(i, j int) bool { return points[i].Timestamp.Before(points[j].Timestamp) })
	start := points[0].Timestamp
	trend := patrolDiskTrend{span: points[len(points)-1].Timestamp.Sub(start)}
	if trend.span < patrolWatchHistoryMin || len(points) < 12 {
		return trend
	}
	trend.known = true
	var sumX, sumY float64
	for _, point := range points {
		sumX += point.Timestamp.Sub(start).Hours() / 24
		sumY += point.Value
	}
	count := float64(len(points))
	meanX, meanY := sumX/count, sumY/count
	var covariance, varianceX, varianceY, prefix, stepVariance float64
	for i, point := range points {
		dx, dy := point.Timestamp.Sub(start).Hours()/24-meanX, point.Value-meanY
		covariance += dx * dy
		varianceX += dx * dx
		varianceY += dy * dy
		// A single jump halfway through a flat week fits a line surprisingly
		// well. Compare it with two flat levels split at each reading. Their
		// sums relative to the overall mean are prefix and -prefix.
		prefix += dy
		left := float64(i + 1)
		if left < count && prefix < 0 {
			stepVariance = max(stepVariance, prefix*prefix*(1/left+1/(count-left)))
		}
	}
	if varianceX == 0 || varianceY == 0 {
		return trend
	}
	trend.perDay = covariance / varianceX
	lineVariance := covariance * covariance / varianceX
	if trend.perDay < 0.1 || lineVariance/varianceY < patrolWatchForecastFit || lineVariance <= stepVariance {
		return trend
	}
	trend.daysToFull = (100 - current) / trend.perDay
	trend.filling = trend.daysToFull <= trend.span.Hours()/24*patrolWatchForecastReach
	return trend
}

func patrolDiskLocation(disk unifiedresources.DiskInfo) string {
	if disk.Mountpoint != "" {
		return " on " + disk.Mountpoint
	}
	if disk.Device != "" {
		return " on " + disk.Device
	}
	return ""
}

// Keep the reading and the filesystem it belongs to together. Some devices
// report a name but no mountpoint.
func patrolWatchDiskUse(resource unifiedresources.Resource) (percent float64, fullest unifiedresources.DiskInfo, ok bool) {
	var disks []unifiedresources.DiskInfo
	if resource.Proxmox != nil {
		disks = resource.Proxmox.Disks
	}
	if resource.Agent != nil && len(resource.Agent.Disks) > 0 {
		disks = resource.Agent.Disks
	}
	if percent, fullest, ok = patrolFullestFilesystem(disks); ok {
		return percent, fullest, true
	}
	percent, ok = patrolResourceMetricValue(resource, "disk_percent")
	// Proxmox reports 0 for a VM whose disks it cannot look inside.
	return percent, fullest, ok && percent > 0
}

// patrolFullestFilesystem returns the fullest one and how full it is. It reports
// false when none can be read.
func patrolFullestFilesystem(disks []unifiedresources.DiskInfo) (percent float64, fullest unifiedresources.DiskInfo, ok bool) {
	for _, disk := range disks {
		if disk.Total <= 0 || disk.Used < 0 || disk.Used > disk.Total {
			continue
		}
		used := float64(disk.Used) / float64(disk.Total) * 100
		// Space kept back for root can't be used, so df and the alerts show a
		// fuller disk than used over total does.
		if disk.Usage <= 100 {
			used = max(used, disk.Usage)
		}
		if !ok || used > percent {
			percent, fullest, ok = used, disk, true
		}
	}
	return percent, fullest, ok
}

func formatPatrolWatchDays(days float64) string {
	switch {
	case days < 1:
		return "a day"
	case days < 14:
		if rounded := int(math.Round(days)); rounded > 1 {
			return fmt.Sprintf("%d days", rounded)
		}
		return "a day"
	case days < 60:
		return fmt.Sprintf("%d weeks", int(math.Round(days/7)))
	default:
		return fmt.Sprintf("%d months", int(math.Round(days/30)))
	}
}

func formatPatrolWatchAge(age time.Duration) string {
	switch {
	case age < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(age.Minutes()))
	case age < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(age.Hours()))
	default:
		return fmt.Sprintf("%d days", int(age.Hours()/24))
	}
}

// IsPatrolWatchFinding reports whether a finding came from a watch, from when
// watches raised findings.
func IsPatrolWatchFinding(f *Finding) bool {
	return f != nil && strings.HasPrefix(f.ID, patrolWatchFindingIDPrefix)
}

// patrolWatchAlert puts a failed check into words, ending with the request it
// answers.
func patrolWatchAlert(objective PatrolObjective, resource unifiedresources.Resource, spec PatrolWatchSpec, sample patrolWatchSample) alerts.RequestedAlert {
	alert := alerts.RequestedAlert{
		RequestID: objective.ID, Request: objective.Brief, Resource: resource, Level: alerts.AlertLevelWarning,
		Message:    strings.Join(strings.Fields(sample.title+". "+sample.description), " ") + " You asked: “" + objective.Brief + "”.",
		Summary:    strings.TrimSuffix(sample.summary, "."),
		Mountpoint: sample.mountpoint,
	}
	switch spec.Kind {
	case PatrolWatchRunning:
		alert.Type = alerts.RequestedDownAlertType
		if patrolWatchReportsItself(resource) {
			// As serious as Pulse's own alert for a machine that goes quiet.
			alert.Level = alerts.AlertLevelCritical
		}
	case PatrolWatchDiskFilling:
		alert.Type = alerts.RequestedDiskForecastAlertType
	case PatrolWatchDisk:
		alert.Type = alerts.RequestedDiskAlertType
	case PatrolWatchCPU:
		alert.Type = alerts.RequestedCPUAlertType
	case PatrolWatchMemory:
		alert.Type = alerts.RequestedMemoryAlertType
	case PatrolWatchTemperature:
		alert.Type = alerts.RequestedTemperatureAlertType
	default:
		alert.Type = alerts.RequestedAppAlertType
	}
	if spec.Threshold > 0 {
		alert.Value, alert.Threshold = sample.value, spec.Threshold
	}
	return alert
}

// resolveOwnFinding closes a finding only Patrol itself can clear.
func (p *PatrolService) resolveOwnFinding(id, reason string) {
	p.findings.resolveOpen(id, reason)
	p.mu.RLock()
	resolveUnified := p.unifiedFindingResolver
	p.mu.RUnlock()
	if resolveUnified != nil {
		resolveUnified(id)
	}
}

// closeWatchFindings closes what watches left open from when they raised
// findings. A problem that is still there comes back as an alert.
func (p *PatrolService) closeWatchFindings() {
	if p.findings == nil {
		return
	}
	for _, finding := range p.findings.GetAll(nil) {
		if finding.ResolvedAt == nil && IsPatrolWatchFinding(finding) {
			p.resolveOwnFinding(finding.ID, patrolWatchResolveReplaced)
		}
	}
}
