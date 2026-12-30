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

func TestPVEDisableGuestAgentReadsCRUD(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{
				Name:                   "quiet-pve",
				Host:                   "https://192.168.50.20:8006",
				TokenName:              "pulse@pve!monitor",
				TokenValue:             "synthetic-secret",
				DisableGuestAgentReads: false,
			},
		},
	}
	h := newTestConfigHandlers(t, cfg)

	// Default is false.
	nodes := h.GetAllNodesForAPI(context.Background())
	if len(nodes) != 1 || nodes[0].DisableGuestAgentReads {
		t.Fatalf("expected initial DisableGuestAgentReads=false, got %+v", nodes)
	}

	// Enable via PUT /api/config/nodes/pve-0.
	enableBody, err := json.Marshal(map[string]any{
		"disableGuestAgentReads": true,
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
	if !cfg.PVEInstances[0].DisableGuestAgentReads {
		t.Fatal("expected DisableGuestAgentReads=true after enable update")
	}
	nodes = h.GetAllNodesForAPI(context.Background())
	if !nodes[0].DisableGuestAgentReads {
		t.Fatalf("GetAllNodesForAPI() DisableGuestAgentReads = false, want true")
	}

	// Omitting disableGuestAgentReads on a subsequent PUT preserves true.
	preserveBody, err := json.Marshal(map[string]any{
		"name": "quiet-pve-renamed",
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
	if !cfg.PVEInstances[0].DisableGuestAgentReads {
		t.Fatal("omitted disableGuestAgentReads was not preserved")
	}

	reloaded, err := h.defaultPersistence.LoadNodesConfig()
	if err != nil || len(reloaded.PVEInstances) != 1 || !reloaded.PVEInstances[0].DisableGuestAgentReads {
		t.Fatalf("opt-out lost on reload after an unrelated PUT: %v", err)
	}

	// Explicitly setting disableGuestAgentReads=false resumes guest reads.
	disableBody, err := json.Marshal(map[string]any{
		"disableGuestAgentReads": false,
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
	if cfg.PVEInstances[0].DisableGuestAgentReads {
		t.Fatal("expected DisableGuestAgentReads=false after explicit disable")
	}
	nodes = h.GetAllNodesForAPI(context.Background())
	if nodes[0].DisableGuestAgentReads {
		t.Fatal("GetAllNodesForAPI() DisableGuestAgentReads = true, want false")
	}
}
