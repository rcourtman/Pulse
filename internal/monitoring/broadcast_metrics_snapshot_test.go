package monitoring

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func projectionFixtureGraph(t testing.TB) mock.FixtureGraph {
	t.Helper()
	previousEnabled, previousConfig := mock.IsMockEnabled(), mock.GetConfig()
	t.Cleanup(func() {
		mustSetMockEnabled(t, false)
		mock.SetMockConfig(previousConfig)
		mustSetMockEnabled(t, previousEnabled)
	})
	mustSetMockEnabled(t, false)
	cfg := mock.DefaultConfig
	cfg.UpdateInterval = 5 * time.Minute
	mock.SetMockConfig(cfg)
	mustSetMockEnabled(t, true)
	graph := mock.CurrentFixtureGraph()
	mustSetMockEnabled(t, false)
	return graph
}

func projectionFixtureRegistry(graph mock.FixtureGraph) *unifiedresources.ResourceRegistry {
	rr := unifiedresources.NewRegistry(nil)
	rr.IngestSnapshot(graph.State)
	for _, source := range []unifiedresources.DataSource{unifiedresources.SourceTrueNAS, unifiedresources.SourceVMware, unifiedresources.SourceAvailability} {
		rr.IngestRecords(source, graph.SupplementalRecords(source))
	}
	return rr
}

// The original full projection, including target resolution after host
// coalescing. Compare all wire fields/catalogues, not selected metric values.
func legacyFrontendProjectionForTest(m *Monitor, snapshot models.StateSnapshot, resources []unifiedresources.Resource, resolver MetricsTargetResourceStore, now time.Time) models.StateFrontend {
	rows := unifiedresources.CoalescePresentationHostResources(resources)
	rows = m.applyPersistedMetadataToUnifiedResources(rows)
	rows = unifiedresources.AttachResourceHealth(rows, unifiedresources.ResourceHealthAlertsFromActive(snapshot.ActiveAlerts), now)
	projected, catalogs := convertResourcesForBroadcastReference(rows, resolver)
	out := snapshot.ToFrontend()
	out.Resources = projected
	out.CapabilityCatalog = catalogs.capabilities
	out.PolicyCatalog = catalogs.policies
	out.AISafeSummaryCatalog = catalogs.aiSafeSummaries
	out.ConnectedInfrastructure = buildConnectedInfrastructure(resources, rows, snapshot)
	return out
}

func TestBroadcastMetricsSnapshotConnectedContent(t *testing.T) {
	graph := projectionFixtureGraph(t)
	rr := projectionFixtureRegistry(graph)
	adapter := unifiedresources.NewMonitorAdapter(rr)
	store := &broadcastProjectionCountingStore{MonitorAdapter: adapter}
	m := &Monitor{resourceStore: store}
	resources := adapter.GetAll()
	if len(resources) < 1000 {
		t.Fatalf("demo fixture too small: %d", len(resources))
	}
	sources := map[unifiedresources.DataSource]bool{}
	for _, r := range resources {
		for _, source := range r.Sources {
			sources[source] = true
		}
	}
	for _, source := range []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAgent, unifiedresources.SourceDocker, unifiedresources.SourcePBS, unifiedresources.SourcePMG, unifiedresources.SourceK8s, unifiedresources.SourceTrueNAS, unifiedresources.SourceVMware, unifiedresources.SourceAvailability} {
		if !sources[source] {
			t.Fatalf("demo omits provider %s", source)
		}
	}
	assertEqual := func(stage string) {
		t.Helper()
		evaluationTime := time.Now().UTC()
		before, err := json.Marshal(adapter.GetAll())
		if err != nil {
			t.Fatal(err)
		}
		want := legacyFrontendProjectionForTest(m, graph.State, adapter.GetAll(), adapter, evaluationTime)
		// The parent's unified view fills a missing store watermark from the
		// listed resources. Preserve that full-state header in the oracle too.
		if freshness := latestUnifiedResourceLastSeen(adapter.GetAll()); !freshness.IsZero() {
			want.LastUpdate = freshness.UnixMilli()
		}
		got := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), func() time.Time { return evaluationTime })
		wantJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(wantJSON) != string(gotJSON) {
			first := 0
			for first < len(wantJSON) && first < len(gotJSON) && wantJSON[first] == gotJSON[first] {
				first++
			}
			start := max(0, first-80)
			t.Fatalf("%s: complete frontend/catalogue/infrastructure JSON differs at byte %d: want %q, got %q (bytes %d/%d)",
				stage, first, wantJSON[start:min(len(wantJSON), first+160)], gotJSON[start:min(len(gotJSON), first+160)], len(wantJSON), len(gotJSON))
		}
		after, _ := json.Marshal(adapter.GetAll())
		if string(before) != string(after) {
			t.Fatalf("%s: projection changed source data", stage)
		}
		t.Logf("%s: %d complete resources, %d frontend rows, %d wire bytes equal legacy projection", stage, len(adapter.GetAll()), len(got.Resources), len(gotJSON))
	}
	assertEqual("cold-list-only")
	rr.Workloads()
	assertEqual("typed-views-clean")
	// Same timestamps, new payload, policy and URL. No time-only invalidation.
	resources = adapter.GetAll()
	resources[0].Name = "changed-resource"
	resources[0].Tags = []string{"customer-data"}
	resources[0].CustomURL = "https://example.invalid/changed"
	rr.IngestResources(resources)
	assertEqual("dirty-same-time")
}

