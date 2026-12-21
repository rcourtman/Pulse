package monitoring

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalerrors "github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

func TestAvailabilityRosterReadMetricsStartAtZero(t *testing.T) {
	const name = "pulse_scheduler_availability_roster_reads_total"
	reg := prometheus.NewPedanticRegistry()
	newPollMetrics(reg)
	const want = `# HELP pulse_scheduler_availability_roster_reads_total Completed Availability planning roster reads by result: error, empty, or targets.
# TYPE pulse_scheduler_availability_roster_reads_total counter
pulse_scheduler_availability_roster_reads_total{result="empty"} 0
pulse_scheduler_availability_roster_reads_total{result="error"} 0
pulse_scheduler_availability_roster_reads_total{result="targets"} 0
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), name); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerQueueScrapeCountsEachActiveQueueOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewRegistry()
		pm := newPollMetrics(reg)
		left := &Monitor{pollMetrics: pm, taskQueue: NewTaskQueue()}
		right := &Monitor{pollMetrics: pm, taskQueue: NewTaskQueue()}
		due := time.Now().Add(time.Minute)
		left.taskQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "one", NextRun: due})
		right.taskQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "one", NextRun: due})
		right.taskQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "two", NextRun: due})

		start := func(m *Monitor, id int) func() {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			untrack := m.trackSchedulerQueues(ctx)
			t.Cleanup(untrack)
			done := make(chan struct{})
			go func() {
				defer close(done)
				m.taskWorker(ctx, id)
			}()
			synctest.Wait()
			return func() {
				cancel()
				<-done
				untrack()
			}
		}
		stopLeftFirst := start(left, 1)
		stopLeftLast := start(left, 2)
		stopRight := start(right, 1)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		scrape := func(want ...string) {
			t.Helper()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("scrape returned HTTP %d", rec.Code)
			}
			for _, line := range want {
				if !strings.Contains(rec.Body.String(), "\n"+line+"\n") {
					t.Errorf("scrape did not contain %q:\n%s", line, rec.Body)
				}
			}
		}
		pveTwo := `pulse_scheduler_queue_depth{instance_type="pve"} 2`
		pveOne := `pulse_scheduler_queue_depth{instance_type="pve"} 1`
		pbsOne := `pulse_scheduler_queue_depth{instance_type="pbs"} 1`
		// A one-monitor snapshot must not overwrite the process-wide gauges.
		left.updateQueueDepthMetric()
		scrape("pulse_monitor_poll_queue_depth 3", pveTwo, pbsOne)
		stopLeftFirst()
		scrape("pulse_monitor_poll_queue_depth 3", pveTwo, pbsOne)
		stopLeftLast()
		scrape("pulse_monitor_poll_queue_depth 2", pveOne, pbsOne)
		stopRight()
		scrape("pulse_monitor_poll_queue_depth 0", "pulse_scheduler_queue_due_soon 0",
			`pulse_scheduler_queue_depth{instance_type="pve"} 0`, `pulse_scheduler_queue_depth{instance_type="pbs"} 0`)
	})
}

func TestPollStalenessGaugesAgeWithoutNewResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewRegistry()
		pm := newPollMetrics(reg)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		const connection = `pulse_monitor_poll_staleness_seconds{instance="fixture-pve",instance_type="pve"}`
		const node = `pulse_monitor_node_poll_staleness_seconds{instance="fixture-pve",instance_type="pve",node="fixture-node"}`
		const connectionTime = `pulse_monitor_poll_last_success_timestamp{instance="fixture-pve",instance_type="pve"}`
		const nodeTime = `pulse_monitor_node_poll_last_success_timestamp{instance="fixture-pve",instance_type="pve",node="fixture-node"}`
		const never = `pulse_monitor_poll_staleness_seconds{instance="fixture-pbs",instance_type="pbs"}`
		const neverNode = `pulse_monitor_node_poll_staleness_seconds{instance="fixture-pve",instance_type="pve",node="fixture-never"}`
		scrape := func(phase string, want ...string) string {
			t.Helper()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: scrape returned HTTP %d", phase, rec.Code)
			}
			body := rec.Body.String()
			for _, line := range want {
				if !strings.Contains(body, "\n"+line+"\n") {
					t.Errorf("%s: missing exact sample %q", phase, line)
				}
			}
			for line := range strings.SplitSeq(body, "\n") {
				if strings.HasPrefix(line, "pulse_monitor_poll_staleness_seconds{") ||
					strings.HasPrefix(line, "pulse_monitor_node_poll_staleness_seconds{") {
					t.Log(phase + ": " + line)
				}
			}
			return body
		}
		if body := scrape("before any observation"); strings.Contains(body, connection) || strings.Contains(body, node) {
			t.Fatal("a source without an observed result must not export age zero")
		}
		record := func(ok bool, end time.Time) {
			pm.RecordResult(PollResult{InstanceType: "pve", InstanceName: "fixture-pve", Success: ok, StartTime: end.Add(-time.Second), EndTime: end})
			pm.RecordNodeResult(NodePollResult{InstanceType: "pve", InstanceName: "fixture-pve", NodeName: "fixture-node", Success: ok, StartTime: end.Add(-time.Second), EndTime: end})
		}
		// Distinguish an observed first failure from an unobserved source.
		now := time.Now()
		pm.RecordResult(PollResult{InstanceType: "pbs", InstanceName: "fixture-pbs", StartTime: now.Add(-time.Second), EndTime: now})
		pm.RecordNodeResult(NodePollResult{InstanceType: "pve", InstanceName: "fixture-pve", NodeName: "fixture-never", StartTime: now.Add(-time.Second), EndTime: now})
		body := scrape("first failure", never+" -1", neverNode+" -1")
		if strings.Contains(body, "_last_success_timestamp") {
			t.Fatal("a first failure must not export a success timestamp")
		}
		if _, ok := pm.lastSuccessFor("pbs", "fixture-pbs"); ok {
			t.Fatal("a failure without a success must not supply a scheduler timestamp")
		}
		record(true, now)
		stamp := strconv.FormatFloat(float64(now.Unix()), 'g', -1, 64)
		scrape("first success", connection+" 0", node+" 0", never+" -1", neverNode+" -1",
			connectionTime+" "+stamp, nodeTime+" "+stamp)

		time.Sleep(45 * time.Second) // virtual time, no new poll results
		oneSuccess := `pulse_monitor_poll_total{instance="fixture-pve",instance_type="pve",result="success"} 1`
		scrape("no result for 45s", connection+" 45", node+" 45", never+" -1", neverNode+" -1", oneSuccess)
		record(false, time.Now())
		time.Sleep(15 * time.Second)
		scrape("later failure did not refresh success", connection+" 60", node+" 60", never+" -1", neverNode+" -1", oneSuccess)

		// A new accepted result refreshes age; a future timestamp (e.g. a wall
		// clock step on a timestamp without monotonic time) never makes it negative.
		record(true, time.Now().Add(10*time.Second))
		scrape("new success", connection+" 0", node+" 0", never+" -1", neverNode+" -1")
		time.Sleep(20 * time.Second)
		scrape("age resumes after recovery", connection+" 10", node+" 10", never+" -1", neverNode+" -1")
	})
}

// newTestPollMetrics creates a PollMetrics instance with an isolated registry for testing.
func newTestPollMetrics(t *testing.T) *PollMetrics {
	t.Helper()
	return newPollMetrics(prometheus.NewRegistry())
}

// getGaugeValue returns the value of a prometheus gauge.
func getGaugeValue(g prometheus.Gauge) float64 {
	m := &dto.Metric{}
	if err := g.Write(m); err != nil {
		return 0
	}
	return m.GetGauge().GetValue()
}

// getGaugeVecValue returns the value for specific labels from a GaugeVec.
func getGaugeVecValue(gv *prometheus.GaugeVec, labels ...string) float64 {
	m := &dto.Metric{}
	gauge, err := gv.GetMetricWithLabelValues(labels...)
	if err != nil {
		return 0
	}
	if err := gauge.Write(m); err != nil {
		return 0
	}
	return m.GetGauge().GetValue()
}

func TestUpdateQueueSnapshot_SetsDueWithinSeconds(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 42,
		PerType:          map[string]int{},
	})

	got := getGaugeValue(pm.schedulerQueueReady)
	if got != 42 {
		t.Fatalf("schedulerQueueReady = %v, want 42", got)
	}
}

func TestUpdateQueueSnapshot_UpdatesPerTypeQueueDepth(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 0,
		PerType: map[string]int{
			"pve": 10,
			"pbs": 5,
			"pmg": 3,
		},
	})

	cases := []struct {
		instanceType string
		want         float64
	}{
		{"pve", 10},
		{"pbs", 5},
		{"pmg", 3},
	}

	for _, tc := range cases {
		got := getGaugeVecValue(pm.schedulerQueueDepthByType, tc.instanceType)
		if got != tc.want {
			t.Errorf("queue_depth{instance_type=%q} = %v, want %v", tc.instanceType, got, tc.want)
		}
	}
}

func TestUpdateQueueSnapshot_ClearsStaleTypeKeys(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	// First snapshot with pve and pbs
	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 0,
		PerType: map[string]int{
			"pve": 10,
			"pbs": 5,
		},
	})

	// Verify initial values
	if got := getGaugeVecValue(pm.schedulerQueueDepthByType, "pve"); got != 10 {
		t.Fatalf("initial pve = %v, want 10", got)
	}
	if got := getGaugeVecValue(pm.schedulerQueueDepthByType, "pbs"); got != 5 {
		t.Fatalf("initial pbs = %v, want 5", got)
	}

	// Second snapshot with only pve (pbs should be cleared)
	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 0,
		PerType: map[string]int{
			"pve": 8,
		},
	})

	if got := getGaugeVecValue(pm.schedulerQueueDepthByType, "pve"); got != 8 {
		t.Errorf("updated pve = %v, want 8", got)
	}
	if got := getGaugeVecValue(pm.schedulerQueueDepthByType, "pbs"); got != 0 {
		t.Errorf("stale pbs should be 0, got %v", got)
	}
}

func TestUpdateQueueSnapshot_EmptySnapshot(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	// First add some data
	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 10,
		PerType: map[string]int{
			"pve": 5,
		},
	})

	// Then clear with empty snapshot
	pm.UpdateQueueSnapshot(QueueSnapshot{
		DueWithinSeconds: 0,
		PerType:          map[string]int{},
	})

	if got := getGaugeValue(pm.schedulerQueueReady); got != 0 {
		t.Errorf("schedulerQueueReady = %v, want 0", got)
	}
	if got := getGaugeVecValue(pm.schedulerQueueDepthByType, "pve"); got != 0 {
		t.Errorf("pve should be cleared to 0, got %v", got)
	}
}

func TestUpdateDeadLetterCounts_EmptyClearsPrevious(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	// First add some tasks
	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "pve1"},
		{Type: "pbs", Instance: "pbs1"},
	})

	// Verify they were set
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 1 {
		t.Fatalf("initial pve/pve1 = %v, want 1", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pbs", "pbs1"); got != 1 {
		t.Fatalf("initial pbs/pbs1 = %v, want 1", got)
	}

	// Clear with empty slice
	pm.UpdateDeadLetterCounts([]DeadLetterTask{})

	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 0 {
		t.Errorf("pve/pve1 should be cleared to 0, got %v", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pbs", "pbs1"); got != 0 {
		t.Errorf("pbs/pbs1 should be cleared to 0, got %v", got)
	}
}

func TestUpdateDeadLetterCounts_SingleTask(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "my-pve-instance"},
	})

	got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "my-pve-instance")
	if got != 1 {
		t.Fatalf("dead_letter_depth{pve,my-pve-instance} = %v, want 1", got)
	}
}

func TestUpdateDeadLetterCounts_AggregatesSameTypeInstance(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "pve1"},
		{Type: "pve", Instance: "pve1"},
		{Type: "pve", Instance: "pve1"},
		{Type: "pbs", Instance: "pbs1"},
		{Type: "pbs", Instance: "pbs1"},
	})

	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 3 {
		t.Errorf("pve/pve1 = %v, want 3", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pbs", "pbs1"); got != 2 {
		t.Errorf("pbs/pbs1 = %v, want 2", got)
	}
}

func TestUpdateDeadLetterCounts_ClearsStaleKeys(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	// First update with pve1 and pbs1
	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "pve1"},
		{Type: "pbs", Instance: "pbs1"},
	})

	// Verify initial values
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 1 {
		t.Fatalf("initial pve/pve1 = %v, want 1", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pbs", "pbs1"); got != 1 {
		t.Fatalf("initial pbs/pbs1 = %v, want 1", got)
	}

	// Second update with only pve1 (pbs1 should be cleared)
	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "pve1"},
		{Type: "pve", Instance: "pve1"},
	})

	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 2 {
		t.Errorf("updated pve/pve1 = %v, want 2", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pbs", "pbs1"); got != 0 {
		t.Errorf("stale pbs/pbs1 should be 0, got %v", got)
	}
}

func TestUpdateDeadLetterCounts_NormalizesEmptyLabels(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	// Empty Type and Instance should normalize to "unknown"
	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "", Instance: ""},
		{Type: "  ", Instance: "  "},
	})

	got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "unknown", "unknown")
	if got != 2 {
		t.Fatalf("empty labels should normalize to unknown, got count %v, want 2", got)
	}
}

func TestUpdateDeadLetterCounts_MultipleInstancesSameType(t *testing.T) {
	t.Parallel()

	pm := newTestPollMetrics(t)

	pm.UpdateDeadLetterCounts([]DeadLetterTask{
		{Type: "pve", Instance: "pve1"},
		{Type: "pve", Instance: "pve2"},
		{Type: "pve", Instance: "pve3"},
	})

	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve1"); got != 1 {
		t.Errorf("pve/pve1 = %v, want 1", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve2"); got != 1 {
		t.Errorf("pve/pve2 = %v, want 1", got)
	}
	if got := getGaugeVecValue(pm.schedulerDeadLetterDepth, "pve", "pve3"); got != 1 {
		t.Errorf("pve/pve3 = %v, want 1", got)
	}
}

func breakerGaugeValue(t *testing.T, reg *prometheus.Registry, name, instanceType, instance string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		if family.GetType() != dto.MetricType_GAUGE {
			t.Fatalf("%s: expected gauge, got %s", name, family.GetType())
		}
		for _, metric := range family.Metric {
			labels := make(map[string]string, len(metric.Label))
			for _, label := range metric.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if len(labels) == 2 && labels["instance_type"] == instanceType && labels["instance"] == instance {
				return metric.GetGauge().GetValue()
			}
		}
	}
	t.Fatalf("%s: no sample for %q/%q", name, instanceType, instance)
	return 0
}

func TestSetBreakerState_ZeroRetryAt(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	pm.SetBreakerState("pve", "pve1", "closed", 0, time.Time{})

	got := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_retry_seconds", "pve", "pve1")
	if got != 0 {
		t.Fatalf("retrySeconds = %v, want 0 for zero retryAt", got)
	}
}

func TestSetBreakerState_FutureRetryAt(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	// Set retryAt 60 seconds in the future
	retryAt := time.Now().Add(60 * time.Second)
	pm.SetBreakerState("pve", "pve1", "open", 3, retryAt)

	got := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_retry_seconds", "pve", "pve1")
	// Allow some tolerance for test execution time
	if got < 55 || got > 65 {
		t.Fatalf("retrySeconds = %v, want ~60 for future retryAt", got)
	}
}

func TestSetBreakerState_PastRetryAtClampsToZero(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	// Set retryAt 60 seconds in the past (already expired)
	retryAt := time.Now().Add(-60 * time.Second)
	pm.SetBreakerState("pve", "pve1", "half_open", 1, retryAt)

	got := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_retry_seconds", "pve", "pve1")
	if got != 0 {
		t.Fatalf("retrySeconds = %v, want 0 for past retryAt", got)
	}
}

func TestSetBreakerState_StateConversion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		state string
		want  float64
	}{
		{"closed", 0},
		{"CLOSED", 0},
		{"Closed", 0},
		{"half_open", 1},
		{"half-open", 1},
		{"HALF_OPEN", 1},
		{"open", 2},
		{"OPEN", 2},
		{"Open", 2},
		{"unknown_state", -1},
		{"", -1},
		{"invalid", -1},
	}

	for _, tc := range cases {
		t.Run(tc.state, func(t *testing.T) {
			reg := prometheus.NewRegistry()
			pm := newPollMetrics(reg)
			pm.SetBreakerState("pve", "pve1", tc.state, 0, time.Time{})

			got := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_state", "pve", "pve1")
			if got != tc.want {
				t.Errorf("breakerState for %q = %v, want %v", tc.state, got, tc.want)
			}
		})
	}
}

func TestSetBreakerState_FailureCount(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	pm.SetBreakerState("pve", "pve1", "open", 7, time.Time{})

	got := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_failure_count", "pve", "pve1")
	if got != 7 {
		t.Fatalf("failureCount = %v, want 7", got)
	}
}

func TestSetBreakerState_EmptyLabelsSanitized(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	pm.SetBreakerState("", "", "open", 5, time.Time{})

	// Empty labels should be normalized to "unknown"
	gotState := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_state", "unknown", "unknown")
	if gotState != 2 {
		t.Errorf("breaker_state{unknown,unknown} = %v, want 2 (open)", gotState)
	}

	gotFailures := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_failure_count", "unknown", "unknown")
	if gotFailures != 5 {
		t.Errorf("breaker_failure_count{unknown,unknown} = %v, want 5", gotFailures)
	}
}

func TestSetBreakerState_WhitespaceOnlyLabelsSanitized(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	pm := newPollMetrics(reg)

	pm.SetBreakerState("  ", "   ", "closed", 0, time.Time{})

	gotState := breakerGaugeValue(t, reg, "pulse_scheduler_breaker_state", "unknown", "unknown")
	if gotState != 0 {
		t.Errorf("breaker_state{unknown,unknown} = %v, want 0 (closed)", gotState)
	}
}

// newFullTestPollMetrics creates a PollMetrics instance with all fields for RecordResult testing.
func newFullTestPollMetrics(t *testing.T) *PollMetrics {
	t.Helper()
	return newPollMetrics(prometheus.NewRegistry())
}

// getCounterVecValue returns the value for specific labels from a CounterVec.
func getCounterVecValue(cv *prometheus.CounterVec, labels ...string) float64 {
	m := &dto.Metric{}
	counter, err := cv.GetMetricWithLabelValues(labels...)
	if err != nil {
		return 0
	}
	if err := counter.Write(m); err != nil {
		return 0
	}
	return m.GetCounter().GetValue()
}

// getHistogramSampleCount returns the sample count for specific labels from a HistogramVec.
func getHistogramSampleCount(hv *prometheus.HistogramVec, labels ...string) uint64 {
	m := &dto.Metric{}
	obs, err := hv.GetMetricWithLabelValues(labels...)
	if err != nil {
		return 0
	}
	if err := obs.(prometheus.Metric).Write(m); err != nil {
		return 0
	}
	return m.GetHistogram().GetSampleCount()
}

// getHistogramSampleSum returns the sample sum for specific labels from a HistogramVec.
func getHistogramSampleSum(hv *prometheus.HistogramVec, labels ...string) float64 {
	m := &dto.Metric{}
	obs, err := hv.GetMetricWithLabelValues(labels...)
	if err != nil {
		return 0
	}
	if err := obs.(prometheus.Metric).Write(m); err != nil {
		return 0
	}
	return m.GetHistogram().GetSampleSum()
}

func TestRecordResult_SuccessUpdatesLastSuccess(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	endTime := time.Now()
	pm.RecordResult(PollResult{
		InstanceType: "pve",
		InstanceName: "my-instance",
		StartTime:    endTime.Add(-500 * time.Millisecond),
		EndTime:      endTime,
		Success:      true,
	})

	// Check success counter incremented
	gotSuccessCount := getCounterVecValue(pm.pollResults, "pve", "my-instance", "success")
	if gotSuccessCount != 1 {
		t.Errorf("poll_total{result=success} = %v, want 1", gotSuccessCount)
	}

	// Check internal lastSuccessByKey is updated
	ts, ok := pm.lastSuccessFor("pve", "my-instance")
	if !ok {
		t.Fatal("lastSuccessFor returned false, expected true")
	}
	if !ts.Equal(endTime) {
		t.Errorf("stored lastSuccess = %v, want %v", ts, endTime)
	}
}

func TestRecordResult_FailureIncrementsErrorCounter(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// Use a MonitorError to test error classification
	monErr := internalerrors.NewMonitorError(
		internalerrors.ErrorTypeConnection,
		"poll_nodes",
		"pve1",
		errors.New("connection refused"),
	)

	pm.RecordResult(PollResult{
		InstanceType: "pve",
		InstanceName: "pve1",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      false,
		Error:        monErr,
	})

	// Check error counter with classified type
	gotErrorCount := getCounterVecValue(pm.pollErrors, "pve", "pve1", "connection")
	if gotErrorCount != 1 {
		t.Errorf("poll_errors_total{error_type=connection} = %v, want 1", gotErrorCount)
	}

	// Check error result counter
	gotErrorResultCount := getCounterVecValue(pm.pollResults, "pve", "pve1", "error")
	if gotErrorResultCount != 1 {
		t.Errorf("poll_total{result=error} = %v, want 1", gotErrorResultCount)
	}
}

func TestRecordResult_FailureWithUnknownErrorType(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// Non-MonitorError should classify as "unknown"
	pm.RecordResult(PollResult{
		InstanceType: "pbs",
		InstanceName: "pbs1",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      false,
		Error:        errors.New("some random error"),
	})

	gotErrorCount := getCounterVecValue(pm.pollErrors, "pbs", "pbs1", "unknown")
	if gotErrorCount != 1 {
		t.Errorf("poll_errors_total{error_type=unknown} = %v, want 1", gotErrorCount)
	}
}

func TestRecordResult_FailureWithNilErrorClassifiesAsNone(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	pm.RecordResult(PollResult{
		InstanceType: "pmg",
		InstanceName: "pmg1",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      false,
		Error:        nil,
	})

	gotErrorCount := getCounterVecValue(pm.pollErrors, "pmg", "pmg1", "none")
	if gotErrorCount != 1 {
		t.Errorf("poll_errors_total{error_type=none} = %v, want 1", gotErrorCount)
	}
}

func TestPBSPollContextErrorsOnPrometheusScrape(t *testing.T) {
	server := newPBSHealthTestServer(t)
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{{Name: "archive", Host: server.server.URL}})
	client, err := pbs.NewClient(pbs.ClientConfig{
		Host: server.server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture-only",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewPedanticRegistry()
	m.pollMetrics = newPollMetrics(reg)

	// This is the real PBS poll's early context check, which returns the raw
	// context error to the result recorder rather than a MonitorError.
	expired, stopDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stopDeadline()
	m.pollPBSInstance(expired, "archive", client)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	m.pollPBSInstance(canceled, "archive", client)

	// Exercise the wrapped context error from the HTTP client as well. Both
	// the version read and its fallback see the deadline before returning.
	server.setMode(pbsHealthTestTimeout)
	timed, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	m.pollPBSInstance(timed, "archive", client)

	// A non-context provider failure keeps its connection classification.
	server.setMode(pbsHealthTestUnavailable)
	m.pollPBSInstance(t.Context(), "archive", client)

	response := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("scrape returned %d: %s", response.Code, response.Body)
	}
	var got []string
	for line := range strings.SplitSeq(response.Body.String(), "\n") {
		if strings.HasPrefix(line, "pulse_monitor_poll_errors_total{") {
			got = append(got, line)
		}
		if strings.HasPrefix(line, "pulse_monitor_poll_last_success_timestamp{") {
			t.Errorf("failed polls published a successful poll timestamp: %s", line)
		}
	}
	want := []string{
		`pulse_monitor_poll_errors_total{error_type="canceled",instance="archive",instance_type="pbs"} 1`,
		`pulse_monitor_poll_errors_total{error_type="connection",instance="archive",instance_type="pbs"} 1`,
		`pulse_monitor_poll_errors_total{error_type="timeout",instance="archive",instance_type="pbs"} 2`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("PBS error samples =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(response.Body.String(), `pulse_monitor_poll_total{instance="archive",instance_type="pbs",result="error"} 4`) {
		t.Fatal("all four results must still count as failed polls")
	}
	t.Logf("PBS /metrics: %q; four failed poll results and no success timestamp", got)
}

func TestNodePollContextErrorsPreserveCause(t *testing.T) {
	pm := newFullTestPollMetrics(t)
	providerFailure := internalerrors.WrapConnectionError("node_status", "pve", errors.New("provider did not answer"))
	for _, tc := range []struct {
		name, category string
		err            error
	}{
		{"deadline", "timeout", errors.Join(providerFailure, context.DeadlineExceeded)},
		{"canceled", "canceled", internalerrors.WrapAPIError("node_status", "pve", fmt.Errorf("read: %w", context.Canceled), 0)},
		{"untyped", "unknown", errors.New("context deadline exceeded")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Now()
			pm.RecordNodeResult(NodePollResult{
				InstanceType: "pve", InstanceName: "fixture", NodeName: tc.name,
				Error: tc.err, StartTime: at, EndTime: at,
			})
			if got := getCounterVecValue(pm.nodePollErrors, "pve", "fixture", tc.name, tc.category); got != 1 {
				t.Errorf("node poll errors labeled %q = %v, want 1", tc.category, got)
			}
		})
	}
}

func TestRecordResult_NegativeDurationClampedToZero(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	endTime := time.Now()
	startTime := endTime.Add(time.Second) // Start AFTER end = negative duration

	pm.RecordResult(PollResult{
		InstanceType: "pve",
		InstanceName: "neg-test",
		StartTime:    startTime,
		EndTime:      endTime,
		Success:      true,
	})

	// Histogram should have recorded 0, not a negative value
	sampleSum := getHistogramSampleSum(pm.pollDuration, "pve", "neg-test")
	if sampleSum != 0 {
		t.Errorf("poll_duration sum = %v, want 0 for negative duration", sampleSum)
	}

	sampleCount := getHistogramSampleCount(pm.pollDuration, "pve", "neg-test")
	if sampleCount != 1 {
		t.Errorf("poll_duration count = %v, want 1", sampleCount)
	}
}

func TestRecordResult_LabelsSanitized(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	pm.RecordResult(PollResult{
		InstanceType: "",   // Should become "unknown"
		InstanceName: "  ", // Should become "unknown"
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      true,
	})

	// Check that metrics were recorded with sanitized labels
	gotSuccessCount := getCounterVecValue(pm.pollResults, "unknown", "unknown", "success")
	if gotSuccessCount != 1 {
		t.Errorf("poll_total{unknown,unknown,success} = %v, want 1", gotSuccessCount)
	}
}

func TestRecordResult_DecrementsPending(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// Set initial pending count
	pm.ResetQueueDepth(5)

	// Record a result - should decrement pending
	pm.RecordResult(PollResult{
		InstanceType: "pve",
		InstanceName: "pve1",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      true,
	})

	// Check pending was decremented
	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 4 {
		t.Errorf("pending = %v, want 4 after decrement from 5", gotPending)
	}

	// Check queueDepth gauge reflects the new value
	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 4 {
		t.Errorf("queueDepth gauge = %v, want 4", gotQueueDepth)
	}
}

func TestRecordResult_DurationObserved(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	endTime := time.Now()
	startTime := endTime.Add(-2 * time.Second)

	pm.RecordResult(PollResult{
		InstanceType: "pbs",
		InstanceName: "duration-test",
		StartTime:    startTime,
		EndTime:      endTime,
		Success:      true,
	})

	sampleSum := getHistogramSampleSum(pm.pollDuration, "pbs", "duration-test")
	if sampleSum < 1.9 || sampleSum > 2.1 {
		t.Errorf("poll_duration sum = %v, want ~2.0 seconds", sampleSum)
	}

	sampleCount := getHistogramSampleCount(pm.pollDuration, "pbs", "duration-test")
	if sampleCount != 1 {
		t.Errorf("poll_duration count = %v, want 1", sampleCount)
	}
}

// newInFlightTestPollMetrics creates a PollMetrics with inflight gauge for testing.
func newInFlightTestPollMetrics(t *testing.T) *PollMetrics {
	t.Helper()

	reg := prometheus.NewRegistry()

	pm := &PollMetrics{
		inflight: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "pulse",
				Subsystem: "monitor",
				Name:      "poll_inflight",
				Help:      "Current number of poll operations executing per instance type.",
			},
			[]string{"instance_type"},
		),
		queueDepth: prometheus.NewGauge(
			prometheus.GaugeOpts{
				Namespace: "pulse",
				Subsystem: "monitor",
				Name:      "poll_queue_depth",
				Help:      "Approximate number of poll tasks waiting.",
			},
		),
	}

	reg.MustRegister(pm.inflight, pm.queueDepth)

	return pm
}

func TestResetQueueDepth_SetsPendingTotal(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	pm.ResetQueueDepth(42)

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 42 {
		t.Errorf("pending = %v, want 42", gotPending)
	}

	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 42 {
		t.Errorf("queueDepth gauge = %v, want 42", gotQueueDepth)
	}
}

func TestResetQueueDepth_NegativeClampsToZero(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// First set to positive value
	pm.ResetQueueDepth(10)

	// Then set to negative - should clamp to 0
	pm.ResetQueueDepth(-5)

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 0 {
		t.Errorf("pending = %v, want 0 for negative input", gotPending)
	}

	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 0 {
		t.Errorf("queueDepth gauge = %v, want 0 for negative input", gotQueueDepth)
	}
}

func TestResetQueueDepth_ZeroWorksCorrectly(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// First set to positive value
	pm.ResetQueueDepth(10)

	// Then reset to zero
	pm.ResetQueueDepth(0)

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 0 {
		t.Errorf("pending = %v, want 0", gotPending)
	}

	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 0 {
		t.Errorf("queueDepth gauge = %v, want 0", gotQueueDepth)
	}
}

func TestIncInFlight_IncrementsGauge(t *testing.T) {
	t.Parallel()

	pm := newInFlightTestPollMetrics(t)

	pm.IncInFlight("pve")
	pm.IncInFlight("pve")
	pm.IncInFlight("pbs")

	gotPve := getGaugeVecValue(pm.inflight, "pve")
	if gotPve != 2 {
		t.Errorf("inflight{pve} = %v, want 2", gotPve)
	}

	gotPbs := getGaugeVecValue(pm.inflight, "pbs")
	if gotPbs != 1 {
		t.Errorf("inflight{pbs} = %v, want 1", gotPbs)
	}
}

func TestDecInFlight_DecrementsGauge(t *testing.T) {
	t.Parallel()

	pm := newInFlightTestPollMetrics(t)

	// First increment a few times
	pm.IncInFlight("pve")
	pm.IncInFlight("pve")
	pm.IncInFlight("pve")

	// Then decrement
	pm.DecInFlight("pve")

	got := getGaugeVecValue(pm.inflight, "pve")
	if got != 2 {
		t.Errorf("inflight{pve} = %v, want 2 after inc(3) dec(1)", got)
	}

	// Decrement again
	pm.DecInFlight("pve")
	pm.DecInFlight("pve")

	got = getGaugeVecValue(pm.inflight, "pve")
	if got != 0 {
		t.Errorf("inflight{pve} = %v, want 0 after full decrement", got)
	}
}

func TestDecrementPending_DecrementsWhenPositive(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// Set initial pending count
	pm.ResetQueueDepth(5)

	pm.decrementPending()

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 4 {
		t.Errorf("pending = %v, want 4 after decrement from 5", gotPending)
	}
}

func TestDecrementPending_DoesNotGoBelowZero(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	// Start at 0 (default)
	pm.decrementPending()

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 0 {
		t.Errorf("pending = %v, want 0 (should not go negative)", gotPending)
	}

	// Also verify the gauge is 0
	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 0 {
		t.Errorf("queueDepth gauge = %v, want 0", gotQueueDepth)
	}
}

func TestDecrementPending_UpdatesQueueDepthGauge(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	pm.ResetQueueDepth(10)
	pm.decrementPending()

	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 9 {
		t.Errorf("queueDepth gauge = %v, want 9", gotQueueDepth)
	}
}

func TestDecrementPending_MultipleDecrements(t *testing.T) {
	t.Parallel()

	pm := newFullTestPollMetrics(t)

	pm.ResetQueueDepth(5)

	// Decrement 5 times
	for i := 0; i < 5; i++ {
		pm.decrementPending()
	}

	pm.mu.RLock()
	gotPending := pm.pending
	pm.mu.RUnlock()

	if gotPending != 0 {
		t.Errorf("pending = %v, want 0 after 5 decrements from 5", gotPending)
	}

	gotQueueDepth := getGaugeValue(pm.queueDepth)
	if gotQueueDepth != 0 {
		t.Errorf("queueDepth gauge = %v, want 0", gotQueueDepth)
	}

	// Decrement one more time - should stay at 0
	pm.decrementPending()

	pm.mu.RLock()
	gotPending = pm.pending
	pm.mu.RUnlock()

	if gotPending != 0 {
		t.Errorf("pending = %v, want 0 after extra decrement", gotPending)
	}
}

// newNodeTestPollMetrics creates a PollMetrics instance with node-level metrics for testing.
func newNodeTestPollMetrics(t *testing.T) *PollMetrics {
	t.Helper()
	return newPollMetrics(prometheus.NewRegistry())
}

func TestRecordNodeResult_SuccessUpdatesMetrics(t *testing.T) {
	t.Parallel()

	pm := newNodeTestPollMetrics(t)

	endTime := time.Now()
	pm.RecordNodeResult(NodePollResult{
		InstanceType: "pve",
		InstanceName: "my-pve",
		NodeName:     "node1",
		StartTime:    endTime.Add(-500 * time.Millisecond),
		EndTime:      endTime,
		Success:      true,
	})

	// Check success counter incremented
	gotSuccessCount := getCounterVecValue(pm.nodePollResults, "pve", "my-pve", "node1", "success")
	if gotSuccessCount != 1 {
		t.Errorf("node_poll_total{result=success} = %v, want 1", gotSuccessCount)
	}

	// Check internal nodeLastSuccessByKey is updated
	ts, ok := pm.lastNodeSuccessFor("pve", "my-pve", "node1")
	if !ok {
		t.Fatal("lastNodeSuccessFor returned false, expected true")
	}
	if !ts.Equal(endTime) {
		t.Errorf("stored nodeLastSuccess = %v, want %v", ts, endTime)
	}
}

func TestRecordNodeResult_FailureIncrementsErrorCounter(t *testing.T) {
	t.Parallel()

	pm := newNodeTestPollMetrics(t)

	monErr := internalerrors.NewMonitorError(
		internalerrors.ErrorTypeTimeout,
		"poll_node",
		"pve1",
		errors.New("timeout"),
	)

	pm.RecordNodeResult(NodePollResult{
		InstanceType: "pve",
		InstanceName: "pve1",
		NodeName:     "node2",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      false,
		Error:        monErr,
	})

	// Check error counter with classified type
	gotErrorCount := getCounterVecValue(pm.nodePollErrors, "pve", "pve1", "node2", "timeout")
	if gotErrorCount != 1 {
		t.Errorf("node_poll_errors_total{error_type=timeout} = %v, want 1", gotErrorCount)
	}

	// Check error result counter
	gotErrorResultCount := getCounterVecValue(pm.nodePollResults, "pve", "pve1", "node2", "error")
	if gotErrorResultCount != 1 {
		t.Errorf("node_poll_total{result=error} = %v, want 1", gotErrorResultCount)
	}
}

func TestRecordNodeResult_NegativeDurationClampedToZero(t *testing.T) {
	t.Parallel()

	pm := newNodeTestPollMetrics(t)

	endTime := time.Now()
	startTime := endTime.Add(time.Second) // Start AFTER end = negative duration

	pm.RecordNodeResult(NodePollResult{
		InstanceType: "pve",
		InstanceName: "neg-test",
		NodeName:     "node1",
		StartTime:    startTime,
		EndTime:      endTime,
		Success:      true,
	})

	sampleSum := getHistogramSampleSum(pm.nodePollDuration, "pve", "neg-test", "node1")
	if sampleSum != 0 {
		t.Errorf("node_poll_duration sum = %v, want 0 for negative duration", sampleSum)
	}
}

func TestRecordNodeResult_EmptyNodeNameNormalized(t *testing.T) {
	t.Parallel()

	pm := newNodeTestPollMetrics(t)

	pm.RecordNodeResult(NodePollResult{
		InstanceType: "pve",
		InstanceName: "pve1",
		NodeName:     "",
		StartTime:    time.Now().Add(-time.Second),
		EndTime:      time.Now(),
		Success:      true,
	})

	// Empty node name should normalize to "unknown-node"
	gotSuccessCount := getCounterVecValue(pm.nodePollResults, "pve", "pve1", "unknown-node", "success")
	if gotSuccessCount != 1 {
		t.Errorf("node_poll_total{node=unknown-node,result=success} = %v, want 1", gotSuccessCount)
	}
}

// newQueueWaitTestPollMetrics creates a PollMetrics instance for RecordQueueWait testing.
func newQueueWaitTestPollMetrics(t *testing.T) *PollMetrics {
	t.Helper()

	reg := prometheus.NewRegistry()

	pm := &PollMetrics{
		schedulerQueueWait: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "pulse",
				Subsystem: "scheduler",
				Name:      "queue_wait_seconds",
				Help:      "Observed wait time between task readiness and execution.",
				Buckets:   []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
			},
			[]string{"instance_type"},
		),
	}

	reg.MustRegister(pm.schedulerQueueWait)

	return pm
}

func TestRecordQueueWait_RecordsWaitTime(t *testing.T) {
	t.Parallel()

	pm := newQueueWaitTestPollMetrics(t)

	pm.RecordQueueWait("pve", 2*time.Second)

	sampleCount := getHistogramSampleCount(pm.schedulerQueueWait, "pve")
	if sampleCount != 1 {
		t.Errorf("queue_wait count = %v, want 1", sampleCount)
	}

	sampleSum := getHistogramSampleSum(pm.schedulerQueueWait, "pve")
	if sampleSum < 1.9 || sampleSum > 2.1 {
		t.Errorf("queue_wait sum = %v, want ~2.0 seconds", sampleSum)
	}
}

func TestRecordQueueWait_NegativeWaitClampedToZero(t *testing.T) {
	t.Parallel()

	pm := newQueueWaitTestPollMetrics(t)

	pm.RecordQueueWait("pve", -5*time.Second)

	sampleSum := getHistogramSampleSum(pm.schedulerQueueWait, "pve")
	if sampleSum != 0 {
		t.Errorf("queue_wait sum = %v, want 0 for negative wait", sampleSum)
	}
}

func TestRecordQueueWait_EmptyTypeNormalized(t *testing.T) {
	t.Parallel()

	pm := newQueueWaitTestPollMetrics(t)

	pm.RecordQueueWait("", time.Second)

	// Empty label should normalize to "unknown"
	sampleCount := getHistogramSampleCount(pm.schedulerQueueWait, "unknown")
	if sampleCount != 1 {
		t.Errorf("queue_wait{unknown} count = %v, want 1", sampleCount)
	}
}

func TestSetQueueDepth_SetsGauge(t *testing.T) {
	t.Parallel()

	pm := newInFlightTestPollMetrics(t)

	pm.SetQueueDepth(42)

	got := getGaugeValue(pm.queueDepth)
	if got != 42 {
		t.Errorf("queueDepth = %v, want 42", got)
	}
}

func TestSetQueueDepth_NegativeClampedToZero(t *testing.T) {
	t.Parallel()

	pm := newInFlightTestPollMetrics(t)

	pm.SetQueueDepth(-10)

	got := getGaugeValue(pm.queueDepth)
	if got != 0 {
		t.Errorf("queueDepth = %v, want 0 for negative input", got)
	}
}

func TestSetQueueDepth_ZeroWorks(t *testing.T) {
	t.Parallel()

	pm := newInFlightTestPollMetrics(t)

	// First set to positive
	pm.SetQueueDepth(10)

	// Then set to zero
	pm.SetQueueDepth(0)

	got := getGaugeValue(pm.queueDepth)
	if got != 0 {
		t.Errorf("queueDepth = %v, want 0", got)
	}
}

func assertClaimedPollOverdue(t *testing.T, gatherer prometheus.Gatherer, waiting, running float64) {
	t.Helper()
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "pulse_scheduler_claimed_poll_overdue_seconds" {
			continue
		}
		want := map[string]float64{"waiting_for_slot": waiting, "running": running}
		for _, metric := range family.GetMetric() {
			labels := metric.GetLabel()
			if len(labels) != 1 || labels[0].GetName() != "stage" {
				t.Fatalf("only the bounded stage label is permitted: %v", labels)
			}
			stage := labels[0].GetValue()
			value, ok := want[stage]
			if !ok || metric.GetGauge() == nil || metric.GetGauge().GetValue() != value {
				t.Fatalf("stage %q: got %v, wanted %g (expected stage=%v)", stage, metric.GetGauge(), value, ok)
			}
			delete(want, stage)
		}
		if len(want) != 0 {
			t.Fatalf("missing stages: %v", want)
		}
		return
	}
	t.Fatal("no claimed poll overdue metric exposed")
}

func TestClaimedPollOverdueMetricKeepsTheOldestOutstandingWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewRegistry()
		progress := newPollMetrics(reg).workProgress
		now := time.Now()
		oldest := progress.begin(InstanceTypePVE, pollWorkRunning, now.Add(-30*time.Second))
		newer := progress.begin(InstanceTypePVE, pollWorkRunning, now.Add(-10*time.Second))
		future := progress.begin(InstanceTypePVE, pollWorkWaitingForSlot, now.Add(time.Minute))
		assertClaimedPollOverdue(t, reg, 0, 30)
		progress.finish(oldest)
		assertClaimedPollOverdue(t, reg, 0, 10)
		progress.finish(newer)
		assertClaimedPollOverdue(t, reg, 0, 0)
		progress.finish(future)
	})
}
func TestSchedulerQueueScrapeWhileWorkerWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reg := prometheus.NewRegistry()
		m := &Monitor{taskQueue: NewTaskQueue(), deadLetterQueue: NewTaskQueue(), pollMetrics: newPollMetrics(reg)}
		defer m.trackSchedulerQueues(ctx)()
		limiter := newPollTaskWorkerLimiter(1)
		if !limiter.acquire(ctx) {
			t.Fatal("could not reserve the only worker slot")
		}
		defer limiter.release()

		now := time.Now()
		held := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "held", NextRun: now}
		next := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "next", NextRun: now.Add(20 * time.Second)}
		m.taskQueue.Upsert(held)
		m.taskQueue.Upsert(next)
		m.deadLetterQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePMG, InstanceName: "parked", NextRun: now})
		// Keep the worker slot occupied until the dispatcher exits. The
		// PVE claim is waiting for that slot and no provider can run.
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			m.dispatchTaskWorkers(ctx, limiter)
		}()
		synctest.Wait()
		if depth := m.taskQueue.Size(); depth != 1 {
			t.Fatalf("fixture must have one claimed poll and one queued poll; queued = %d", depth)
		}
		// Seed the pre-change exporter once so it has the same initial view.
		// Neither the poll planner nor a completion refreshes it after this.
		m.updateQueueDepthMetric()

		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		scrape := func(phase string, want ...string) {
			t.Helper()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if response.Code != http.StatusOK {
				t.Fatalf("%s: HTTP %d", phase, response.Code)
			}
			body := response.Body.String()
			for line := range strings.SplitSeq(body, "\n") {
				if strings.HasPrefix(line, "pulse_monitor_poll_queue_depth ") ||
					strings.HasPrefix(line, "pulse_scheduler_queue_due_soon ") ||
					strings.HasPrefix(line, "pulse_scheduler_queue_depth{") {
					t.Logf("%s at %s: %s", phase, time.Since(now), line)
				}
			}
			for _, sample := range want {
				if !strings.Contains(body, "\n"+sample+"\n") {
					t.Errorf("%s: missing %s", phase, sample)
				}
			}
			if strings.Contains(body, `pulse_scheduler_queue_depth{instance_type="pve"} 1`) ||
				strings.Contains(body, `pulse_scheduler_queue_depth{instance_type="pmg"} 1`) {
				t.Errorf("%s: claimed or dead-letter task counted in active queue", phase)
			}
		}
		const onePBS = `pulse_scheduler_queue_depth{instance_type="pbs"} 1`
		const depthOne = "pulse_monitor_poll_queue_depth 1"
		const dueNone = "pulse_scheduler_queue_due_soon 0"
		const dueOne = "pulse_scheduler_queue_due_soon 1"
		scrape("20s from deadline", dueNone, depthOne, onePBS)
		// Some providers record results outside the scheduler. Their
		// independent progress cannot change the scheduled queue's depth.
		m.pollMetrics.RecordResult(PollResult{InstanceType: "truenas", InstanceName: "peer", Success: true, StartTime: now, EndTime: now})
		time.Sleep(8*time.Second - time.Nanosecond)
		scrape("just outside 12s window", dueNone, depthOne, onePBS)
		time.Sleep(time.Nanosecond)
		scrape("at 12s window boundary", dueOne, depthOne, onePBS)
		time.Sleep(13 * time.Second)
		scrape("overdue while worker still waits", dueOne, depthOne, onePBS)

		cancel()
		<-exited
		for _, want := range []ScheduledTask{held, next} {
			if queued, ok := m.taskQueue.Get(want.InstanceType, want.InstanceName); !ok || queued != want {
				t.Fatalf("stopped queue lost %s poll: %+v (queued=%v)", want.InstanceType, queued, ok)
			}
		}
		// Both tasks remain queued locally, but the stopped worker no
		// longer contributes either task to the process-wide scrape.
		scrape("dispatcher stopped", dueNone, "pulse_monitor_poll_queue_depth 0", `pulse_scheduler_queue_depth{instance_type="pbs"} 0`)
	})
}
