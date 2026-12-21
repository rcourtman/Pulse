package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/require"
)

// Every reporting agent keeps a continuity entry, so the overlay check runs on
// each read-state lookup, and alert evaluation makes one lookup per resource
// per poll. When every saved agent has reported, the check must not copy the
// reporting hosts' telemetry only to learn that nothing needs overlaying.
func TestStandaloneHostContinuityLookupDoesNotCopyReportingHostTelemetry(t *testing.T) {
	bare := standaloneHostContinuityLookupFixture(t, 0)
	busy := standaloneHostContinuityLookupFixture(t, 40)
	sample := func(m *Monitor) float64 {
		readState := m.GetUnifiedReadState()
		require.NotNil(t, readState)
		run := func() {
			if got := m.readStateWithStandaloneHostContinuity(readState); got != readState {
				t.Fatalf("reporting agents must not be overlaid from continuity")
			}
		}
		// AllocsPerRun is process-wide; take the lowest of three fixed
		// samples so unrelated background allocations cannot decide this.
		return min(testing.AllocsPerRun(25, run), testing.AllocsPerRun(25, run), testing.AllocsPerRun(25, run))
	}
	bareAllocs := sample(bare)
	busyAllocs := sample(busy)
	t.Logf("allocations per continuity lookup: bare=%.0f populated=%.0f", bareAllocs, busyAllocs)
	require.LessOrEqual(t, busyAllocs, bareAllocs+1)
}

// The order of the two "already present" checks does not change which saved
// agents are overlaid: one only in live state (registry not yet rebuilt), one
// only in the read state, and one in neither.
func TestStandaloneHostContinuityLookupOverlaysOnlyUnreportedAgents(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	state := models.NewState()
	state.UpsertHost(models.Host{ID: "in-registry", Hostname: "in-registry", Status: "online", IntervalSeconds: 30, LastSeen: now})
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())
	// Reported after the registry was built: live, but not yet in the read state.
	state.UpsertHost(models.Host{ID: "live-only", Hostname: "live-only", Status: "online", IntervalSeconds: 30, LastSeen: now})

	continuity := config.NewHostContinuityStore(t.TempDir(), nil)
	for _, id := range []string{"in-registry", "live-only", "saved-only"} {
		require.NoError(t, continuity.Upsert(config.HostContinuityEntry{
			HostID: id, Hostname: id, IntervalSeconds: 30, LastSeen: now.Add(-time.Hour),
		}))
	}
	adapter := unifiedresources.NewMonitorAdapter(registry)
	m := &Monitor{state: state, resourceStore: adapter, hostContinuityStore: continuity}

	got := m.readStateWithStandaloneHostContinuityAt(adapter, now)
	require.NotSame(t, adapter, got)
	statuses := map[string]string{}
	for _, host := range got.Hosts() {
		statuses[host.AgentID()] = string(host.Status())
	}
	require.Equal(t, map[string]string{"in-registry": "online", "saved-only": "offline"}, statuses)
}

func standaloneHostContinuityLookupFixture(t *testing.T, telemetry int) *Monitor {
	t.Helper()
	now := time.Now().UTC()
	state := models.NewState()
	continuity := config.NewHostContinuityStore(t.TempDir(), nil)
	for i := 0; i < 30; i++ {
		host := models.Host{
			ID: fmt.Sprintf("agent-%02d", i), Hostname: fmt.Sprintf("agent-%02d.lan", i),
			Status: "online", IntervalSeconds: 30, LastSeen: now,
		}
		for j := 0; j < telemetry; j++ {
			host.Disks = append(host.Disks, models.Disk{Mountpoint: fmt.Sprintf("/mnt/%d", j), Total: 1 << 30})
			host.NetworkInterfaces = append(host.NetworkInterfaces, models.HostNetworkInterface{
				Name: fmt.Sprintf("eth%d", j), Addresses: []string{fmt.Sprintf("10.0.%d.%d", i, j)},
			})
			host.ActivePeers = append(host.ActivePeers, models.HostNetworkPeer{RemoteIP: fmt.Sprintf("10.1.%d.%d", i, j)})
			host.Tags = append(host.Tags, fmt.Sprintf("tag-%d", j))
		}
		state.UpsertHost(host)
		require.NoError(t, continuity.Upsert(config.HostContinuityEntry{
			HostID: host.ID, Hostname: host.Hostname, IntervalSeconds: 30, LastSeen: now,
		}))
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())
	return &Monitor{state: state, resourceStore: unifiedresources.NewMonitorAdapter(registry), hostContinuityStore: continuity}
}