func TestBroadcastMetricsSnapshotHealthClockBoundary(t *testing.T) {
	m, adapter, id := newReadStateCloneTestMonitor(t, 1)
	rows := adapter.GetAll()
	original := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rows[0].LastSeen = original
	rows[0].SourceStatus = map[unifiedresources.DataSource]unifiedresources.SourceStatus{
		unifiedresources.SourceProxmox: {Status: "stale", LastSeen: original},
	}
	rr := unifiedresources.NewRegistry(nil)
	rr.IngestResources(rows)
	m.resourceStore = &broadcastProjectionCountingStore{MonitorAdapter: unifiedresources.NewMonitorAdapter(rr)}
	for _, tc := range []struct {
		age    time.Duration
		detail string
	}{{59 * time.Second, "0m"}, {61 * time.Second, "1m"}} {
		calls := 0
		got := m.buildBroadcastFrontendStateFromSnapshotWithClock(models.EmptyStateSnapshot(), m.mockModeFence.begin(), func() time.Time {
			calls++
			return original.Add(tc.age)
		})
		if calls != 1 || len(got.Resources) != 1 || got.Resources[0].ID != id || got.Resources[0].LastSeen != original.UnixMilli() {
			t.Fatal("health clock changed capture identity/original time or was not sampled once")
		}
		var health unifiedresources.ResourceHealth
		if err := json.Unmarshal(got.Resources[0].Health, &health); err != nil {
			t.Fatal(err)
		}
		if health.Verdict != unifiedresources.HealthStale || len(health.Reasons) != 1 || health.Reasons[0].Code != "telemetry_stale" || health.Reasons[0].Detail != tc.detail {
			t.Fatalf("health age must advance across the minute boundary: %+v", health)
		}
	}
}

func TestBroadcastMetricsSnapshotOwnsTargetsBeforeLiveReplacement(t *testing.T) {
	m, adapter, _ := newReadStateCloneTestMonitor(t, 4)
	view := m.currentUnifiedStateView()
	if view.metricsTargets == nil {
		t.Fatal("broadcast did not capture a bulk resolver")
	}
	old := view.resources[0]
	want := adapter.MetricsTargetForResource(old.ID)
	adapter.PopulateFromSnapshot(models.EmptyStateSnapshot())
	if got := view.metricsTargets.MetricsTargetForResource(old.ID); !reflect.DeepEqual(got, want) {
		t.Fatal("captured resources were paired with a later generation's target")
	}
	if got := view.metricsTargets.MetricsTargetForResource("unknown"); got != nil {
		t.Fatal("unknown target fell through to live data")
	}
	copyTarget := view.metricsTargets.MetricsTargetForResource(old.ID)
	copyTarget.ResourceID = "caller-edit"
	if got := view.metricsTargets.MetricsTargetForResource(old.ID); got.ResourceID == "caller-edit" {
		t.Fatal("caller mutated the captured resolver")
	}
}

