package hostagent

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	"github.com/rs/zerolog"
	gohost "github.com/shirou/gopsutil/v4/host"
)

// gatedPackageReporter blocks each Snapshot until the test releases it, the
// way a slow APT upgrade simulation holds report assembly.
type gatedPackageReporter struct {
	calls    atomic.Int32
	started  chan struct{}
	release  chan struct{}
	mu       sync.Mutex
	pending  int
	sawCtxOK bool
}

func newGatedPackageReporter() *gatedPackageReporter {
	return &gatedPackageReporter{started: make(chan struct{}, 8), release: make(chan struct{})}
}

func (r *gatedPackageReporter) Snapshot(ctx context.Context, force bool) agentexec.HostPackageUpdateSnapshot {
	call := r.calls.Add(1)
	_, hasDeadline := ctx.Deadline()
	r.mu.Lock()
	r.sawCtxOK = hasDeadline && !force
	r.mu.Unlock()
	r.started <- struct{}{}
	select {
	case <-r.release:
	case <-ctx.Done():
		return agentexec.HostPackageUpdateSnapshot{Error: "package update inspection canceled"}
	}
	return agentexec.HostPackageUpdateSnapshot{
		Supported:    true,
		Manager:      "apt",
		PendingCount: int(call),
		CheckedAt:    time.Date(2026, time.December, 3, 23, 0, int(call), 0, time.UTC),
		Packages: []agentexec.HostPackageUpdate{{
			Name:             "openssl",
			InstalledVersion: "3.0.1",
			AvailableVersion: "3.0.2",
		}},
	}
}

func (r *gatedPackageReporter) finishOne() { r.release <- struct{}{} }

// awaitStart waits for the next inspection to begin. A report starts it in the
// background and may be built before it has run at all.
func (r *gatedPackageReporter) awaitStart(t *testing.T) {
	t.Helper()
	select {
	case <-r.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the report did not start a package inspection")
	}
}

type instantPackageReporter struct{ calls atomic.Int32 }

func (r *instantPackageReporter) Snapshot(context.Context, bool) agentexec.HostPackageUpdateSnapshot {
	r.calls.Add(1)
	return agentexec.HostPackageUpdateSnapshot{Supported: true, Manager: "apt", PendingCount: 3, CheckedAt: time.Now()}
}

