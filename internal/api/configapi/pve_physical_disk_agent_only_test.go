package configapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPVEPhysicalDiskAgentOnlyCRUD(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{
				Name:                  "standby-pve",
				Host:                  "https://192.168.50.20:8006",
				TokenName:             "pulse@pve!monitor",
				TokenValue:            "synthetic-secret",
				PhysicalDiskAgentOnly: false,
			},
		},
	}
	h := newTestConfigHandlers(t, cfg)

	// Default is false.
	nodes := h.GetAllNodesForAPI(context.Background())
	if len(nodes) != 1 || nodes[0].PhysicalDiskAgentOnly {
		t.Fatalf("expected initial PhysicalDiskAgentOnly=false, got %+v", nodes)
	}

	// Enable via PUT /api/config/nodes/pve-0.
	enableBody, err := json.Marshal(map[string]any{
		"physicalDiskAgentOnly": true,
	})
	if err != nil {
		t.Fatalf("marshal enable update: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(enableBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(enable) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !cfg.PVEInstances[0].PhysicalDiskAgentOnly {
		t.Fatal("expected PhysicalDiskAgentOnly=true after enable update")
	}
	nodes = h.GetAllNodesForAPI(context.Background())
	if !nodes[0].PhysicalDiskAgentOnly {
		t.Fatalf("GetAllNodesForAPI() PhysicalDiskAgentOnly = false, want true")
	}

	// Omitting physicalDiskAgentOnly on a subsequent PUT preserves true.
	preserveBody, err := json.Marshal(map[string]any{
		"name": "standby-pve-renamed",
	})
	if err != nil {
		t.Fatalf("marshal preserve update: %v", err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(preserveBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(preserve) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !cfg.PVEInstances[0].PhysicalDiskAgentOnly {
		t.Fatal("omitted physicalDiskAgentOnly was not preserved")
	}

	// Explicitly setting physicalDiskAgentOnly=false disables agent-only mode.
	disableBody, err := json.Marshal(map[string]any{
		"physicalDiskAgentOnly": false,
	})
	if err != nil {
		t.Fatalf("marshal disable update: %v", err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(disableBody))
	h.HandleUpdateNode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode(disable) status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if cfg.PVEInstances[0].PhysicalDiskAgentOnly {
		t.Fatal("expected PhysicalDiskAgentOnly=false after explicit disable")
	}
	nodes = h.GetAllNodesForAPI(context.Background())
	if nodes[0].PhysicalDiskAgentOnly {
		t.Fatal("GetAllNodesForAPI() PhysicalDiskAgentOnly = true, want false")
	}
}