func TestBroadcastMetricsSnapshotContinuityAndLiveOverlays(t *testing.T) {
	m, adapter, _ := newReadStateCloneTestMonitor(t, 2)
	now := time.Now().UTC()
	m.hostContinuityStore = config.NewHostContinuityStore(t.TempDir(), nil)
	entry := config.HostContinuityEntry{HostID: "absent-host", Hostname: "absent.example", MachineID: "absent-machine", LastSeen: now.Add(-time.Hour)}
	if err := m.hostContinuityStore.Upsert(entry); err != nil {
		t.Fatal(err)
	}
	view := m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateView{readState: adapter})
	if len(view.resources) != 3 || view.metricsTargets == nil {
		t.Fatal("continuity projection omitted its resources or captured resolver")
	}
	var host unifiedresources.Resource
	for _, r := range view.resources {
		if r.Agent != nil && r.Agent.AgentID == entry.HostID {
			host = r
		}
		if got, want := view.metricsTargets.MetricsTargetForResource(r.ID), broadcastMetricsTargetResolver(view.readState).MetricsTargetForResource(r.ID); !reflect.DeepEqual(got, want) {
			t.Fatal("overlay target differs from overlay registry")
		}
	}
	if host.ID == "" || host.Status == unifiedresources.StatusOnline || !host.LastSeen.Equal(entry.LastSeen) {
		t.Fatal("continuity history was omitted or promoted to current")
	}
	m.hostMetadataStore = config.NewHostMetadataStore(t.TempDir(), nil)
	for _, url := range []string{"https://example.invalid/operator", ""} {
		if err := m.hostMetadataStore.Set(entry.HostID, &config.HostMetadata{CustomURL: url}); err != nil {
			t.Fatal(err)
		}
		decorated := m.applyPersistedMetadataToUnifiedResources(view.resources)
		for _, r := range decorated {
			if r.ID == host.ID && r.CustomURL != url {
				t.Fatal("operator URL change/clear was hidden by captured data")
			}
		}
	}
	for _, r := range view.resources {
		if r.Type != unifiedresources.ResourceTypeVM {
			continue
		}
		baseline := unifiedresources.EvaluateResourceHealth(r, nil, now)
		critical := unifiedresources.EvaluateResourceHealth(r, []unifiedresources.ResourceHealthAlert{{ResourceID: r.ID, Level: "critical", Type: "cpu"}}, now)
		cleared := unifiedresources.EvaluateResourceHealth(r, nil, now)
		if baseline.Verdict != unifiedresources.HealthOK || critical.Verdict != unifiedresources.HealthCritical || !reflect.DeepEqual(cleared, baseline) {
			t.Fatal("live alert/clear was hidden by captured data")
		}
	}
	if len(adapter.GetAll()) != 2 {
		t.Fatal("continuity overlay wrote back to the live registry")
	}
}

var completeProjectionSink models.StateFrontend
var completeProjectionJSONSink []byte

// Exact parent broadcast shape (one coalesce, copy-to-attach, then conversion),
// not the older two-coalesce content oracle above. Both variants include the
// current reporting gate, conversion and metadata/health decoration.
func parentFrontendProjectionForTest(m *Monitor, snapshot models.StateSnapshot, resources []unifiedresources.Resource, resolver MetricsTargetResourceStore, now time.Time) models.StateFrontend {
	rows := unifiedresources.CoalescePresentationHostResources(resources)
	healthAlerts := unifiedresources.ResourceHealthAlertsFromActive(snapshot.ActiveAlerts)
	for i := range rows {
		m.applyPersistedMetadataToUnifiedResource(&rows[i])
		health := unifiedresources.EvaluateResourceHealth(rows[i], healthAlerts, now)
		rows[i].Health = &health
	}
	projected, catalogs := convertPresentationResourcesForBroadcast(attachBroadcastMetricsTargets(rows, resolver))
	out := snapshot.ToFrontend()
	out.Resources = projected
	out.CapabilityCatalog = catalogs.capabilities
	out.PolicyCatalog = catalogs.policies
	out.AISafeSummaryCatalog = catalogs.aiSafeSummaries
	out.ConnectedInfrastructure = buildConnectedInfrastructure(resources, rows, snapshot)
	if freshness := latestUnifiedResourceLastSeen(resources); !freshness.IsZero() {
		out.LastUpdate = freshness.UnixMilli()
	}
	return out
}

