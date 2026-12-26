package truenas

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// The appliance serial may be absent. Its connection still owns the native
// system and pool, while a separate agent reports the same hostname.
func mixedCPUInventory(t *testing.T) (models.Host, func(int, time.Time) []unifiedresources.IngestRecord) {
	t.Helper()
	enableTrueNASFeatureFlag(t)
	host := models.Host{
		ID: "agent-6434", MachineID: "machine-6434", Hostname: "scale27", AgentVersion: "6.12.0",
		Status: "online", LastSeen: time.Now().UTC().Add(-5 * time.Second), CPUCount: 4,
	}
	fetcher := &FixtureFetcher{}
	provider := NewLiveProviderForConnection(fetcher, "nas-6434")
	return host, func(cores int, seen time.Time) []unifiedresources.IngestRecord {
		t.Helper()
		fetcher.Snapshot = FixtureSnapshot{
			System: *systemInfoFromResponse(systemInfoResponse{
				Hostname: host.Hostname, Version: "TrueNAS-SCALE-27.0.0", Cores: cores, PhysicalCores: 14,
			}),
			CollectedAt: seen,
			Pools:       []Pool{{ID: "1", Name: "tank", Status: "ONLINE", TotalBytes: 1000, UsedBytes: 400, FreeBytes: 600}},
		}
		if err := provider.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		return provider.Records()
	}
}

func checkMixedCPU(t *testing.T, rows []unifiedresources.Resource, id, agentID string, count int) {
	t.Helper()
	if len(rows) != 2 {
		t.Fatalf("want one host and its pool, got %d rows", len(rows))
	}
	var system, pool unifiedresources.Resource
	for _, row := range rows {
		switch row.Type {
		case unifiedresources.ResourceTypeAgent:
			system = row
		case unifiedresources.ResourceTypeStorage:
			pool = row
		}
	}
	if system.TrueNAS == nil || system.Agent == nil || !slices.Contains(system.Sources, unifiedresources.SourceAgent) ||
		!slices.Contains(system.Sources, unifiedresources.SourceTrueNAS) {
		t.Fatalf("missing mixed system: %s %v", system.ID, system.Sources)
	}
	if system.ID != id || system.Agent.AgentID != agentID || system.Agent.CPUCount != count {
		t.Errorf("host %s, agent %s, CPUs %d, want %s, %s, %d", system.ID, system.Agent.AgentID, system.Agent.CPUCount, id, agentID, count)
	}
	if pool.Name != "tank" || pool.ParentID == nil || *pool.ParentID != system.ID {
		t.Errorf("pool did not follow the displayed system %s", system.ID)
	}
}

func TestTrueNASMixedSourceCPURefresh(t *testing.T) {
	for _, order := range []string{"agent first", "TrueNAS first"} {
		t.Run(order, func(t *testing.T) {
			host, native := mixedCPUInventory(t)
			agentID := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, host.MachineID)
			registry := unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())
			agent := unifiedresources.HostIngestRecord(host)
			sendAgent := func() {
				registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{agent})
			}
			if order == "agent first" {
				sendAgent()
			}
			registry.IngestRecords(unifiedresources.SourceTrueNAS, native(28, host.LastSeen.Add(-time.Second)))
			if order == "TrueNAS first" {
				sendAgent()
			}
			check := func(want int) {
				t.Helper()
				checkMixedCPU(t, registry.ListForPresentation(), agentID, host.ID, want)
			}
			check(28)
			// The newest side changes. Neither its timestamp nor the larger
			// of the two counts determines the appliance's logical inventory.
			for _, step := range []struct{ cores, want int }{{2, 2}, {0, 4}, {28, 28}} {
				registry.IngestRecords(unifiedresources.SourceTrueNAS, native(step.cores, host.LastSeen.Add(time.Second)))
				check(step.want)
			}
			host.CPUCount = 6
			host.LastSeen = host.LastSeen.Add(2 * time.Second)
			agent = unifiedresources.HostIngestRecord(host)
			sendAgent()
			check(28)
			for _, r := range registry.List() {
				if r.ID == agentID && (r.Agent.CPUCount != 6 || r.TrueNAS != nil) {
					t.Fatal("presentation mutated the agent report")
				}
			}
			registry.IngestRecords(unifiedresources.SourceTrueNAS, native(32, host.LastSeen.Add(-time.Hour)))
			check(6)
			offline := native(32, host.LastSeen.Add(time.Second))
			offline[0].Resource.Status = unifiedresources.StatusOffline
			registry.IngestRecords(unifiedresources.SourceTrueNAS, offline)
			check(6)
			missing := native(28, host.LastSeen)
			missing[0].Resource.TrueNAS = nil
			registry.IngestRecords(unifiedresources.SourceTrueNAS, missing)
			check(6)
		})
	}
}

