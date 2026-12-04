package hostagent

import (
	"context"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Package-manager inspection (the fixed APT upgrade simulation and the package
// cache scan) shares one host lease and may legitimately take most of its
// 20-second budget on a slow, busy or memory-constrained host. Report assembly
// used to wait for it inline, so a slow simulation delayed the first report
// after every start, and one report every cache period, by up to 20 seconds.
//
// The report path now starts at most one refresh per inspection in the
// background and carries the latest completed observation. It waits only a
// short bounded time, so a host whose inspection answers promptly still sends a
// current observation in its first report. Until an inspection has completed
// once, the report omits that status, which Pulse treats as unknown rather than
// as "no updates". The inspection itself, its 20-second maximum, its lease and
// its error observations are unchanged.
const (
	reportInspectionTimeout = 20 * time.Second
	reportInspectionWait    = 2 * time.Second
)

type reportInspection[T any] struct {
	mu       sync.Mutex
	latest   T
	observed bool
	running  chan struct{}
}

// begin starts a background refresh unless one is already running and returns
// a channel that is closed when the current refresh completes. The refresh is
// bounded by reportInspectionTimeout and stops with the agent's context.
func (r *reportInspection[T]) begin(ctx context.Context, refresh func(context.Context) T) <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running != nil {
		return r.running
	}
	done := make(chan struct{})
	r.running = done
	go func() {
		refreshCtx, cancel := context.WithTimeout(ctx, reportInspectionTimeout)
		value := refresh(refreshCtx)
		cancel()
		r.mu.Lock()
		r.latest = value
		r.observed = true
		r.running = nil
		r.mu.Unlock()
		close(done)
	}()
	return done
}

// current returns the latest completed observation, if any.
func (r *reportInspection[T]) current() (T, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.latest, r.observed
}

// waitForReportInspection waits until done closes, the deadline passes or ctx
// ends, whichever comes first.
func waitForReportInspection(ctx context.Context, deadline time.Time, done <-chan struct{}) {
	if done == nil {
		return
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		select {
		case <-done:
		default:
		}
		return
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// reportInspectionBudget is how long one report may wait for package-manager
// inspection. A one-shot run has no later report to carry the result, so it
// waits for the bounded inspection to finish.
func (a *Agent) reportInspectionBudget() time.Duration {
	if a.cfg.RunOnce {
		return reportInspectionTimeout + time.Second
	}
	if a.reportInspectionWait > 0 {
		return a.reportInspectionWait
	}
	return reportInspectionWait
}

func (a *Agent) beginPackageUpdateInspection(ctx context.Context) <-chan struct{} {
	if a == nil || a.packageUpdates == nil {
		return nil
	}
	reporter := a.packageUpdates
	return a.packageUpdateReport.begin(ctx, func(refreshCtx context.Context) agentexec.HostPackageUpdateSnapshot {
		return reporter.Snapshot(refreshCtx, false)
	})
}

func (a *Agent) beginStorageCleanupInspection(ctx context.Context) <-chan struct{} {
	if a == nil || a.storageCleanup == nil {
		return nil
	}
	manager := a.storageCleanup
	return a.storageCleanupReport.begin(ctx, func(refreshCtx context.Context) agentexec.HostStorageCleanupSnapshot {
		return manager.Snapshot(refreshCtx, false)
	})
}

func (a *Agent) reportedPackageUpdateStatus() *agentshost.PackageUpdateStatus {
	if a == nil || a.packageUpdates == nil {
		return nil
	}
	snapshot, ok := a.packageUpdateReport.current()
	if !ok {
		return nil
	}
	return packageUpdateStatusFromSnapshot(snapshot)
}

func (a *Agent) reportedStorageCleanupStatus() *agentshost.StorageCleanupStatus {
	if a == nil || a.storageCleanup == nil {
		return nil
	}
	snapshot, ok := a.storageCleanupReport.current()
	if !ok {
		return nil
	}
	return storageCleanupStatusFromSnapshot(snapshot)
}