func BenchmarkBroadcastMetricsSnapshot(b *testing.B) {
	graph := projectionFixtureGraph(b)
	for _, mode := range []string{"cold", "list-clean", "views-clean", "dirty"} {
		for _, encode := range []bool{false, true} {
			stage := "projection"
			if encode {
				stage = "json-frame"
			}
			for _, bulk := range []bool{false, true} {
				path := "point-targets"
				if bulk {
					path = "bulk-targets"
				}
				b.Run(fmt.Sprintf("%s/%s/%s", mode, stage, path), func(b *testing.B) {
					rr := projectionFixtureRegistry(graph)
					adapter := unifiedresources.NewMonitorAdapter(rr)
					store := &broadcastProjectionCountingStore{MonitorAdapter: adapter}
					m := &Monitor{resourceStore: store}
					if mode != "cold" {
						rr.List()
					}
					if mode == "views-clean" {
						rr.Workloads()
					}
					if bulk && (mode == "list-clean" || mode == "views-clean") {
						// An unchanged registry reuses the first projection. Build it
						// untimed, or its cost is averaged over however many
						// iterations the host happened to run.
						completeProjectionSink = m.buildBroadcastFrontendStateFromSnapshot(graph.State, m.mockModeFence.begin())
					}
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if encode {
							// encoding/json keeps its frame-sized buffer in a sync.Pool.
							// Whether a collection emptied it between iterations moved
							// B/op by up to 17% on unrelated pull requests. Broadcasts
							// are seconds apart, so measure the encode that finds none.
							// A pool survives one collection in its victim cache.
							b.StopTimer()
							runtime.GC()
							runtime.GC()
							b.StartTimer()
						}
						if mode == "cold" || mode == "dirty" {
							b.StopTimer()
							if mode == "cold" {
								rr = projectionFixtureRegistry(graph)
								adapter = unifiedresources.NewMonitorAdapter(rr)
								store.MonitorAdapter = adapter
							} else {
								changed := rr.List()[0]
								changed.Tags = []string{fmt.Sprintf("edit-%d", i)}
								rr.IngestResources([]unifiedresources.Resource{changed})
							}
							b.StartTimer()
						}
						if bulk {
							completeProjectionSink = m.buildBroadcastFrontendStateFromSnapshot(graph.State, m.mockModeFence.begin())
						} else {
							completeProjectionSink = parentFrontendProjectionForTest(m, graph.State, adapter.GetAll(), adapter, time.Now().UTC())
						}
						if encode {
							var err error
							completeProjectionJSONSink, err = json.Marshal(completeProjectionSink)
							if err != nil {
								b.Fatal(err)
							}
						}
					}
				})
			}
		}
	}
}

func TestBroadcastProjectionCacheParityAndInvalidation(t *testing.T) {
	graph := projectionFixtureGraph(t)
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }

	rr := projectionFixtureRegistry(graph)
	adapter := unifiedresources.NewMonitorAdapter(rr)
	store := &broadcastProjectionCountingStore{MonitorAdapter: adapter}
	m := &Monitor{resourceStore: store}
	cold := &Monitor{resourceStore: &broadcastProjectionCountingStore{MonitorAdapter: adapter}}

	expected := cold.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, cold.mockModeFence.begin(), clock)
	first := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	second := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)

	expectedJSON, err := json.Marshal(expected)
	if err != nil {
		t.Fatalf("marshal expected: %v", err)
	}
	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal first: %v", err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatalf("marshal second: %v", err)
	}
	if string(firstJSON) != string(expectedJSON) {
		t.Fatalf("cold/first projection mismatch")
	}
	if string(secondJSON) != string(firstJSON) {
		t.Fatalf("cache hit JSON differed from cache miss JSON")
	}

	// Dirty mutation with identical timestamps must invalidate on MutationSeq change.
	changed := rr.List()[0]
	changed.Tags = []string{"cache-invalidated-tag"}
	rr.IngestResources([]unifiedresources.Resource{changed})
	afterMutation := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	foundTag := false
	for _, row := range afterMutation.Resources {
		if row.ID == changed.ID {
			if len(row.Tags) == 1 && row.Tags[0] == "cache-invalidated-tag" {
				foundTag = true
			}
		}
	}
	if !foundTag {
		t.Fatalf("expected updated tag after registry mutation on %s", changed.ID)
	}

	// Replacing registry on adapter must invalidate even with lower MutationSeq.
	rr2 := projectionFixtureRegistry(graph)
	store.MonitorAdapter = unifiedresources.NewMonitorAdapter(rr2)
	afterReplace := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	for _, row := range afterReplace.Resources {
		if row.ID == changed.ID && len(row.Tags) == 1 && row.Tags[0] == "cache-invalidated-tag" {
			t.Fatalf("registry replacement kept stale tag from prior registry on %s", changed.ID)
		}
	}
	cold2 := &Monitor{resourceStore: &broadcastProjectionCountingStore{MonitorAdapter: store.MonitorAdapter}}
	expected2 := cold2.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, cold2.mockModeFence.begin(), clock)
	expected2JSON, err := json.Marshal(expected2)
	if err != nil {
		t.Fatalf("marshal expected2: %v", err)
	}
	afterReplaceJSON, err := json.Marshal(afterReplace)
	if err != nil {
		t.Fatalf("marshal afterReplace: %v", err)
	}
	if string(afterReplaceJSON) != string(expected2JSON) {
		t.Fatalf("registry replacement JSON differed from cold projection of new registry")
	}
}

