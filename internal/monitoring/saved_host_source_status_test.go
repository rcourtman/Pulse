package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A machine that was already off when Pulse restarted is listed from its saved
// record. Its agent must not read as online beside an offline host.
func TestSavedOfflineHostShowsItsAgentAsStale(t *testing.T) {
	store := config.NewHostContinuityStore(t.TempDir(), nil)
	lastSeen := time.Now().UTC().Add(-45 * time.Minute)
	if err := store.Upsert(config.HostContinuityEntry{
		HostID: "host-1", Hostname: "host-1", MachineID: "machine-1", LastSeen: lastSeen, IntervalSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	base := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	m := &Monitor{state: models.NewState(), resourceStore: base, hostContinuityStore: store}

	hosts := m.readStateWithStandaloneHostContinuity(base).Hosts()
	if len(hosts) != 1 || hosts[0].Status() != unifiedresources.StatusOffline {
		t.Fatalf("saved hosts = %+v, want one offline host", hosts)
	}
	if got, _ := hosts[0].SourceStatus(unifiedresources.SourceAgent); got.Status != "stale" || !got.LastSeen.Equal(lastSeen) {
		t.Fatalf("agent source = %+v, want stale since %s", got, lastSeen)
	}
}
