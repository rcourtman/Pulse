package resourceapi

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func reuseTestSnapshot(at time.Time, names ...string) models.StateSnapshot {
	snapshot := models.StateSnapshot{LastUpdate: at, Nodes: []models.Node{{ID: "pve1:pve-a", Name: "pve-a", Instance: "pve1", Status: "online", LastSeen: at}}}
	for i, name := range names {
		snapshot.VMs = append(snapshot.VMs, models.VM{ID: "pve1:pve-a:" + name, VMID: 100 + i, Name: name, Node: "pve-a", Instance: "pve1",
			Status: "running", Type: "qemu", Tags: []string{"prod"}, LastSeen: at})
	}
	return snapshot
}

func getResourcePath(t *testing.T, h *QueryService, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if req.URL.Path == "/api/resources" {
		h.HandleListResources(rec, req)
	} else {
		h.HandleResourceRoutes(rec, req)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("%s: status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// slowCountingRecords is read once by every registry build.
type slowCountingRecords struct{ builds atomic.Int32 }

func (p *slowCountingRecords) GetCurrentRecords() []unified.IngestRecord {
	p.builds.Add(1)
	time.Sleep(50 * time.Millisecond)
	return nil
}

func TestPagesRequestedTogetherShareOneRegistryBuild(t *testing.T) {
	t.Parallel()
	h := NewQueryService(&config.Config{DataPath: t.TempDir()})
	defer func() { _ = h.CloseStores() }()
	h.SetStateProvider(&resourceStateProvider{snapshot: reuseTestSnapshot(time.Now().UTC(), "a", "b", "c")})
	records := &slowCountingRecords{}
	h.SetSupplementalRecordsProvider(unified.SourceTrueNAS, records)

	bodies := make([]string, 8)
	var pages sync.WaitGroup
	for i := range bodies {
		pages.Add(1)
		go func() {
			defer pages.Done()
			bodies[i] = getResourcePath(t, h, "/api/resources?limit=2")
		}()
	}
	pages.Wait()
	if got := records.builds.Load(); got != 1 {
		t.Fatalf("eight pages of one generation built the registry %d times, want 1", got)
	}
	for i := range bodies {
		if len(bodies[i]) == 0 || bodies[i] == "null\n" {
			t.Fatalf("page %d is empty", i)
		}
	}
}

// versionedSeedProvider is a live, provenance-aware state provider that can
// answer for its version alone.
type versionedSeedProvider struct {
	resourceUnifiedSeedProvider
	thresholds map[unified.DataSource]time.Duration
	unknown    bool
	snapshots  int
}

func (p *versionedSeedProvider) UnifiedResourceSnapshotWithStaleThresholdsAndProvenance() ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration, bool) {
	p.snapshots++
	resources, at := p.UnifiedResourceSnapshot()
	return resources, at, p.thresholds, false
}

func (p *versionedSeedProvider) UnifiedResourceSnapshotVersion() (time.Time, map[unified.DataSource]time.Duration, bool) {
	return p.snapshot.LastUpdate, p.thresholds, !p.unknown
}

func TestRegistryReusesAGenerationByVersionAndRebuildsWhenItMoves(t *testing.T) {
	now := time.Now().UTC()
	vm := func(name string) unified.Resource {
		return unified.Resource{ID: "vm-" + name, Name: name, Type: unified.ResourceTypeVM, Status: unified.StatusOnline, LastSeen: now, Sources: []unified.DataSource{unified.SourceProxmox}}
	}
	provider := &versionedSeedProvider{}
	provider.snapshot.LastUpdate = now
	provider.resources = []unified.Resource{vm("a")}
	h := NewQueryService(&config.Config{DataPath: t.TempDir()})
	defer func() { _ = h.CloseStores() }()
	h.SetStateProvider(provider)

	build := func() *unified.ResourceRegistry {
		t.Helper()
		registry, provenance, err := h.BuildRegistryWithProvenance("default")
		if err != nil {
			t.Fatal(err)
		}
		if !provenance.LiveTelemetryEligible() {
			t.Fatalf("provenance = %+v, want a verified live registry", provenance)
		}
		return registry
	}
	first := build()
	if again := build(); again != first || provider.snapshots != 1 {
		t.Fatalf("an unchanged version copied the estate %d times (same registry: %t), want 1", provider.snapshots, again == first)
	}

	provider.resources = append(provider.resources, vm("b"))
	provider.snapshot.LastUpdate = now.Add(time.Second)
	second := build()
	if second == first || len(second.List()) != 2 {
		t.Fatal("a newer version was answered from the old registry")
	}

	provider.thresholds = map[unified.DataSource]time.Duration{unified.SourceProxmox: time.Hour}
	third := build()
	if third == second {
		t.Fatal("changed stale thresholds were answered from the old registry")
	}

	// When the version is not known, only the snapshot decides.
	provider.unknown = true
	before := provider.snapshots
	if build() != third || provider.snapshots != before+1 {
		t.Fatal("an unknown version did not fall back to one full snapshot")
	}
	provider.unknown = false
	h.SetStateProvider(provider)
	if build() == third {
		t.Fatal("a replaced state provider was answered from the old registry")
	}
}

func TestResourceDetailFromSharedListMatchesAFreshRegistry(t *testing.T) {
	t.Parallel()
	snapshot := reuseTestSnapshot(time.Now().UTC(), "a", "b", "c")
	newService := func() *QueryService {
		h := NewQueryService(&config.Config{DataPath: t.TempDir()})
		t.Cleanup(func() { _ = h.CloseStores() })
		h.SetStateProvider(&resourceStateProvider{snapshot: snapshot})
		return h
	}
	// updatedAt is when the registry was built, so it differs between services.
	builtAt := regexp.MustCompile(`"updatedAt":"[^"]*"`)
	detail := func(h *QueryService, path string) string {
		return builtAt.ReplaceAllString(getResourcePath(t, h, path), `"updatedAt":""`)
	}
	h := newService()
	resources, _, err := h.sharedPresentationResources("default")
	if err != nil || len(resources) != 4 {
		t.Fatalf("resources = %d, err = %v, want 4", len(resources), err)
	}
	for _, resource := range resources {
		path := "/api/resources/" + resource.ID
		want := detail(newService(), path)
		getResourcePath(t, h, "/api/resources")
		if first, second := detail(h, path), detail(h, path); first != want || second != want {
			t.Errorf("%s: shared detail differs\nfresh:  %s\nfirst:  %s\nsecond: %s", path, want, first, second)
		}
	}
}