func TestBroadcastProjectionCacheMetadataHealthRefusalsRemovedAndIsolation(t *testing.T) {
	previousMock := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() {
		mustSetMockEnabled(t, previousMock)
	})

	dir := t.TempDir()
	hostStore := config.NewHostMetadataStore(dir, nil)
	guestStore := config.NewGuestMetadataStore(dir, nil)
	t.Cleanup(func() {
		_ = guestStore.Close(time.Second)
	})
	dockerStore := config.NewDockerMetadataStore(dir, nil)

	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	staleTime := baseTime.Add(-4 * time.Minute)
	resources := []unifiedresources.Resource{
		{
			ID:       "host-1",
			Type:     unifiedresources.ResourceTypeAgent,
			Name:     "host-1",
			Status:   unifiedresources.StatusOnline,
			LastSeen: staleTime,
			Tags:     []string{"prod"},
			Agent:    &unifiedresources.AgentData{AgentID: "host-1"},
			SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{
				unifiedresources.SourceAgent: {Status: "stale", LastSeen: staleTime},
			},
			Capabilities: []unifiedresources.ResourceCapability{{Name: "reboot"}},
		},
		{
			ID:       "ctr-guest-meta",
			Type:     unifiedresources.ResourceTypeAppContainer,
			Name:     "web-guest",
			Status:   unifiedresources.StatusOnline,
			LastSeen: baseTime,
			Docker:   &unifiedresources.DockerData{HostSourceID: "dhost-1", ContainerID: "cid-guest"},
		},
		{
			ID:       "ctr-docker-meta",
			Type:     unifiedresources.ResourceTypeAppContainer,
			Name:     "web-docker",
			Status:   unifiedresources.StatusOnline,
			LastSeen: baseTime,
			Docker:   &unifiedresources.DockerData{HostSourceID: "dhost-1", ContainerID: "cid-docker"},
		},
	}

	rr := unifiedresources.NewRegistry(nil)
	rr.IngestResources(resources)
	adapter := unifiedresources.NewMonitorAdapter(rr)
	m := &Monitor{
		resourceStore:       &broadcastProjectionCountingStore{MonitorAdapter: adapter},
		hostMetadataStore:   hostStore,
		guestMetadataStore:  guestStore,
		dockerMetadataStore: dockerStore,
	}

	findRow := func(state models.StateFrontend, id string) models.ResourceFrontend {
		canonicalID := unifiedresources.CanonicalResourceID(id)
		for _, r := range state.Resources {
			if r.ID == id || r.ID == canonicalID {
				return r
			}
		}
		t.Fatalf("missing resource %q", id)
		return models.ResourceFrontend{}
	}

	snapshot := models.StateSnapshot{LastUpdate: baseTime}
	// 1. Metadata Set + Delete across all 3 stores.
	_ = m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(59 * time.Second) })

	if err := hostStore.Set("host-1", &config.HostMetadata{ID: "host-1", CustomURL: "https://host.example"}); err != nil {
		t.Fatalf("hostStore.Set: %v", err)
	}
	guestKey := dockerAppContainerMetadataKey("dhost-1", "web-guest")
	if err := guestStore.Set(guestKey, &config.GuestMetadata{ID: guestKey, CustomURL: "https://guest.example"}); err != nil {
		t.Fatalf("guestStore.Set: %v", err)
	}
	dockerKey := dockerContainerRuntimeMetadataKey("dhost-1", "cid-docker")
	if err := dockerStore.Set(dockerKey, &config.DockerMetadata{ID: dockerKey, CustomURL: "https://docker.example"}); err != nil {
		t.Fatalf("dockerStore.Set: %v", err)
	}

	afterMetaSet := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(59 * time.Second) })
	if got := findRow(afterMetaSet, "host-1").CustomURL; got != "https://host.example" {
		t.Fatalf("host CustomURL = %q", got)
	}
	if got := findRow(afterMetaSet, "ctr-guest-meta").CustomURL; got != "https://guest.example" {
		t.Fatalf("guest CustomURL = %q", got)
	}
	if got := findRow(afterMetaSet, "ctr-docker-meta").CustomURL; got != "https://docker.example" {
		t.Fatalf("docker CustomURL = %q", got)
	}

	if err := hostStore.Delete("host-1"); err != nil {
		t.Fatalf("hostStore.Delete: %v", err)
	}
	if err := guestStore.Delete(guestKey); err != nil {
		t.Fatalf("guestStore.Delete: %v", err)
	}
	if err := dockerStore.Delete(dockerKey); err != nil {
		t.Fatalf("dockerStore.Delete: %v", err)
	}
	afterMetaDel := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(59 * time.Second) })
	if got := findRow(afterMetaDel, "host-1").CustomURL; got != "" {
		t.Fatalf("expected cleared host CustomURL, got %q", got)
	}
	if got := findRow(afterMetaDel, "ctr-guest-meta").CustomURL; got != "" {
		t.Fatalf("expected cleared guest CustomURL, got %q", got)
	}
	if got := findRow(afterMetaDel, "ctr-docker-meta").CustomURL; got != "" {
		t.Fatalf("expected cleared docker CustomURL, got %q", got)
	}

	// 2. Minute rollover (59s -> 61s) and active alerts update Health on cache hit.
	at59 := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(59 * time.Second) })
	at61 := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	if string(findRow(at59, "host-1").Health) == string(findRow(at61, "host-1").Health) {
		t.Fatalf("expected stale health detail rollover between 59s and 61s, got %s", string(at61.Resources[0].Health))
	}

	alertSnapshot := snapshot
	alertSnapshot.ActiveAlerts = []models.Alert{{ID: "alert-1", ResourceID: "host-1", Level: "critical", Type: "cpu"}}
	withAlert := m.buildBroadcastFrontendStateFromSnapshotWithClock(alertSnapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	if !json.Valid(findRow(withAlert, "host-1").Health) || string(findRow(withAlert, "host-1").Health) == string(findRow(at61, "host-1").Health) {
		t.Fatalf("expected health verdict update on snapshot ActiveAlerts change")
	}

	// 3. Dynamic SetBroadcastActionAvailability works across cache hits.
	m.SetBroadcastActionAvailability(func(orgID string, rows []unifiedresources.Resource) {
		for i := range rows {
			if rows[i].ID == "host-1" || rows[i].ID == unifiedresources.CanonicalResourceID("host-1") {
				rows[i].ActionReadiness = []unifiedresources.ResourceActionReadiness{{Name: "reboot", ReasonCode: "agent_offline"}}
			}
		}
	})
	withRefusal := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	hostWithRefusal := findRow(withRefusal, "host-1")
	if hostWithRefusal.ActionReadinessRef == "" || len(withRefusal.ActionReadinessCatalog[hostWithRefusal.ActionReadinessRef]) == 0 {
		t.Fatalf("expected dynamic ActionReadinessRef on cache hit")
	}

	m.SetBroadcastActionAvailability(nil)
	withoutRefusal := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	if hostWithoutRefusal := findRow(withoutRefusal, "host-1"); hostWithoutRefusal.ActionReadinessRef != "" {
		t.Fatalf("expected cleared ActionReadinessRef, got %q", hostWithoutRefusal.ActionReadinessRef)
	}

	// 4. Snapshot Removed* changes invalidate cache and update ConnectedInfrastructure.
	removedSnap := snapshot
	removedSnap.RemovedHostAgents = []models.RemovedHostAgent{{ID: "rem-agent", Hostname: "rem-host", RemovedAt: baseTime}}
	afterRemovedHost := m.buildBroadcastFrontendStateFromSnapshotWithClock(removedSnap, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	if len(afterRemovedHost.ConnectedInfrastructure) <= len(withoutRefusal.ConnectedInfrastructure) {
		t.Fatalf("expected RemovedHostAgents to add ignored infrastructure entry")
	}

	// 5. Mutating returned slices/maps must not poison subsequent cache hits.
	beforeMutate := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	beforeJSON, _ := json.Marshal(beforeMutate)
	for i := range beforeMutate.Resources {
		if len(beforeMutate.Resources[i].Tags) > 0 {
			beforeMutate.Resources[i].Tags[0] = "MUTATED"
		}
		beforeMutate.Resources[i].CustomURL = "https://mutated.invalid"
	}
	for k := range beforeMutate.CapabilityCatalog {
		beforeMutate.CapabilityCatalog[k] = json.RawMessage(`"mutated"`)
	}
	if len(beforeMutate.ConnectedInfrastructure) > 0 && len(beforeMutate.ConnectedInfrastructure[0].Surfaces) > 0 {
		beforeMutate.ConnectedInfrastructure[0].Surfaces[0].Label = "MUTATED"
	}
	afterMutate := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(61 * time.Second) })
	afterJSON, _ := json.Marshal(afterMutate)
	if string(afterJSON) != string(beforeJSON) {
		t.Fatalf("caller mutation poisoned subsequent cache hit")
	}
}

