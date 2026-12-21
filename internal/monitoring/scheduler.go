package monitoring

import (
	"context"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// InstanceType represents a polling target category.
type InstanceType string

const (
	InstanceTypePVE          InstanceType = "pve"
	InstanceTypePBS          InstanceType = "pbs"
	InstanceTypePMG          InstanceType = "pmg"
	InstanceTypeAvailability InstanceType = "availability"
)

// StalenessSource provides normalized freshness hints for an instance.
// Concurrent plans may read it at the same time.
type StalenessSource interface {
	StalenessScore(instanceType InstanceType, instanceName string) (float64, bool)
}

// IntervalSelector chooses the next polling cadence for an instance.
type IntervalSelector interface {
	SelectInterval(req IntervalRequest) time.Duration
}

// TaskEnqueuer receives scheduled tasks for downstream execution.
type TaskEnqueuer interface {
	Enqueue(ctx context.Context, task ScheduledTask) error
}

// IntervalRequest bundles the context required to compute the next polling interval.
type IntervalRequest struct {
	Now            time.Time
	BaseInterval   time.Duration
	MinInterval    time.Duration
	MaxInterval    time.Duration
	LastInterval   time.Duration
	LastSuccess    time.Time
	LastScheduled  time.Time
	StalenessScore float64
	ErrorCount     int
	QueueDepth     int
	InstanceKey    string
	InstanceType   InstanceType
}

// TaskMetadata contains optional scheduling context carried across task planning.
type TaskMetadata struct {
	ChangeHash string
}

// InstanceDescriptor describes a monitored endpoint for scheduling purposes.
type InstanceDescriptor struct {
	Name          string
	Type          InstanceType
	LastSuccess   time.Time
	LastFailure   time.Time
	LastScheduled time.Time
	LastInterval  time.Duration
	// FixedInterval pins the instance to a user-configured cadence. When set,
	// the adaptive selector is bypassed entirely: availability checks promise
	// pollInterval x failureThreshold as the detection window, so the
	// scheduler must not probe faster on failure or slower when idle.
	FixedInterval time.Duration
	ErrorCount    int
	Metadata      TaskMetadata
}

// ScheduledTask represents a single polling opportunity planned by the scheduler.
type ScheduledTask struct {
	InstanceName string
	InstanceType InstanceType
	NextRun      time.Time
	Interval     time.Duration
	Priority     float64
	Metadata     TaskMetadata
}

type pollPlanKey struct {
	kind InstanceType
	name string
}

type pollPlanEntry struct {
	task ScheduledTask
	// Keep the selector's existing textual key without rebuilding it while
	// holding the planner lock. Fixed-only targets never need one.
	intervalKey string
}

// SchedulerConfig contains tunables for the adaptive scheduler.
type SchedulerConfig struct {
	BaseInterval time.Duration
	MinInterval  time.Duration
	MaxInterval  time.Duration
}

// DefaultSchedulerConfig returns conservative defaults that preserve current behaviour.
func DefaultSchedulerConfig() SchedulerConfig {
	return SchedulerConfig{
		BaseInterval: 10 * time.Second,
		MinInterval:  5 * time.Second,
		MaxInterval:  5 * time.Minute,
	}
}

// AdaptiveScheduler orchestrates poll execution plans using pluggable scoring strategies.
type AdaptiveScheduler struct {
	cfg       SchedulerConfig
	staleness StalenessSource
	interval  IntervalSelector
	enqueuer  TaskEnqueuer

	mu       sync.RWMutex
	lastPlan map[pollPlanKey]pollPlanEntry
}

// normalizedSchedulerConfig fills unset or inconsistent bounds with the
// defaults, as the scheduler does for the config it is given. Anything that
// derives from the intervals a scheduler will select reads this, so it agrees
// with the running scheduler on a partial or invalid configuration.
func normalizedSchedulerConfig(cfg SchedulerConfig) SchedulerConfig {
	if cfg.BaseInterval <= 0 {
		cfg.BaseInterval = DefaultSchedulerConfig().BaseInterval
	}
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = DefaultSchedulerConfig().MinInterval
	}
	if cfg.MaxInterval <= 0 || cfg.MaxInterval < cfg.MinInterval {
		cfg.MaxInterval = DefaultSchedulerConfig().MaxInterval
	}
	return cfg
}

