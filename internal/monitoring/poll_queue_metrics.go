package monitoring

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const schedulerQueueDepthByTypeHelp = "Current scheduler queue depth partitioned by instance type."

// pollQueueCollector reads the active scheduler queues, not the last
// monitor to publish a result or answer Scheduler Health.
type pollQueueCollector struct {
	metrics       *PollMetrics
	depthByType   *prometheus.Desc
	queuedOverdue *prometheus.Desc
	dispatchIdle  *prometheus.Desc

	// The old sampled gauges support the integration harness, which drives
	// its queue itself. Once a scheduler starts, a sampled value must never
	// replace a live reading, even when the last scheduler stops.
	started atomic.Bool
	mu      sync.Mutex
	sources map[*pollQueueRuntime]struct{}
	seen    map[string]struct{}
}

type pollQueueRuntime struct {
	queue *TaskQueue
	done  <-chan struct{}
}

func (r pollQueueRuntime) active() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

func newPollQueueCollector(pm *PollMetrics) *pollQueueCollector {
	return &pollQueueCollector{
		metrics: pm,
		depthByType: prometheus.NewDesc("pulse_scheduler_queue_depth", schedulerQueueDepthByTypeHelp,
			[]string{"instance_type"}, nil),
		queuedOverdue: prometheus.NewDesc("pulse_scheduler_queued_poll_overdue_seconds",
			"Seconds past the scheduled time of the most overdue timestamped poll still queued in running schedulers; zero if none.",
			nil, nil),
		dispatchIdle: prometheus.NewDesc("pulse_scheduler_due_poll_dispatch_idle_seconds",
			"Longest time in seconds a running scheduler has had due queued polls without a dequeue or claim return; zero if none.",
			nil, nil),
		sources: make(map[*pollQueueRuntime]struct{}),
		seen:    make(map[string]struct{}),
	}
}

func (pm *PollMetrics) usesLiveSchedulerQueues() bool {
	return pm.schedulerQueues != nil && pm.schedulerQueues.started.Load()
}

// Register from the scheduler owner, not its workers. An active scheduler
// with no remaining workers is precisely when its unclaimed queue matters.
func (m *Monitor) trackSchedulerQueues(ctx context.Context) func() {
	untrackQueue := m.pollMetrics.trackTaskQueue(ctx, m.taskQueue)
	untrackDeadLetters := m.pollMetrics.trackDeadLetterQueue(ctx, m.deadLetterQueue)
	return func() {
		untrackQueue()
		untrackDeadLetters()
	}
}

func (pm *PollMetrics) trackTaskQueue(ctx context.Context, q *TaskQueue) func() {
	if pm == nil || pm.schedulerQueues == nil || q == nil || ctx.Err() != nil {
		return func() {}
	}
	c := pm.schedulerQueues
	source := &pollQueueRuntime{queue: q, done: ctx.Done()}
	c.mu.Lock()
	c.sources[source] = struct{}{}
	c.started.Store(true)
	c.mu.Unlock()

	return func() {
		c.mu.Lock()
		delete(c.sources, source)
		c.mu.Unlock()
	}
}

func (c *pollQueueCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.metrics.queueDepth.Desc()
	ch <- c.metrics.schedulerQueueReady.Desc()
	ch <- c.depthByType
	ch <- c.queuedOverdue
	ch <- c.dispatchIdle
}

func (c *pollQueueCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.started.Load() {
		c.metrics.queueDepth.Collect(ch)
		c.metrics.schedulerQueueReady.Collect(ch)
		c.metrics.schedulerQueueDepthByType.Collect(ch)
		// Legacy samples contain counts, not live queued work.
		ch <- prometheus.MustNewConstMetric(c.queuedOverdue, prometheus.GaugeValue, 0)
		ch <- prometheus.MustNewConstMetric(c.dispatchIdle, prometheus.GaugeValue, 0)
		return
	}

	c.mu.Lock()
	runtimes := make([]*pollQueueRuntime, 0, len(c.sources))
	for source := range c.sources {
		runtimes = append(runtimes, source)
	}
	c.mu.Unlock()

	depth, due := 0, 0
	complete := true
	var oldestOverdue float64
	var longestDispatchIdle time.Duration
	byType := make(map[string]int)
	counted := make(map[*TaskQueue]struct{}, len(runtimes))
	// Reuse one small buffer across this scrape's queues. Provider types
	// beyond the inline capacity can grow it without losing any counts.
	var inline [8]queuedTypeCount
	typeCounts := inline[:0]
	for _, runtime := range runtimes {
		if _, ok := counted[runtime.queue]; ok || !runtime.active() {
			continue
		}
		// Snapshot counts only heap entries, at the time of the read.
		// Do not hold the registry lock while acquiring a queue lock.
		snapshot, counts, readable := runtime.queue.trySnapshotWithTypeCounts(typeCounts)
		typeCounts = counts
		idleSince := runtime.queue.claimProgress.dispatchIdleSince()
		if !runtime.active() {
			continue // The scheduler stopped while we read its queue.
		}
		counted[runtime.queue] = struct{}{}
		if !idleSince.IsZero() {
			// Future deadlines cannot add dispatch age.
			longestDispatchIdle = max(longestDispatchIdle, time.Since(idleSince))
		}
		if !readable {
			complete = false
			continue
		}
		depth += snapshot.Depth
		due += snapshot.DueWithinSeconds
		oldestOverdue = max(oldestOverdue, snapshot.OldestOverdueSeconds)
		for _, sample := range typeCounts {
			byType[normalizeLabel(sample.kind)] += sample.count
		}
	}

	// Dispatch uses the watchdog's separate clock; it remains observable
	// without a heap snapshot. Never publish partial heap totals as live data.
	ch <- prometheus.MustNewConstMetric(c.dispatchIdle, prometheus.GaugeValue, longestDispatchIdle.Seconds())
	if !complete {
		return
	}

	c.mu.Lock()
	for name := range byType {
		c.seen[name] = struct{}{}
	}
	for name := range c.seen {
		if _, ok := byType[name]; !ok {
			byType[name] = 0
		}
	}
	c.mu.Unlock()

	ch <- prometheus.MustNewConstMetric(c.metrics.queueDepth.Desc(), prometheus.GaugeValue, float64(depth))
	ch <- prometheus.MustNewConstMetric(c.metrics.schedulerQueueReady.Desc(), prometheus.GaugeValue, float64(due))
	ch <- prometheus.MustNewConstMetric(c.queuedOverdue, prometheus.GaugeValue, oldestOverdue)
	for name, count := range byType {
		ch <- prometheus.MustNewConstMetric(c.depthByType, prometheus.GaugeValue, float64(count), name)
	}
}