func TestBroadcastProjectionCachePeekSkipsRegistryList(t *testing.T) {
	graph := projectionFixtureGraph(t)
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }

	rr := projectionFixtureRegistry(graph)
	adapter := unifiedresources.NewMonitorAdapter(rr)
	store := &broadcastProjectionCountingStore{MonitorAdapter: adapter}
	m := &Monitor{resourceStore: store}

	// Cold miss lists registry once.
	_ = m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	if store.reads != 1 {
		t.Fatalf("cold reads = %d, want 1", store.reads)
	}

	// Repeated identical broadcast hits PeekReadGenerationAndStaleThresholds without listing.
	store.reads = 0
	_ = m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	if store.reads != 0 {
		t.Fatalf("cache hit reads = %d, want 0 (Peek should skip ListReadOnlyWithMetricsTargets)", store.reads)
	}

	// Dirty mutation must still miss and re-list once.
	changed := rr.List()[0]
	changed.Tags = []string{"peek-invalidated"}
	rr.IngestResources([]unifiedresources.Resource{changed})
	got := m.buildBroadcastFrontendStateFromSnapshotWithClock(graph.State, m.mockModeFence.begin(), clock)
	if store.reads != 1 {
		t.Fatalf("dirty miss reads = %d, want 1", store.reads)
	}
	found := false
	for _, r := range got.Resources {
		if r.ID == changed.ID && len(r.Tags) == 1 && r.Tags[0] == "peek-invalidated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected updated tag after Peek invalidation on %s", changed.ID)
	}
}

