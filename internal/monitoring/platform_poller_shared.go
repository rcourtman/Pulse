package monitoring

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"golang.org/x/sync/errgroup"
)

// platformPollConcurrency bounds how many connections of one platform poll at
// the same time.
const platformPollConcurrency = 4

// pollConnectionsTogether polls the connections side by side and returns when
// all have finished. Cancelling starts no further ones.
func pollConnectionsTogether[T any](ctx context.Context, connections []T, poll func(T)) {
	var group errgroup.Group
	group.SetLimit(platformPollConcurrency)
	for _, connection := range connections {
		if errors.Is(ctx.Err(), context.Canceled) {
			break
		}
		group.Go(func() error {
			if !errors.Is(ctx.Err(), context.Canceled) {
				poll(connection)
			}
			return nil
		})
	}
	_ = group.Wait()
}

// failingConnectionsLast lets connections that answered last time go first, so
// more dead ones than may poll at once cannot hold them up.
func failingConnectionsLast[T any](connections []T, failing func(T) bool) {
	slices.SortStableFunc(connections, func(a, b T) int {
		switch aFails, bFails := failing(a), failing(b); {
		case aFails == bFails:
			return 0
		case bFails:
			return -1
		default:
			return 1
		}
	})
}

// startPollerLoop runs the scheduling scaffold shared by the periodic
// platform pollers (TrueNAS, VMware): guard against double-start under mu,
// then sync + poll immediately and again on every nextWaitDuration tick, or as
// soon as wake delivers, until the context is cancelled. cancelSlot and stoppedSlot point at the poller's
// lifecycle fields so Stop keeps working against the same state.
func startPollerLoop(
	ctx context.Context,
	mu *sync.Mutex,
	cancelSlot *context.CancelFunc,
	stoppedSlot *chan struct{},
	syncConnections func(),
	pollAll func(context.Context),
	nextWaitDuration func(time.Time) time.Duration,
	wake <-chan struct{},
) {
	if ctx == nil {
		ctx = context.Background()
	}

	mu.Lock()
	if *cancelSlot != nil {
		mu.Unlock()
		return
	}

	runCtx, cancel := context.WithCancel(ctx)
	*cancelSlot = cancel
	*stoppedSlot = make(chan struct{})
	stopped := *stoppedSlot
	mu.Unlock()

	go func() {
		defer close(stopped)
		defer func() {
			mu.Lock()
			if *stoppedSlot == stopped {
				*cancelSlot = nil
			}
			mu.Unlock()
		}()

		// Connection sync reads saved configuration and can create/retire
		// providers. Do not begin it for an already retired lifetime.
		if runCtx.Err() != nil {
			return
		}
		syncConnections()
		if runCtx.Err() != nil {
			return
		}
		pollAll(runCtx)
		for runCtx.Err() == nil {
			wait := nextWaitDuration(time.Now())
			if runCtx.Err() != nil {
				return
			}
			timer := time.NewTimer(wait)
			select {
			case <-runCtx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return
			case <-wake:
				timer.Stop()
			case <-timer.C:
			}
			// Both the timer and cancellation can be ready. Cancellation
			// wins before starting another configuration read.
			if runCtx.Err() != nil {
				return
			}
			syncConnections()
			if runCtx.Err() != nil {
				return
			}
			pollAll(runCtx)
		}
	}()
}

// refusedLoginRetryDelay is how long a connection at least waits before its
// next login after this many refused ones. The first ones are tried at the
// usual pace, because a server that is starting up can refuse for a moment.
// After that a lockout policy may count each one.
func refusedLoginRetryDelay(refusals int) time.Duration {
	if refusals < 3 {
		return 0
	}
	return min(time.Minute<<min(refusals-3, 10), maxRefusedRetryDelay)
}

// wakePoller makes a sleeping poller loop run now, or once more after the pass
// it is in.
func wakePoller(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

func connectionIDSet[T any](configs map[string]T) map[string]struct{} {
	ids := make(map[string]struct{}, len(configs))
	for id := range configs {
		ids[id] = struct{}{}
	}
	return ids
}

// loadActiveInstanceConfigs resolves the active platform connection configs
// for an org: prefer the poller's cached map, otherwise load from per-org
// persistence and keep enabled instances keyed by trimmed connection ID with
// defaults applied. The boolean distinguishes a known roster (including a
// successful empty read) from a roster we could not read.
func loadActiveInstanceConfigs[T any](
	cached map[string]T,
	multiTenant *config.MultiTenantPersistence,
	orgID string,
	load func(*config.ConfigPersistence) ([]T, error),
	applyDefaults func(*T),
	enabled func(T) bool,
	connID func(T) string,
) (map[string]T, bool) {
	if len(cached) > 0 || multiTenant == nil {
		return cached, true
	}

	persistence, err := multiTenant.GetPersistence(orgID)
	if err != nil || persistence == nil {
		return nil, false
	}
	instances, err := load(persistence)
	if err != nil {
		return nil, false
	}

	active := make(map[string]T)
	for i := range instances {
		instance := instances[i]
		applyDefaults(&instance)
		if !enabled(instance) {
			continue
		}
		id := strings.TrimSpace(connID(instance))
		if id == "" {
			continue
		}
		active[id] = instance
	}
	return active, true
}
