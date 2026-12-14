package resourceapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type activeAlertsCountingProvider struct {
	resourceUnifiedSeedProvider
	readCalls       int
	activeAlertCall int
}

func (p *activeAlertsCountingProvider) ReadSnapshot() models.StateSnapshot {
	p.readCalls++
	return p.snapshot
}

func (p *activeAlertsCountingProvider) ActiveAlertsSnapshot() []models.Alert {
	p.activeAlertCall++
	return p.snapshot.ActiveAlerts
}

func TestHandleListResourcesMatchesApplyFiltersSortingPaginateReference(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	provider := &resourceStateProvider{
		snapshot: models.StateSnapshot{
			LastUpdate: now,
			Nodes: []models.Node{
				{ID: "pve1:pve-b", Name: "pve-b", Instance: "pve1", Status: "online"},
				{ID: "pve1:pve-a", Name: "pve-a", Instance: "pve1", Status: "offline"},
			},
			VMs: []models.VM{
				{ID: "pve1:pve-a:102", VMID: 102, Name: "web-beta", Node: "pve-a", Instance: "pve1", Status: "running", Type: "qemu", Tags: []string{"prod", "web"}, LastSeen: now.Add(-2 * time.Minute)},
				{ID: "pve1:pve-b:101", VMID: 101, Name: "web-alpha", Node: "pve-b", Instance: "pve1", Status: "stopped", Type: "qemu", Tags: []string{"prod"}, LastSeen: now.Add(-1 * time.Minute)},
				{ID: "pve1:pve-a:103", VMID: 103, Name: "db-gamma", Node: "pve-a", Instance: "pve1", Status: "running", Type: "qemu", Tags: []string{"db"}, LastSeen: now.Add(-5 * time.Minute)},
			},
			Containers: []models.Container{
				{ID: "pve1:pve-a:201", VMID: 201, Name: "cache-01", Node: "pve-a", Instance: "pve1", Status: "running", Type: "lxc", Tags: []string{"prod"}, LastSeen: now.Add(-3 * time.Minute)},
			},
			ActiveAlerts: []models.Alert{
				{ResourceID: "vm:pve1:102", Level: "warning", Type: "cpu"},
			},
		},
	}

	h := NewQueryService(&config.Config{DataPath: t.TempDir()})
	defer func() { _ = h.CloseStores() }()
	h.SetStateProvider(provider)

	allShared, _, err := h.sharedPresentationResources("default")
	if err != nil {
		t.Fatalf("sharedPresentationResources: %v", err)
	}

	queries := []string{
		"/api/resources",
		"/api/resources?page=1&limit=2",
		"/api/resources?page=2&limit=2",
		"/api/resources?page=10&limit=2",
		"/api/resources?type=vm",
		"/api/resources?type=vm&sort=lastSeen&order=desc",
		"/api/resources?sort=status&order=asc",
		"/api/resources?sort=type&order=desc&limit=3",
		"/api/resources?sort=cpu&order=desc",
		"/api/resources?q=web&tags=prod",
		"/api/resources?status=running&source=proxmox",
	}

	for _, targetURL := range queries {
		req := httptest.NewRequest(http.MethodGet, targetURL, nil)
		rec := httptest.NewRecorder()
		h.HandleListResources(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", targetURL, rec.Code, rec.Body.String())
		}
		var got ResourcesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: unmarshal: %v", targetURL, err)
		}

		filters := parseListFilters(httptest.NewRequest(http.MethodGet, targetURL, nil))
		refFiltered := applyFilters(allShared, filters)
		applySorting(refFiltered, filters.sortField, filters.sortOrder)
		refPaged, refMeta := paginate(refFiltered, filters.page, filters.limit)
		applyResourceContractTypes(refPaged)

		if !reflect.DeepEqual(got.Meta, refMeta) {
			t.Fatalf("%s: meta mismatch got=%+v want=%+v", targetURL, got.Meta, refMeta)
		}
		gotIDs := make([]string, len(got.Data))
		for i, item := range got.Data {
			gotIDs[i] = item.ID
		}
		wantIDs := make([]string, len(refPaged))
		for i, item := range refPaged {
			wantIDs[i] = item.ID
		}
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("%s: order/page mismatch got=%v want=%v", targetURL, gotIDs, wantIDs)
		}

		facetFilters := filters
		facetFilters.types = nil
		wantFacets := buildResourceListFacets(allShared, facetFilters)
		if !reflect.DeepEqual(got.Facets, wantFacets) {
			t.Fatalf("%s: facets mismatch got=%+v want=%+v", targetURL, got.Facets, wantFacets)
		}
	}
}