func TestTrueNASMixedSourceCPUSightings(t *testing.T) {
	host, native := mixedCPUInventory(t)
	registry := unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{unifiedresources.HostIngestRecord(host)})
	registry.IngestRecords(unifiedresources.SourceTrueNAS, native(28, host.LastSeen.Add(-5*time.Minute)))
	raw := registry.List()
	id := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, host.MachineID)
	thresholds := map[unifiedresources.DataSource]time.Duration{unifiedresources.SourceTrueNAS: 10 * time.Minute}
	checkMixedCPU(t, unifiedresources.CoalescePresentationHostResources(raw), id, host.ID, 4)
	checkMixedCPU(t, unifiedresources.CoalescePresentationHostResourcesWithStaleThresholds(raw, thresholds), id, host.ID, 28)
	if split := unifiedresources.CoalescePresentationHostResourcesWithExclusions(raw, func(_, _ unifiedresources.Resource) bool {
		return true
	}); len(split) != 3 {
		t.Fatal("operator split was ignored")
	}
	for _, r := range raw {
		if r.Type != unifiedresources.ResourceTypeAgent || r.TrueNAS == nil {
			continue
		}
		sighting := r.SourceStatus[unifiedresources.SourceTrueNAS]
		for _, when := range []time.Time{{}, host.LastSeen.Add(time.Hour)} {
			sighting.LastSeen = when
			r.SourceStatus[unifiedresources.SourceTrueNAS] = sighting
			checkMixedCPU(t, unifiedresources.CoalescePresentationHostResources(raw), id, host.ID, 4)
		}
		delete(r.SourceStatus, unifiedresources.SourceTrueNAS)
		checkMixedCPU(t, unifiedresources.CoalescePresentationHostResources(raw), id, host.ID, 4)
	}
}