// NewAdaptiveScheduler constructs a scheduler with safe defaults.
func NewAdaptiveScheduler(cfg SchedulerConfig, staleness StalenessSource, interval IntervalSelector, enqueuer TaskEnqueuer) *AdaptiveScheduler {
	cfg = normalizedSchedulerConfig(cfg)
	if staleness == nil {
		staleness = noopStalenessSource{}
	}
	if interval == nil {
		interval = newAdaptiveIntervalSelector(cfg)
	}
	if enqueuer == nil {
		enqueuer = noopTaskEnqueuer{}
	}

	return &AdaptiveScheduler{
		cfg:       cfg,
		staleness: staleness,
		interval:  interval,
		enqueuer:  enqueuer,
		lastPlan:  make(map[pollPlanKey]pollPlanEntry),
	}
}

// BuildPlan produces an ordered set of scheduled tasks for the supplied inventory.
func (s *AdaptiveScheduler) BuildPlan(now time.Time, inventory []InstanceDescriptor, queueDepth int) []ScheduledTask {
	return s.buildPlan(now, inventory, queueDepth, nil)
}

// With monitorFreshness, inventory is a private roster that planning may enrich.
func (s *AdaptiveScheduler) buildPlan(now time.Time, inventory []InstanceDescriptor, queueDepth int, monitorFreshness *StalenessTracker) []ScheduledTask {
	if len(inventory) == 0 {
		return nil
	}

	tasks := make([]ScheduledTask, len(inventory))
	s.buildUnsortedPlan(now, inventory, queueDepth, tasks, monitorFreshness)
	// Order the private slice without holding the shared planner lock.
	if len(tasks) > 1 {
		sort.Sort(pollPlanOrder(tasks))
	}
	return tasks
}

// Order the task slice by index so comparing deadlines does not copy two
// complete ScheduledTask values and swapping does not go through reflection.
type pollPlanOrder []ScheduledTask

func (p pollPlanOrder) Len() int { return len(p) }

func (p pollPlanOrder) Less(i, j int) bool {
	a, b := &p[i], &p[j]
	if byTime := a.NextRun.Compare(b.NextRun); byTime != 0 {
		return byTime < 0
	}
	if a.Priority == b.Priority {
		return a.InstanceName < b.InstanceName
	}
	return a.Priority > b.Priority
}

func (p pollPlanOrder) Swap(i, j int) { p[i], p[j] = p[j], p[i] }

// planSuccessor takes the same planning path as the inventory scan, but
// returns a task value so the poll worker does not allocate a result slice.
func (s *AdaptiveScheduler) planSuccessor(now time.Time, instance InstanceDescriptor, queueDepth int, monitorFreshness *StalenessTracker) ScheduledTask {
	var task [1]ScheduledTask
	s.buildUnsortedPlan(now, []InstanceDescriptor{instance}, queueDepth, task[:], monitorFreshness)
	return task[0]
}