func newReportInspectionTestAgent(t *testing.T, reporter packageUpdateReporter, wait time.Duration) *Agent {
	t.Helper()
	mc := &mockCollector{
		hostInfoFn: func(context.Context) (*gohost.InfoStat, error) {
			return &gohost.InfoStat{Hostname: "slow-apt-host", HostID: "machine-id-slow", Platform: "linux", KernelArch: runtime.GOARCH}, nil
		},
		hostUptimeFn: func(context.Context) (uint64, error) { return 60, nil },
		metricsFn: func(context.Context, []string) (hostmetrics.Snapshot, error) {
			return hostmetrics.Snapshot{}, nil
		},
	}
	agent, err := New(Config{
		APIToken:  "token",
		AgentID:   "agent-slow-apt",
		StateDir:  t.TempDir(),
		AgentType: "unified",
		LogLevel:  zerolog.InfoLevel,
		Collector: mc,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	agent.packageUpdates = reporter
	agent.storageCleanup = newStorageCleanupManager("windows", newPackageManagerLease())
	agent.reportInspectionWait = wait
	return agent
}

func TestBuildReportDoesNotWaitForSlowPackageInspection(t *testing.T) {
	t.Parallel()
	reporter := newGatedPackageReporter()
	agent := newReportInspectionTestAgent(t, reporter, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Finish one cleanup inspection first, so the report has a completed one to
	// carry however slowly the machine runs the next.
	<-agent.beginStorageCleanupInspection(ctx)

	started := time.Now()
	first, err := agent.buildReport(ctx)
	if err != nil {
		t.Fatalf("first buildReport: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("first report waited %s for a blocked package inspection", elapsed)
	}
	if first.Host.PackageUpdates != nil {
		t.Fatalf("first report package status = %+v, want omitted (unknown) until inspection completes", first.Host.PackageUpdates)
	}
	if first.Host.StorageCleanup == nil {
		t.Fatal("completed storage cleanup inspection was not carried in the first report")
	}
	reporter.awaitStart(t)

	// A second report while the first inspection is still running must not
	// start another one or wait on it.
	if _, err := agent.buildReport(ctx); err != nil {
		t.Fatalf("second buildReport: %v", err)
	}
	if got := reporter.calls.Load(); got != 1 {
		t.Fatalf("package inspections started while one was running = %d, want 1", got)
	}

	reporter.finishOne()
	waitForInspectionIdle(t, &agent.packageUpdateReport)

	reporter.mu.Lock()
	sawBoundedCtx := reporter.sawCtxOK
	reporter.mu.Unlock()
	if !sawBoundedCtx {
		t.Fatal("background inspection did not run on a bounded, non-forced context")
	}

	// The next report starts a refresh (the manager's own cache decides
	// whether APT actually runs) and carries the completed observation even
	// though the new refresh is still blocked.
	third, err := agent.buildReport(ctx)
	if err != nil {
		t.Fatalf("third buildReport: %v", err)
	}
	status := third.Host.PackageUpdates
	if status == nil || !status.Supported || status.Manager != "apt" || status.PendingCount != 1 {
		t.Fatalf("third report package status = %+v, want the completed observation", status)
	}
	if len(status.Packages) != 1 || status.Packages[0].Name != "openssl" || status.Packages[0].AvailableVersion != "3.0.2" {
		t.Fatalf("third report packages = %+v", status.Packages)
	}
	reporter.awaitStart(t)
	if got := reporter.calls.Load(); got != 2 {
		t.Fatalf("package inspections after completion = %d, want 2", got)
	}

	cancel()
	waitForInspectionIdle(t, &agent.packageUpdateReport)
}

func TestBuildReportIncludesPromptPackageInspection(t *testing.T) {
	t.Parallel()
	reporter := &instantPackageReporter{}
	agent := newReportInspectionTestAgent(t, reporter, 5*time.Second)

	report, err := agent.buildReport(context.Background())
	if err != nil {
		t.Fatalf("buildReport: %v", err)
	}
	status := report.Host.PackageUpdates
	if status == nil || !status.Supported || status.PendingCount != 3 {
		t.Fatalf("first report package status = %+v, want the prompt observation", status)
	}
	if report.Host.StorageCleanup == nil {
		t.Fatal("first report storage cleanup status missing")
	}
}

func TestReportInspectionWaitEndsWithContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	never := make(chan struct{})
	done := make(chan struct{})
	go func() {
		waitForReportInspection(ctx, time.Now().Add(time.Hour), never)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("inspection wait did not end when the report context ended")
	}

	// A passed deadline still observes an already-finished inspection.
	finished := make(chan struct{})
	close(finished)
	waitForReportInspection(context.Background(), time.Now().Add(-time.Second), finished)
	waitForReportInspection(context.Background(), time.Now().Add(time.Hour), nil)
}

func TestReportInspectionRefreshIsBoundedAndCanceledWithAgent(t *testing.T) {
	t.Parallel()
	var inspection reportInspection[int]
	ctx, cancel := context.WithCancel(context.Background())
	var deadline time.Duration
	done := inspection.begin(ctx, func(refreshCtx context.Context) int {
		if d, ok := refreshCtx.Deadline(); ok {
			deadline = time.Until(d)
		}
		<-refreshCtx.Done()
		return 7
	})
	if again := inspection.begin(ctx, func(context.Context) int { return -1 }); again != done {
		t.Fatal("second begin while running did not join the running refresh")
	}
	if _, ok := inspection.current(); ok {
		t.Fatal("observation reported before any refresh completed")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not end with the agent context")
	}
	if deadline <= 0 || deadline > reportInspectionTimeout {
		t.Fatalf("refresh deadline = %s, want within the %s inspection maximum", deadline, reportInspectionTimeout)
	}
	if value, ok := inspection.current(); !ok || value != 7 {
		t.Fatalf("current = (%d, %v), want (7, true)", value, ok)
	}
}

func TestReportInspectionBudgetWaitsFullyForRunOnce(t *testing.T) {
	t.Parallel()
	agent := &Agent{}
	if got := agent.reportInspectionBudget(); got != reportInspectionWait {
		t.Fatalf("default budget = %s, want %s", got, reportInspectionWait)
	}
	agent.cfg.RunOnce = true
	if got := agent.reportInspectionBudget(); got <= reportInspectionTimeout {
		t.Fatalf("run-once budget = %s, want longer than the %s inspection maximum", got, reportInspectionTimeout)
	}
	var nilAgent *Agent
	if nilAgent.reportedPackageUpdateStatus() != nil || nilAgent.reportedStorageCleanupStatus() != nil {
		t.Fatal("nil agent reported package-manager status")
	}
	if nilAgent.beginPackageUpdateInspection(context.Background()) != nil || nilAgent.beginStorageCleanupInspection(context.Background()) != nil {
		t.Fatal("nil agent started package-manager inspection")
	}
}

func waitForInspectionIdle[T any](t *testing.T, inspection *reportInspection[T]) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		inspection.mu.Lock()
		running := inspection.running
		inspection.mu.Unlock()
		if running == nil {
			return
		}
		select {
		case <-running:
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("background inspection did not finish")
}