func TestTrueNASMixedSourceCPURebuild(t *testing.T) {
	host, native := mixedCPUInventory(t)
	monitor := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(unifiedresources.NewMemoryStore()))
	rebuild := func(hosts []models.Host, records []unifiedresources.IngestRecord) []unifiedresources.Resource {
		t.Helper()
		monitor.PopulateSnapshotAndSupplemental(models.StateSnapshot{Hosts: hosts},
			map[unifiedresources.DataSource][]unifiedresources.IngestRecord{unifiedresources.SourceTrueNAS: records})
		rows, ok := monitor.CoalesceForPresentation(monitor.GetAll(), monitor.StaleThresholds())
		if !ok {
			t.Fatal("missing monitor presentation")
		}
		return rows
	}
	hosts := []models.Host{host}
	records := native(28, host.LastSeen.Add(-time.Second))
	agentID := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, host.MachineID)
	checkMixedCPU(t, rebuild(hosts, records), agentID, host.ID, 28)
	checkMixedCPU(t, rebuild(hosts, native(32, host.LastSeen.Add(time.Second))), agentID, host.ID, 32)
	if got := rebuild(hosts, nil); len(got) != 1 || got[0].ID != agentID || got[0].Agent == nil ||
		got[0].Agent.CPUCount != 4 || got[0].TrueNAS != nil {
		t.Fatal("lost TrueNAS source left inventory on the agent")
	}
	checkMixedCPU(t, rebuild(hosts, records), agentID, host.ID, 28)
	physical := native(0, host.LastSeen)
	only := rebuild(nil, physical)
	if len(only) != 2 {
		t.Fatalf("expected standalone appliance and pool, got %d rows", len(only))
	}
	i := slices.IndexFunc(only, func(r unifiedresources.Resource) bool { return r.Type == unifiedresources.ResourceTypeAgent })
	if i < 0 || only[i].Agent == nil || only[i].Agent.AgentID != "nas-6434" ||
		only[i].Agent.CPUCount != 14 || slices.Contains(only[i].Sources, unifiedresources.SourceAgent) {
		t.Fatal("standalone appliance lost its connection identity or physical fallback")
	}
	conflicting := native(28, host.LastSeen)
	conflicting[0].Resource.Agent.MachineID = "unrelated-serial"
	if rows := rebuild(hosts, conflicting); len(rows) != 3 {
		t.Fatal("conflicting machines must remain separate")
	}
	// The native facet carries logical evidence only in memory. Inventory
	// must still have a single wire representation on the host.
	wire, err := json.Marshal(records[0].Resource.TrueNAS)
	if err != nil {
		t.Fatal(err)
	}
	fallback, err := json.Marshal(physical[0].Resource.TrueNAS)
	if err != nil || !bytes.Equal(wire, fallback) {
		t.Fatalf("CPU evidence changed the TrueNAS wire payload: %s vs %s (%v)", wire, fallback, err)
	}
}

func TestTrueNASMixedSourceCPUManualPrimary(t *testing.T) {
	host, native := mixedCPUInventory(t)
	records := native(28, host.LastSeen.Add(-time.Second))
	agentID := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, host.MachineID)
	nativeID := unifiedresources.SourceSpecificID(unifiedresources.ResourceTypeAgent, unifiedresources.SourceTrueNAS, records[0].SourceID)
	updated := native(32, host.LastSeen.Add(time.Second))
	physical := native(0, host.LastSeen)
	for _, tc := range []struct {
		name, primary    string
		initial, changed int
	}{
		{"agent", agentID, 4, 6},
		{"TrueNAS", nativeID, 28, 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := unifiedresources.NewMemoryStore()
			if err := store.AddLink(unifiedresources.ResourceLink{ResourceA: agentID, ResourceB: nativeID, PrimaryID: tc.primary}); err != nil {
				t.Fatal(err)
			}
			adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
			rebuild := func(h models.Host, records []unifiedresources.IngestRecord) {
				adapter.PopulateSnapshotAndSupplemental(models.StateSnapshot{Hosts: []models.Host{h}},
					map[unifiedresources.DataSource][]unifiedresources.IngestRecord{unifiedresources.SourceTrueNAS: records})
			}
			check := func(want int) {
				t.Helper()
				raw := adapter.GetAll()
				view, ok := adapter.CoalesceForPresentation(raw, adapter.StaleThresholds())
				if !ok {
					t.Fatal("no presentation")
				}
				checkMixedCPU(t, view, tc.primary, host.ID, want)
				seeded := unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())
				seeded.IngestResources(raw)
				checkMixedCPU(t, seeded.ListForPresentation(), tc.primary, host.ID, want)
			}
			rebuild(host, records)
			check(tc.initial)
			next := host
			next.CPUCount = 6
			adapter.PopulateSupplementalRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{unifiedresources.HostIngestRecord(next)})
			adapter.PopulateSupplementalRecords(unifiedresources.SourceTrueNAS, updated)
			check(tc.changed)
			rebuild(next, updated)
			check(tc.changed)
			adapter.PopulateSupplementalRecords(unifiedresources.SourceTrueNAS, physical)
			check(6)
			next.Status = "offline"
			rebuild(next, records)
			check(28)
			rebuild(next, physical)
			check(0)
		})
	}
}
