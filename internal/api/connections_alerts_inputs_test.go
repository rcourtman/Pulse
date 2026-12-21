package api

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

type heldAlertRoster struct {
	hold func()
}

func (*heldAlertRoster) Type() monitoring.InstanceType { return monitoring.InstanceTypeAvailability }
func (*heldAlertRoster) ListInstances(*monitoring.Monitor) []string {
	return []string{"held-check"}
}
func (*heldAlertRoster) BaseInterval(*monitoring.Monitor) time.Duration { return time.Minute }
func (*heldAlertRoster) BuildPollTask(*monitoring.Monitor, string) (monitoring.PollTask, error) {
	return monitoring.PollTask{}, nil // No worker is started by this fixture.
}
func (r *heldAlertRoster) DescribeInstances(*monitoring.Monitor) []monitoring.PollProviderInstanceInfo {
	if r.hold != nil {
		r.hold()
	}
	return []monitoring.PollProviderInstanceInfo{{Name: "held-check"}}
}

func TestPlatformAlertInputsCompleteWhileSchedulerHealthRosterWaits(t *testing.T) {
	t.Setenv("PULSE_LEGACY_KEY_PATH", t.TempDir()+"/absent")
	m, err := monitoring.New(&config.Config{DataPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)

	entered := make(chan struct{})
	release := make(chan struct{})
	var armed atomic.Bool
	signal := sync.OnceFunc(func() { close(entered) })
	roster := &heldAlertRoster{hold: func() {
		if armed.Load() {
			signal()
			<-release
		}
	}}
	if err := m.RegisterPollProvider(roster); err != nil {
		t.Fatal(err)
	}
	armed.Store(true)

	var calls sync.WaitGroup
	defer func() {
		close(release)
		calls.Wait()
	}()
	full := make(chan monitoring.SchedulerHealthResponse, 1)
	calls.Go(func() { full <- m.SchedulerHealth() })
	select {
	case <-entered: // The unchanged full health endpoint still reads the roster.
	case <-time.After(3 * time.Second):
		t.Fatal("Scheduler Health never reached the Availability roster")
	}

	cfg := &config.Config{PBSInstances: []config.PBSInstance{{Name: "peer", Host: "https://pbs.example.test"}}}
	lean := make(chan []alerts.ConnectionSnapshot, 1)
	calls.Go(func() {
		inputs := buildAggregatorInputsWithRuntimeSources(t.Context(), cfg, nil, m, aggregatorRuntimeSources{platformRowsOnly: true})
		lean <- snapshotConnectionsForAlerts(buildConnections(inputs))
	})
	select {
	case snapshots := <-lean:
		if len(snapshots) != 1 || snapshots[0].ID != "pbs:peer" ||
			snapshots[0].State != alerts.ConnectionStatePending || !snapshots[0].Enabled {
			t.Fatalf("platform snapshot = %+v, want enabled PBS peer awaiting its first poll", snapshots)
		}
	case <-time.After(time.Second):
		t.Fatal("platform alert inputs blocked behind the Availability health roster")
	}
	select {
	case <-full:
		t.Fatal("full Scheduler Health returned before the held provider was released")
	default:
	}
}

func TestPlatformAlertInputsDoNotLoadAvailabilityChecks(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	t.Setenv("PULSE_MOCK_MODE", "false")
	t.Setenv("PULSE_MOCK_KEEP_REAL_POLLING", "false")
	previousMock := mock.IsMockEnabled()
	t.Cleanup(func() {
		if err := mock.SetEnabled(previousMock); err != nil {
			t.Error(err)
		}
	})

	for _, tc := range []struct {
		name string
		demo bool
	}{
		{name: "saved checks"},
		{name: "demo checks", demo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := mock.SetEnabled(tc.demo); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{DataPath: t.TempDir()}
			// Give the real monitor no remote clients; its ordinary availability
			// snapshot still reads the same persisted checks as the ledger.
			monitor, err := monitoring.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(monitor.Stop)

			persistence := config.NewConfigPersistence(cfg.DataPath)
			if err := persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{{
				ID: "synthetic-check", Name: "Synthetic check", Address: "checks.example.test",
				Protocol: config.AvailabilityProbeTCP, Port: 443, Enabled: true,
			}}); err != nil {
				t.Fatal(err)
			}
			sources := &config.Config{
				PVEInstances: []config.PVEInstance{{Name: "pve-lab", Host: "https://pve.example.test"}},
				PBSInstances: []config.PBSInstance{{Name: "pbs-lab", Host: "https://pbs.example.test"}},
				PMGInstances: []config.PMGInstance{{Name: "pmg-lab", Host: "https://pmg.example.test"}},
			}

			ctx := context.Background()
			runtime := aggregatorRuntimeSources{orgID: "default"}
			full := buildAggregatorInputsWithRuntimeSources(ctx, sources, persistence, monitor, runtime)
			fullRows := buildConnections(full)
			targets := 0
			for _, row := range fullRows {
				if row.Type == ConnectionTypeAvailability {
					targets++
				}
			}
			if targets == 0 || full.availabilityStatuses == nil {
				t.Fatal("the ordinary connections ledger must still read and project availability checks")
			}
			if !tc.demo && (len(full.availabilityTargets) != 1 || full.availabilityTargets[0].ID != "synthetic-check") {
				t.Fatal("the ordinary ledger did not read the persisted check")
			}
			runtime.platformRowsOnly = true
			lean := buildAggregatorInputsWithRuntimeSources(ctx, sources, persistence, monitor, runtime)
			lean.now = full.now
			want := snapshotConnectionsForAlerts(fullRows)
			if len(want) == 0 || (!tc.demo && len(want) != 3) {
				t.Fatalf("wrong platform fixture: got %d alert snapshots", len(want))
			}
			// The mock metrics ticker may advance between the two acquisitions.
			// Compare mock eligibility on the same snapshot used by the ledger.
			comparison := lean
			if tc.demo {
				comparison = full
				comparison.availabilityTargets, comparison.availabilityStatuses = lean.availabilityTargets, lean.availabilityStatuses
			}
			if got := snapshotConnectionsForAlerts(buildConnections(comparison)); !reflect.DeepEqual(got, want) {
				t.Fatalf("platform alert inputs changed: got %+v, want %+v", got, want)
			}
			if len(lean.availabilityTargets) != 0 || lean.availabilityStatuses != nil {
				t.Fatalf("platform alert eval acquired %d availability targets and %d statuses it never uses",
					len(lean.availabilityTargets), len(lean.availabilityStatuses))
			}
		})
	}
}
