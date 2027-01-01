package monitoring

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

type hangingTrueNASFetcher struct{}

func (hangingTrueNASFetcher) Fetch(ctx context.Context) (*truenas.FixtureSnapshot, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

type hangingVMwareFetcher struct{}

func (hangingVMwareFetcher) Fetch(ctx context.Context) (*vmware.InventorySnapshot, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// Connections used to be read one after the other, so each one that hung held
// up every healthy one behind it, long enough to make those look stale.
func TestPlatformPollersPublishHealthyConnectionsWhileOthersHang(t *testing.T) {
	poll := func(t *testing.T, pollAll func(context.Context), records func() int) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); pollAll(ctx) }()
		deadline := time.Now().Add(5 * time.Second)
		for records() == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		published := records()
		select {
		case <-done:
			t.Error("the hanging connections did not hang")
		default:
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("poll did not stop when cancelled")
		}
		if published == 0 {
			t.Fatal("healthy connection was not published while others hung")
		}
	}
	hanging := []string{"a-hang", "b-hang", "c-hang"}

	t.Run("truenas", func(t *testing.T) {
		poller := NewTrueNASPoller(nil, 0, nil)
		poller.providersByOrg["default"] = map[string]*truenas.Provider{
			"healthy": truenas.NewLiveProviderForConnection(&truenas.FixtureFetcher{Snapshot: truenas.DefaultFixtures()}, "healthy"),
		}
		poller.configsByOrg["default"] = map[string]config.TrueNASInstance{"healthy": {ID: "healthy", Enabled: true}}
		for _, id := range hanging {
			poller.providersByOrg["default"][id] = truenas.NewLiveProviderForConnection(hangingTrueNASFetcher{}, id)
			poller.configsByOrg["default"][id] = config.TrueNASInstance{ID: id, Enabled: true}
		}
		poll(t, poller.pollAll, func() int { return len(poller.GetCurrentRecordsForOrg("default")) })
	})
	t.Run("vmware", func(t *testing.T) {
		poller := NewVMwarePoller(nil, 0)
		poller.providersByOrg["default"] = map[string]vmwarePollerProvider{
			"healthy": vmware.NewLiveProvider(&vmware.FixtureFetcher{Snapshot: vmware.InventorySnapshot{
				ConnectionID: "healthy", CollectedAt: time.Now(), Hosts: []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
			}}),
		}
		for _, id := range hanging {
			poller.providersByOrg["default"][id] = vmware.NewLiveProvider(hangingVMwareFetcher{})
		}
		poll(t, poller.pollAll, func() int { return len(poller.GetCurrentRecordsForOrg("default")) })
	})
}

// With more dead connections than may be read at once, the healthy ones still
// go first. A cancelled pass starts none of those left waiting.
func TestPlatformPollersStartNoReadAfterCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		poller := NewVMwarePoller(nil, 0)
		poller.providersByOrg["default"] = map[string]vmwarePollerProvider{
			"z-healthy": vmware.NewLiveProvider(&vmware.FixtureFetcher{Snapshot: vmware.InventorySnapshot{
				ConnectionID: "z-healthy", CollectedAt: time.Now(), Hosts: []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
			}}),
		}
		var started atomic.Int32
		dead := platformPollConcurrency + 2
		for i := range dead {
			id := fmt.Sprintf("dead-%d", i)
			poller.providersByOrg["default"][id] = vmware.NewLiveProvider(vmwareFetcherFunc(func(ctx context.Context) (*vmware.InventorySnapshot, error) {
				started.Add(1)
				<-ctx.Done()
				return nil, ctx.Err()
			}))
		}
		poller.pollAll(t.Context()) // Pulse learns which ones do not answer.
		before := poller.statusByOrg["default"]["z-healthy"].lastSuccessAt
		if before.IsZero() || int(started.Load()) != dead {
			t.Fatalf("first pass read %d dead connections, healthy at %v", started.Load(), before)
		}

		time.Sleep(time.Minute)
		started.Store(0)
		ctx, cancel := context.WithCancel(t.Context())
		go poller.pollAll(ctx)
		synctest.Wait()
		if got := poller.statusByOrg["default"]["z-healthy"].lastSuccessAt; !got.Equal(time.Now().UTC()) {
			t.Errorf("healthy connection was read at %v, want at once", got)
		}
		cancel()
		synctest.Wait()
		if got := int(started.Load()); got != platformPollConcurrency {
			t.Errorf("%d reads started, want only the %d under way when cancelled", got, platformPollConcurrency)
		}
	})
}

type vmwareFetcherFunc func(context.Context) (*vmware.InventorySnapshot, error)

func (f vmwareFetcherFunc) Fetch(ctx context.Context) (*vmware.InventorySnapshot, error) {
	return f(ctx)
}