func TestBroadcastProjectionCacheClockBackupStalenessAndSliceSlabIsolation(t *testing.T) {
	previousMock := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() {
		mustSetMockEnabled(t, previousMock)
	})

	baseTime := time.Now().UTC().Truncate(time.Second)
	vm := models.VM{
		ID:         "pve-backup:pve-1:101",
		VMID:       101,
		Name:       "vm-backup",
		Node:       "pve-1",
		Instance:   "pve-backup",
		Type:       "qemu",
		Status:     "running",
		Tags:       []string{"tag-a"},
		LastSeen:   baseTime,
		LastBackup: baseTime.Add(-7*24*time.Hour + time.Minute),
	}
	vmSecond := models.VM{
		ID:       "pve-backup:pve-1:102",
		VMID:     102,
		Name:     "vm-clean",
		Node:     "pve-1",
		Instance: "pve-backup",
		Type:     "qemu",
		Status:   "running",
		Tags:     []string{"tag-b"},
		LastSeen: baseTime,
	}
	snapshot := models.StateSnapshot{
		VMs:        []models.VM{vm, vmSecond},
		LastUpdate: baseTime,
	}
	rr := unifiedresources.NewRegistry(nil)
	rr.IngestSnapshot(snapshot)
	m := &Monitor{resourceStore: unifiedresources.NewMonitorAdapter(rr)}

	first := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime })
	var vmHealthBefore unifiedresources.ResourceHealth
	for i := range first.Resources {
		if len(first.Resources[i].Tags) > 0 {
			first.Resources[i].Tags = append(first.Resources[i].Tags, "APPENDED")
		}
		if len(first.Resources[i].Sources) > 0 {
			first.Resources[i].Sources = append(first.Resources[i].Sources, "APPENDED")
		}
		if first.Resources[i].Name == "vm-backup" {
			_ = json.Unmarshal(first.Resources[i].Health, &vmHealthBefore)
		}
	}
	if vmHealthBefore.Verdict != unifiedresources.HealthOK {
		t.Fatalf("initial vm-backup health = %+v, want ok", vmHealthBefore)
	}

	// Crossing 7d triggers backup_stale on cache hit despite empty alerts, and
	// appended Tags/Sources on first state must not leak into subsequent hits.
	afterWeek := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return baseTime.Add(2 * time.Minute) })
	var vmHealthAfter unifiedresources.ResourceHealth
	for _, row := range afterWeek.Resources {
		if len(row.Tags) != 1 || row.Tags[0] == "APPENDED" {
			t.Fatalf("slice append leaked into row %s Tags=%v", row.ID, row.Tags)
		}
		for _, src := range row.Sources {
			if src == "APPENDED" {
				t.Fatalf("slice append leaked into row %s Sources=%v", row.ID, row.Sources)
			}
		}
		if row.Name == "vm-backup" {
			_ = json.Unmarshal(row.Health, &vmHealthAfter)
		}
	}
	if vmHealthAfter.Verdict != unifiedresources.HealthOK || len(vmHealthAfter.Reasons) == 0 || vmHealthAfter.Reasons[0].Code != "backup_stale" {
		t.Fatalf("post-threshold vm-backup health = %+v, want ok/backup_stale", vmHealthAfter)
	}
}