// buildUnsortedPlan fills a zeroed destination with one slot per instance.
func (s *AdaptiveScheduler) buildUnsortedPlan(now time.Time, inventory []InstanceDescriptor, queueDepth int, tasks []ScheduledTask, monitorFreshness *StalenessTracker) {
	// Read freshness before locking the shared planner. Waiting on the
	// tracker for a full inventory must not block a cached plan read or a
	// poll worker that already has the freshness it needs to reschedule.
	// Stage the scores in the result slice to avoid a second allocation.
	// In production the monitor and the adaptive scheduler share the same
	// tracker. Derive metadata and priority from the same observation, using
	// one lookup per target and one scoring clock per plan. A custom scoring
	// source still supplies its own priorities.
	tracker, _ := s.staleness.(*StalenessTracker)
	if monitorFreshness != nil && tracker == monitorFreshness {
		scoreAt := time.Now()
		for start := 0; start < len(inventory); start += pollFreshnessBatchSize {
			end := min(start+pollFreshnessBatchSize, len(inventory))
			tracker.stagePollFreshness(scoreAt, inventory[start:end], tasks[start:end])
		}
	} else {
		for i := range inventory {
			inst := &inventory[i]
			if monitorFreshness != nil {
				if snap, ok := monitorFreshness.snapshot(inst.Type, inst.Name); ok {
					inst.LastSuccess = snap.LastSuccess
					inst.LastFailure = snap.LastError
					inst.Metadata.ChangeHash = snap.ChangeHash
				}
			}
			if score, ok := s.staleness.StalenessScore(inst.Type, inst.Name); ok {
				tasks[i].Priority = score
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for i, inst := range inventory {
		key := pollPlanKey{kind: inst.Type, name: inst.Name}
		cached := s.lastPlan[key]
		score := tasks[i].Priority

		lastScheduled := inst.LastScheduled
		lastInterval := inst.LastInterval
		if lastScheduled.IsZero() {
			lastScheduled = cached.task.NextRun
		}
		if lastInterval == 0 {
			lastInterval = cached.task.Interval
		}
		if lastInterval == 0 {
			lastInterval = s.cfg.BaseInterval
		}

		nextInterval := inst.FixedInterval
		if nextInterval <= 0 {
			if cached.intervalKey == "" {
				cached.intervalKey = schedulerKey(inst.Type, inst.Name)
			}
			nextInterval = s.interval.SelectInterval(IntervalRequest{
				Now:            now,
				BaseInterval:   s.cfg.BaseInterval,
				MinInterval:    s.cfg.MinInterval,
				MaxInterval:    s.cfg.MaxInterval,
				LastInterval:   lastInterval,
				LastSuccess:    inst.LastSuccess,
				LastScheduled:  lastScheduled,
				StalenessScore: score,
				ErrorCount:     inst.ErrorCount,
				QueueDepth:     queueDepth + i,
				InstanceKey:    cached.intervalKey,
				InstanceType:   inst.Type,
			})
			if nextInterval <= 0 {
				nextInterval = s.cfg.BaseInterval
			}
			if nextInterval < s.cfg.MinInterval {
				nextInterval = s.cfg.MinInterval
			}
			if nextInterval > s.cfg.MaxInterval {
				nextInterval = s.cfg.MaxInterval
			}
		}

		nextRun := now
		if !lastScheduled.IsZero() {
			if lastScheduled.After(now) {
				// The previously planned run has not elapsed yet. Planning
				// passes run every poll tick, so re-adding an interval here
				// compounds NextRun ahead of wall-clock faster than time
				// passes, and once the adaptive interval stretches beyond the
				// tick cadence the instance is never due again (#1437). Keep
				// the pending slot, tightening it only when the freshly
				// selected interval now justifies an earlier run.
				nextRun = lastScheduled
				if candidate := now.Add(nextInterval); candidate.Before(nextRun) {
					nextRun = candidate
				}
			} else {
				nextRun = lastScheduled.Add(nextInterval)
			}
		} else if !inst.LastSuccess.IsZero() {
			nextRun = inst.LastSuccess.Add(nextInterval)
		}
		if nextRun.Before(now) {
			nextRun = now
		}

		task := ScheduledTask{
			InstanceName: inst.Name,
			InstanceType: inst.Type,
			NextRun:      nextRun,
			Interval:     nextInterval,
			Priority:     score,
			Metadata:     inst.Metadata,
		}

		cached.task = task
		s.lastPlan[key] = cached
		tasks[i] = task
	}
}

// FilterDue returns tasks whose NextRun is at or before now.
func (s *AdaptiveScheduler) FilterDue(now time.Time, tasks []ScheduledTask) []ScheduledTask {
	if len(tasks) == 0 {
		return nil
	}

	due := make([]ScheduledTask, 0, len(tasks))
	for _, task := range tasks {
		if !task.NextRun.After(now) {
			due = append(due, task)
		}
	}
	return due
}

// DispatchDue enqueues due tasks using the configured sink for tracking purposes.
func (s *AdaptiveScheduler) DispatchDue(ctx context.Context, now time.Time, tasks []ScheduledTask) []ScheduledTask {
	if s == nil {
		return tasks
	}
	due := s.FilterDue(now, tasks)
	if len(due) == 0 {
		return due
	}
	for _, task := range due {
		if err := s.enqueuer.Enqueue(ctx, task); err != nil {
			log.Warn().
				Err(err).
				Str("instance", task.InstanceName).
				Str("type", string(task.InstanceType)).
				Msg("Failed to enqueue scheduled task")
		}
	}
	return due
}

// MaxInterval is the longest interval the scheduler selects for an instance
// without a fixed interval. A healthy instance's staleness score is near zero
// right after each successful poll, so its cadence stretches toward this
// bound; freshness judged by anything shorter flags healthy instances stale.
func (s *AdaptiveScheduler) MaxInterval() time.Duration {
	if s == nil {
		return 0
	}
	return s.cfg.MaxInterval
}

// LastScheduled returns the last recorded task for the given instance, if any.
func (s *AdaptiveScheduler) LastScheduled(instanceType InstanceType, instanceName string) (ScheduledTask, bool) {
	if s == nil {
		return ScheduledTask{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.lastPlan[pollPlanKey{kind: instanceType, name: instanceName}]
	return entry.task, ok
}

type noopStalenessSource struct{}

func (noopStalenessSource) StalenessScore(instanceType InstanceType, instanceName string) (float64, bool) {
	return 0, false
}

type adaptiveIntervalSelector struct {
	mu             sync.Mutex
	state          map[string]time.Duration
	rng            *rand.Rand
	alpha          float64
	jitterFraction float64
	queueStretch   float64
	errorPenalty   float64
}

func newAdaptiveIntervalSelector(_ SchedulerConfig) *adaptiveIntervalSelector {
	return &adaptiveIntervalSelector{
		state:          make(map[string]time.Duration),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
		alpha:          0.6,
		jitterFraction: 0.05,
		queueStretch:   0.1,
		errorPenalty:   0.6,
	}
}

func (a *adaptiveIntervalSelector) SelectInterval(req IntervalRequest) time.Duration {
	min := req.MinInterval
	max := req.MaxInterval
	if max <= 0 || max < min {
		max = min
	}

	score := clampFloat(req.StalenessScore, 0, 1)
	span := float64(max - min)
	// target is mathematically in [min, max] since score ∈ [0,1] and span >= 0
	target := time.Duration(float64(min) + span*(1-score))

	if req.ErrorCount > 0 {
		penalty := 1 + a.errorPenalty*float64(req.ErrorCount)
		if penalty > 0 {
			target = time.Duration(float64(target) / penalty)
			if target < min {
				target = min
			}
		}
	}

	if req.QueueDepth > 1 {
		stretch := 1 + a.queueStretch*float64(req.QueueDepth-1)
		target = time.Duration(float64(target) * stretch)
		if target > max {
			target = max
		}
	}

	base := req.LastInterval
	if base <= 0 {
		base = req.BaseInterval
	}

	var smoothed time.Duration
	key := req.InstanceKey
	if key == "" {
		key = string(req.InstanceType)
	}

	a.mu.Lock()
	prev, ok := a.state[key]
	if ok {
		base = prev
	}
	smoothed = time.Duration(a.alpha*float64(target) + (1-a.alpha)*float64(base))
	if smoothed < min {
		smoothed = min
	}
	if smoothed > max {
		smoothed = max
	}
	a.state[key] = smoothed
	var jitter float64
	if a.jitterFraction > 0 && smoothed > 0 {
		jitter = (a.rng.Float64()*2 - 1) * a.jitterFraction
	}
	a.mu.Unlock()

	if jitter != 0 {
		smoothed = time.Duration(float64(smoothed) * (1 + jitter))
	}

	if smoothed < min {
		smoothed = min
	}
	if smoothed > max {
		smoothed = max
	}

	return smoothed
}

func clampFloat(v, min, max float64) float64 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

type noopTaskEnqueuer struct{}

func (noopTaskEnqueuer) Enqueue(ctx context.Context, task ScheduledTask) error {
	return nil
}
