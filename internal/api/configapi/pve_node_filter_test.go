package configapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPVENodeFilterCRUDAndValidation(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{
				Name:         "dept-cluster",
				Host:         "https://192.168.50.10:8006",
				TokenName:    "dept@pve!monitor",
				TokenValue:   "synthetic-secret",
				IsCluster:    true,
				ClusterName:  "multi-dept",
				IncludeNodes: []string{" pve1 ", "PVE1", "pve2"},
				ExcludeNodes: []string{"pve3"},
			},
		},
	}
	h := newTestConfigHandlers(t, cfg)

	// 1. GetAllNodesForAPI exposes normalized non-nil arrays.
	nodes := h.GetAllNodesForAPI(context.Background())
	if len(nodes) != 1 {
		t.Fatalf("GetAllNodesForAPI() count = %d, want 1", len(nodes))
	}
	if !reflect.DeepEqual(nodes[0].IncludeNodes, []string{"pve1", "pve2"}) || !reflect.DeepEqual(nodes[0].ExcludeNodes, []string{"pve3"}) {
		t.Fatalf("GetAllNodesForAPI() filters = include:%#v exclude:%#v", nodes[0].IncludeNodes, nodes[0].ExcludeNodes)
	}

	// 2. Omitting includeNodes/excludeNodes on PUT preserves existing filters.
	monitorBackups := false
	updateBody, err := json.Marshal(map[string]any{
		"name":           "dept-cluster-renamed",
		"monitorBackups": monitorBackups,
	})
	if err != nil {
		t.Fatalf("marshal preserve update: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(updateBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(preserve) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(cfg.PVEInstances[0].IncludeNodes, []string{" pve1 ", "PVE1", "pve2"}) ||
		!reflect.DeepEqual(cfg.PVEInstances[0].ExcludeNodes, []string{"pve3"}) {
		t.Fatalf("omitted filter fields were not preserved: %+v", cfg.PVEInstances[0])
	}

	// 3. Updating includeNodes/excludeNodes normalizes and persists them.
	updateBody, err = json.Marshal(map[string]any{
		"includeNodes": []string{" pve-a ", "PVE-A", "", "pve-b"},
		"excludeNodes": []string{" pve-c "},
	})
	if err != nil {
		t.Fatalf("marshal set update: %v", err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(updateBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(set) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(cfg.PVEInstances[0].IncludeNodes, []string{"pve-a", "pve-b"}) ||
		!reflect.DeepEqual(cfg.PVEInstances[0].ExcludeNodes, []string{"pve-c"}) {
		t.Fatalf("updated filters = include:%#v exclude:%#v", cfg.PVEInstances[0].IncludeNodes, cfg.PVEInstances[0].ExcludeNodes)
	}

	// 4. Rejecting invalid filter entries (including leading/trailing CR/LF or NUL before TrimSpace) returns 400 and leaves saved filters untouched.
	for _, badEntry := range []string{"pve-a\nforged", "pve-a\n", "\rpve-a", "pve-a\x00"} {
		badBody, _ := json.Marshal(map[string]any{
			"includeNodes": []string{badEntry},
		})
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(badBody))
		h.HandleUpdateNode(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("HandleUpdateNode(invalid %q) status = %d, want 400", badEntry, rec.Code)
		}
	}
	if !reflect.DeepEqual(cfg.PVEInstances[0].IncludeNodes, []string{"pve-a", "pve-b"}) {
		t.Fatalf("invalid update mutated saved IncludeNodes: %#v", cfg.PVEInstances[0].IncludeNodes)
	}

	// 5. Sending empty array / null explicitly clears filters and API still returns [] (not null).
	clearBody := []byte(`{"includeNodes":[],"excludeNodes":null}`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(clearBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(clear) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if cfg.PVEInstances[0].HasNodeFilter() {
		t.Fatalf("expected filters cleared, got include:%#v exclude:%#v", cfg.PVEInstances[0].IncludeNodes, cfg.PVEInstances[0].ExcludeNodes)
	}
	nodes = h.GetAllNodesForAPI(context.Background())
	wire, err := json.Marshal(nodes[0])
	if err != nil {
		t.Fatalf("marshal NodeResponse: %v", err)
	}
	if !strings.Contains(string(wire), `"includeNodes":[]`) || !strings.Contains(string(wire), `"excludeNodes":[]`) {
		t.Fatalf("expected non-null empty arrays in NodeResponse wire JSON, got %s", string(wire))
	}
}
