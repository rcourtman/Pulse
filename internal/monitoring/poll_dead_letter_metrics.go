package monitoring

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const schedulerDeadLetterDepthHelp = "Number of tasks currently parked in the dead-letter queue per instance."

// Leave a short explicit zero for usual scrape intervals after the last
// positive sample, without retaining removed connection labels indefinitely.
const deadLetterZeroWindow = 5 * time.Minute

// The queue is the only source of live depth. A sampled gauge may outlive
// both the entry and its scheduler, so snapshots never write back to it.
type pollDeadLetterCollector struct {
	sampled *prometheus.GaugeVec
	depth   *prometheus.Desc
	started atomic.Bool

	mu      sync.Mutex
	sources map[*pollDeadLetterRuntime]struct{}
	recent  map[metricKey]time.Time
}

type pollDeadLetterRuntime struct {
	queue *TaskQueue
	done  <-chan struct{}
}

func (s *pollDeadLetterRuntime) active() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func newPollDeadLetterCollector(sampled *prometheus.GaugeVec) *pollDeadLetterCollector {
	return &pollDeadLetterCollector{
		sampled: sampled,
		depth: prometheus.NewDesc("pulse_scheduler_dead_letter_depth", schedulerDeadLetterDepthHelp,
			[]string{"instance_type", "instance"}, nil),
		sources: make(map[*pollDeadLetterRuntime]struct{}),
		recent:  make(map[metricKey]time.Time),
	}
}

func (pm *PollMetrics) usesLiveDeadLetters() bool {
	return pm.schedulerDeadLetters != nil && pm.schedulerDeadLetters.started.Load()
}

// trackDeadLetterQueue is called once by the owner of a running scheduler,
// not by a scrape or a poll result. In particular two live runtimes with
// the same instance labels are separate sources.
func (pm *PollMetrics) trackDeadLetterQueue(ctx context.Context, q *TaskQueue) func() {
	if pm == nil || pm.schedulerDeadLetters == nil || q == nil || ctx.Err() != nil {
		return func() {}
	}
	c := pm.schedulerDeadLetters
	source := &pollDeadLetterRuntime{queue: q, done: ctx.Done()}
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

func (c *pollDeadLetterCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.depth
}

func (c *pollDeadLetterCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.started.Load() {
		c.sampled.Collect(ch)
		return
	}

	c.mu.Lock()
	sources := make([]*pollDeadLetterRuntime, 0, len(c.sources))
	for source := range c.sources {
		sources = append(sources, source)
	}
	c.mu.Unlock()

	observedAt := time.Now()
	counts := make(map[metricKey]int)
	var labels []queuedTaskLabel
	for _, source := range sources {
		if !source.active() {
			continue
		}
		var readable bool
		labels, readable = source.queue.trySnapshotLabels(labels)
		if !source.active() {
			continue // The runtime retired while we read the queue.
		}
		if !readable {
			// Any label could also be in this queue. Do not emit partial
			// totals or historical zeros, or update retention from them.
			return
		}
		for _, label := range labels {
			counts[makeMetricKey(string(label.kind), label.name)]++
		}
	}

	c.mu.Lock()
	now := time.Now()
	expires := observedAt.Add(deadLetterZeroWindow)
	for key := range counts {
		// An overlapping scrape can finish out of order. Use the time it
		// began collecting, never its finish time, to extend retention.
		if expires.After(now) && expires.After(c.recent[key]) {
			c.recent[key] = expires
		}
	}
	// Keep recovered labels separate: growing the live counts map here
	// would rehash historical zeros under the runtime registration lock.
	var zeros []metricKey
	for key, expires := range c.recent {
		if !expires.After(now) {
			delete(c.recent, key)
		} else if _, ok := counts[key]; !ok {
			if zeros == nil {
				zeros = make([]metricKey, 0, max(0, len(c.recent)-len(counts)))
			}
			zeros = append(zeros, key)
		}
	}
	c.mu.Unlock()

	for key, count := range counts {
		ch <- prometheus.MustNewConstMetric(c.depth, prometheus.GaugeValue, float64(count), key.instanceType, key.instance)
	}
	for _, key := range zeros {
		ch <- prometheus.MustNewConstMetric(c.depth, prometheus.GaugeValue, 0, key.instanceType, key.instance)
	}
}
