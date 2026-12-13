package dockeragent

import (
	"context"
	"errors"
	"time"
)

const (
	// dockerRegistryCheckCycleBudget bounds how long one collection cycle may
	// spend starting registry update lookups. Lookups are network calls to
	// third-party registries (often through a proxy), so a stalled registry
	// must not eat the dockerCollectCycleTimeout that also has to cover
	// inspecting every container, images, volumes and networks. Healthy
	// lookups take about a second each and successes are cached for hours, so
	// only a cold cache on a very large host or a slow registry reaches this.
	dockerRegistryCheckCycleBudget = 2 * time.Minute

	// dockerRegistryCheckTimeout caps one image lookup (token, manifest HEAD
	// and manifest-list resolution share it). A lookup started before the
	// cycle budget ran out keeps this full allowance, so the worst case a
	// cycle spends on registries is the budget plus one lookup.
	dockerRegistryCheckTimeout = 60 * time.Second
)

// errCollectCycleIncomplete marks a collection cycle whose deadline expired
// before the inventory was fully gathered. Such a report must not be sent:
// Pulse treats a full report as the complete inventory, so containers or
// networks dropped by the expired context would disappear from Pulse. Failing
// the cycle keeps the last complete inventory on the server instead.
var errCollectCycleIncomplete = errors.New("docker collection cycle incomplete")

// registryCheckBudget meters registry update lookups within one collection
// cycle. A nil budget is unlimited, which keeps single-container callers and
// tests on the plain cycle context.
type registryCheckBudget struct {
	deadline time.Time
	perCheck time.Duration
	deferred int
}

func newRegistryCheckBudget(total, perCheck time.Duration) *registryCheckBudget {
	if total <= 0 {
		total = dockerRegistryCheckCycleBudget
	}
	if perCheck <= 0 {
		perCheck = dockerRegistryCheckTimeout
	}
	return &registryCheckBudget{
		deadline: time.Now().Add(total),
		perCheck: perCheck,
	}
}

// begin returns the context for one registry lookup. ok is false once the
// cycle budget is spent: the lookup is deferred to a later cycle and the
// container's update status stays unknown (nil) for this report, which alert
// and UI consumers already treat as "not known" rather than "no update".
// Deferring is preferable to cutting a lookup short, because a cut lookup is
// cached as a registry error for the error TTL.
func (b *registryCheckBudget) begin(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	if b == nil {
		return ctx, func() {}, true
	}
	if !time.Now().Before(b.deadline) {
		b.deferred++
		return nil, nil, false
	}
	checkCtx, cancel := context.WithTimeout(ctx, b.perCheck)
	return checkCtx, cancel, true
}

func (b *registryCheckBudget) deferredCount() int {
	if b == nil {
		return 0
	}
	return b.deferred
}

func (a *Agent) effectiveRegistryCheckBudget() time.Duration {
	if a.registryLookupCap > 0 {
		return a.registryLookupCap
	}
	return dockerRegistryCheckCycleBudget
}

func (a *Agent) newCycleRegistryCheckBudget() *registryCheckBudget {
	return newRegistryCheckBudget(a.effectiveRegistryCheckBudget(), a.registryLookupMax)
}
