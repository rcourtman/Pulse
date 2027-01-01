package resourceapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func queryValuesHandler(t *testing.T) *QueryService {
	t.Helper()
	now := time.Now().UTC()
	h := NewQueryService(&config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceStateProvider{snapshot: models.StateSnapshot{
		Nodes: []models.Node{{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: "online", LastSeen: now}},
		VMs: []models.VM{
			{ID: "lab-pve1-102", VMID: 102, Name: "web-b", Node: "pve1", Instance: "lab", Status: "running", LastSeen: now},
			{ID: "lab-pve1-101", VMID: 101, Name: "web-a", Node: "pve1", Instance: "lab", Status: "running", LastSeen: now},
			{ID: "lab-pve1-103", VMID: 103, Name: "web-c", Node: "pve1", Instance: "lab", Status: "stopped", LastSeen: now},
		},
	}})
	return h
}

func serveResources(h *QueryService, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	route, _, _ := strings.Cut(path, "?")
	switch route {
	case "/api/resources":
		h.HandleListResources(rec, req)
	case "/api/resources/storage-summary":
		h.HandleStorageSummary(rec, req)
	case "/api/resources/storage-incidents":
		h.HandleStorageIncidents(rec, req)
	default:
		h.HandleResourceRoutes(rec, req)
	}
	return rec
}

func TestListQueryRejectsValuesItCannotHonor(t *testing.T) {
	h := queryValuesHandler(t)
	for _, route := range []string{"/api/resources", "/api/resources/storage-summary", "/api/resources/storage-incidents"} {
		for query, want := range map[string]string{
			"type=bogus":            "type",
			"status=running":        "status",
			"status=online,running": "running",
			"source=bogus":          "source",
			"excludeSource=bogus":   "excludeSource",
			"sort=cpu":              "sort",
			"order=up":              "order",
		} {
			rec := serveResources(h, route+"?"+query)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s?%s = %d %q, want 400 naming %q", route, query, rec.Code, rec.Body, want)
			}
		}
		for _, query := range []string{"", "status=&source=&sort=&order=", "status=Online,offline&source=proxmox&excludeSource=vmware-vsphere&sort=lastSeen&order=DESC"} {
			if rec := serveResources(h, route+"?"+query); rec.Code != http.StatusOK {
				t.Errorf("%s?%s = %d %q, want 200", route, query, rec.Code, rec.Body)
			}
		}
	}
}

func TestListPageFarPastTheEndIsEmpty(t *testing.T) {
	h := queryValuesHandler(t)
	// The last one wraps (page-1)*limit around to a small positive offset.
	for _, page := range []string{"5", "9223372036854775807", "92233720368547760", "184467440737095518"} {
		rec := serveResources(h, "/api/resources?limit=100&page="+page)
		var body ResourcesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("page %s = %d, %v", page, rec.Code, err)
		}
		if len(body.Data) != 0 || body.Meta.Total != 4 || body.Meta.TotalPages != 1 {
			t.Errorf("page %s returned %d rows, meta %+v", page, len(body.Data), body.Meta)
		}
	}
	if start, end, _ := paginateBounds(4, 2, 3); start != 3 || end != 4 {
		t.Errorf("last partial page = [%d:%d], want [3:4]", start, end)
	}
}

func TestSubresourcesAcceptTheReferencesDetailAccepts(t *testing.T) {
	h := queryValuesHandler(t)
	var node struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(serveResources(h, "/api/resources/lab-pve1").Body.Bytes(), &node); err != nil || node.ID == "" {
		t.Fatalf("read node by provider ID: %v", err)
	}

	var byID string
	for _, ref := range []string{node.ID, "lab-pve1"} {
		rec := serveResources(h, "/api/resources/"+ref+"/children")
		var body struct {
			Count int `json:"count"`
			Data  []struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprint(body.Count, body.Data)
		if got != "3 [{web-a} {web-b} {web-c}]" {
			t.Errorf("children of %s = %s", ref, got)
		}
		facets := serveResources(h, "/api/resources/"+ref+"/facets")
		if byID == "" {
			byID = facets.Body.String()
		}
		if facets.Code != http.StatusOK || facets.Body.String() != byID {
			t.Errorf("facets of %s = %d %s", ref, facets.Code, facets.Body)
		}
		if metrics := serveResources(h, "/api/resources/"+ref+"/metrics"); metrics.Code != http.StatusOK {
			t.Errorf("metrics of %s = %d", ref, metrics.Code)
		}
	}

	for _, suffix := range []string{"children", "facets", "metrics"} {
		if rec := serveResources(h, "/api/resources/nope/"+suffix); rec.Code != http.StatusNotFound {
			t.Errorf("%s of an unknown resource = %d, want 404", suffix, rec.Code)
		}
	}
}

func TestEmptyResourceCollectionsAreArrays(t *testing.T) {
	h := queryValuesHandler(t)
	future := "since=2099-01-01T00:00:00Z"
	for path, want := range map[string]string{
		"/api/resources/timeline?" + future:              `"recentChanges":[]`,
		"/api/resources/lab-pve1/timeline?" + future:     `"recentChanges":[]`,
		"/api/resources/lab-pve1/facets?" + future:       `"recentChanges":[]`,
		"/api/resources/lab-pve1-101/children?" + future: `"data":[]`,
	} {
		if rec := serveResources(h, path); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s = %d %s, want %s", path, rec.Code, rec.Body, want)
		}
	}
}