// The live state pushed to browsers must bind an alert to its owner on a cold
// build and on a cache hit, where only the health is evaluated again.
func TestBroadcastHealthBindsDockerServiceAlertOwner(t *testing.T) {
	previousMock := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	t.Cleanup(func() { mustSetMockEnabled(t, previousMock) })

	now := time.Now().UTC().Truncate(time.Second)
	const serviceID = "x7k2m9q4w1e8r5t3y6u0i2o4p"
	snapshot := models.StateSnapshot{
		DockerHosts: []models.DockerHost{{
			ID: "dh-7f3a", Hostname: "swarm", Status: "online", LastSeen: now,
			Swarm:    &models.DockerSwarmInfo{NodeID: "n1", NodeRole: "manager", LocalState: "active", ControlAvailable: true, ClusterID: "swarm-1"},
			Services: []models.DockerService{{ID: serviceID, Name: "web"}},
		}},
		LastUpdate: now,
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	m := &Monitor{resourceStore: unifiedresources.NewMonitorAdapter(registry)}
	verdicts := func(alerts []models.Alert) map[string]unifiedresources.ResourceHealthVerdict {
		t.Helper()
		snapshot.ActiveAlerts = alerts
		state := m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, m.mockModeFence.begin(), func() time.Time { return now })
		out := map[string]unifiedresources.ResourceHealthVerdict{}
		for _, row := range state.Resources {
			var health unifiedresources.ResourceHealth
			if err := json.Unmarshal(row.Health, &health); err != nil {
				t.Fatalf("health of %s: %v", row.Name, err)
			}
			out[row.Name] = health.Verdict
		}
		return out
	}
	alert := []models.Alert{{ID: "a", ResourceID: "docker:dh-7f3a/service/" + serviceID, Level: "critical", Type: "docker-service-health"}}
	for _, stage := range []struct {
		name   string
		alerts []models.Alert
	}{{"cold", alert}, {"cached", alert}, {"cleared", nil}, {"raised on a warm cache", alert}} {
		got := verdicts(stage.alerts)
		if critical := got["web"] == unifiedresources.HealthCritical; critical != (len(stage.alerts) > 0) {
			t.Fatalf("%s: service verdict = %q", stage.name, got["web"])
		}
		if got["swarm"] == unifiedresources.HealthCritical {
			t.Fatalf("%s: the service alert marked its host", stage.name)
		}
	}
}
