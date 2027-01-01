package monitoring

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

// A panic in these goroutines has nobody above it, so it ended the server.
func TestPlatformPollerLoopSurvivesPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var cancelSlot context.CancelFunc
		var stopped chan struct{}
		ctx, cancel := context.WithCancel(t.Context())
		began := time.Now()
		var polls []time.Duration
		syncs := 0
		startPollerLoop(ctx, &mu, &cancelSlot, &stopped,
			func() {
				if syncs++; syncs == 1 {
					panic("sync")
				}
			},
			func(context.Context) {
				polls = append(polls, time.Since(began))
				if len(polls) == 3 {
					cancel()
					return
				}
				panic("poll")
			},
			func(time.Time) time.Duration { return 0 }, // always due
			nil,
		)
		<-stopped
		if syncs != 3 || len(polls) != 3 || polls[1] != 10*time.Second || polls[2] != 20*time.Second {
			t.Fatalf("syncs = %d, polls at %v, want three ten seconds apart", syncs, polls)
		}
	})
}

type panickingRecordsProvider struct{ vmwarePollerProvider }

func (panickingRecordsProvider) Records() []unifiedresources.IngestRecord { panic("projection") }

func TestPlatformPollersReportAPanickingConnectionAndPollTheOthers(t *testing.T) {
	checkError := func(t *testing.T, connection string, failures int, message string) {
		t.Helper()
		if failures != 1 || message != "Pulse hit an internal error while reading this connection; see the Pulse log" {
			t.Errorf("%s: failures = %d, error = %q", connection, failures, message)
		}
	}
	t.Run("truenas", func(t *testing.T) {
		poller := NewTrueNASPoller(nil, 0, nil)
		poller.providersByOrg["default"] = map[string]*truenas.Provider{
			"healthy": truenas.NewLiveProviderForConnection(&truenas.FixtureFetcher{Snapshot: truenas.DefaultFixtures()}, "healthy"),
			"broken": truenas.NewLiveProviderForConnection(trueNASFetcherFunc(func(context.Context) (*truenas.FixtureSnapshot, error) {
				panic("fetch")
			}), "broken"),
		}
		instances := []config.TrueNASInstance{{ID: "healthy", Enabled: true}, {ID: "broken", Enabled: true}}
		poller.configsByOrg["default"] = map[string]config.TrueNASInstance{"healthy": instances[0], "broken": instances[1]}
		poller.pollAll(t.Context())
		if len(poller.GetCurrentRecordsForOrg("default")) == 0 {
			t.Error("the healthy system was not published")
		}
		status := poller.ConnectionSummaries("default", instances)["broken"].Poll
		if status.LastError == nil {
			t.Fatal("the panic was not reported")
		}
		checkError(t, "broken", status.ConsecutiveFailures, status.LastError.Message)
		if wait := poller.nextWaitDuration(time.Now()); wait <= 0 {
			t.Error("the broken connection is due again at once")
		}
	})
	t.Run("vmware", func(t *testing.T) {
		previous := vmware.IsFeatureEnabled()
		vmware.SetFeatureEnabled(true)
		t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })
		poller := NewVMwarePoller(nil, 0)
		healthy := func(id string) vmwarePollerProvider {
			return vmware.NewProvider(vmware.InventorySnapshot{ConnectionID: id, CollectedAt: time.Now(), Hosts: []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}}})
		}
		poller.providersByOrg["default"] = map[string]vmwarePollerProvider{
			"healthy": healthy("healthy"),
			"fetch": vmware.NewLiveProvider(vmwareFetcherFunc(func(context.Context) (*vmware.InventorySnapshot, error) {
				panic("fetch")
			})),
			"records": panickingRecordsProvider{healthy("records")},
		}
		poller.pollAll(t.Context())
		if len(poller.GetCurrentRecordsForOrg("default")) != 1 {
			t.Error("the healthy vCenter was not published")
		}
		for _, id := range []string{"fetch", "records"} {
			status := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{{ID: id, Enabled: true}})[id].Poll
			if status.LastError == nil {
				t.Fatalf("%s: the panic was not reported", id)
			}
			checkError(t, id, status.ConsecutiveFailures, status.LastError.Message)
		}
	})
}
