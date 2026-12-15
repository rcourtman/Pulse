package monitoring

import (
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/lockreentry"
)

// Go mutexes are not reentrant, and a nested RLock only deadlocks once a
// writer queues between the two reads. That is how #5089 stopped Proxmox
// polling for ten hours while /api/health stayed green: a connection-status
// reader held Monitor.mu.RLock and called a helper that took it again. The
// point tests added with that fix cover one call site. This guard covers every
// mutex field declared in this package, so a new path that re-acquires a held
// lock fails here rather than as a stalled scheduler in production.
//
// The check is static and conservative; see package lockreentry for what it
// follows. If it reports a path, either release the lock before the call or
// call a lock-free variant that documents the caller holds the lock.
func TestMonitoringMutexesAreNotReacquiredWhileHeld(t *testing.T) {
	pkg, err := lockreentry.Load(".")
	if err != nil {
		t.Fatal(err)
	}
	guards := pkg.Guards()
	// Floors keep the guard from passing vacuously if discovery or call
	// tracking regresses. They are well below the counts at the time of
	// writing (over 100 guards; Monitor.mu: 207 lock sites, 427 acquiring
	// functions).
	if len(guards) < 50 {
		t.Fatalf("found %d mutex fields, expected the package's monitor, poller and tracker locks", len(guards))
	}
	sawMonitorMu := false
	acquiring := 0
	for _, guard := range guards {
		res, err := pkg.Analyze(guard)
		if err != nil {
			t.Fatalf("%s.%s: %v", guard.Type, guard.Field, err)
		}
		acquiring += res.Acquiring
		if guard == (lockreentry.Guard{Type: "Monitor", Field: "mu"}) {
			sawMonitorMu = true
			if res.LockSites < 100 || res.Acquiring < 200 {
				t.Errorf("Monitor.mu: %d lock sites and %d acquiring functions; the analysis is no longer seeing Monitor's locking", res.LockSites, res.Acquiring)
			}
		}
		if len(res.Violations) == 0 {
			continue
		}
		lines := make([]string, len(res.Violations))
		for i, v := range res.Violations {
			lines[i] = "  " + v.String()
		}
		t.Errorf("%s.%s is acquired again while held:\n%s", guard.Type, guard.Field, strings.Join(lines, "\n"))
	}
	if !sawMonitorMu {
		t.Fatal("Monitor.mu was not discovered")
	}
	t.Logf("checked %d mutex fields, %d acquiring functions in total", len(guards), acquiring)
}