func TestHandleListResourcesActiveAlertsProviderParityAndCacheIsolation(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	resources := []unified.Resource{
		{ID: "vm-01", Name: "alpha", Type: unified.ResourceTypeVM, Status: unified.StatusOnline, LastSeen: now, Sources: []unified.DataSource{unified.SourceProxmox}},
		{ID: "agent-01", Name: "beta", Type: unified.ResourceTypeAgent, Status: unified.StatusOnline, LastSeen: now, Sources: []unified.DataSource{unified.SourceAgent}},
	}

	fastProvider := &activeAlertsCountingProvider{
		resourceUnifiedSeedProvider: resourceUnifiedSeedProvider{
			snapshot:  models.StateSnapshot{LastUpdate: now},
			resources: resources,
		},
	}
	legacyProvider := &pageWorkProvider{
		resourceUnifiedSeedProvider: resourceUnifiedSeedProvider{
			snapshot:  models.StateSnapshot{LastUpdate: now},
			resources: resources,
		},
	}

	hFast := NewQueryService(&config.Config{DataPath: t.TempDir()})
	defer func() { _ = hFast.CloseStores() }()
	hFast.SetStateProvider(fastProvider)

	hLegacy := NewQueryService(&config.Config{DataPath: t.TempDir()})
	defer func() { _ = hLegacy.CloseStores() }()
	hLegacy.SetStateProvider(legacyProvider)

	getResp := func(h *QueryService, path string) ResourcesResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		h.HandleListResources(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		var resp ResourcesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Warm the registry cache.
	_ = getResp(hFast, "/api/resources")
	_ = getResp(hLegacy, "/api/resources")
	readsBefore := fastProvider.readCalls
	alertsBefore := fastProvider.activeAlertCall

	// Subsequent cached requests must use ActiveAlertsSnapshot without full ReadSnapshot().
	for _, alertList := range [][]models.Alert{
		nil,
		{{ResourceID: "vm-01", Level: "critical", Type: "cpu"}},
	} {
		fastProvider.snapshot.ActiveAlerts = alertList
		legacyProvider.snapshot.ActiveAlerts = alertList
		gotFast := getResp(hFast, fmt.Sprintf("/api/resources?type=vm"))
		gotLegacy := getResp(hLegacy, fmt.Sprintf("/api/resources?type=vm"))
		if !reflect.DeepEqual(gotFast.Data[0].Health, gotLegacy.Data[0].Health) {
			t.Fatalf("health verdict mismatch between ActiveAlertsProvider and fallback: fast=%+v legacy=%+v", gotFast.Data[0].Health, gotLegacy.Data[0].Health)
		}
	}

	if fastProvider.readCalls != readsBefore {
		t.Fatalf("expected ActiveAlertsProvider to skip ReadSnapshot on cached list requests (readsBefore=%d, now=%d)", readsBefore, fastProvider.readCalls)
	}
	if fastProvider.activeAlertCall != alertsBefore+2 {
		t.Fatalf("expected 2 ActiveAlertsSnapshot calls, got %d", fastProvider.activeAlertCall-alertsBefore)
	}

	// Verify cached unfilteredFacets returns isolated ByType maps.
	allRes, reg, err := hFast.sharedPresentationResources("default")
	if err != nil {
		t.Fatal(err)
	}
	f1 := hFast.sharedUnfilteredResourceListFacets("default", reg, allRes)
	f1.ByType[unified.ResourceTypeVM] = 999
	f2 := hFast.sharedUnfilteredResourceListFacets("default", reg, allRes)
	if f2.ByType[unified.ResourceTypeVM] != 1 {
		t.Fatalf("mutated cached unfilteredFacets: got %d, want 1", f2.ByType[unified.ResourceTypeVM])
	}
}
