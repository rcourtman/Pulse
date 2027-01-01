package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A connection change that could not be saved must not stay in the running
// server: it would work until the next restart and then be gone, and a second
// try at adding it would be refused as a duplicate.
func TestFailedNodeSaveLeavesRunningConnectionsUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, method, path string
		body               map[string]any
	}{
		{"add pve", http.MethodPost, "/api/config/nodes", map[string]any{"type": "pve", "name": "test-new", "host": "https://192.168.77.9:8006", "tokenName": "a@pve!b", "tokenValue": "c"}},
		{"add pbs", http.MethodPost, "/api/config/nodes", map[string]any{"type": "pbs", "name": "test-new", "host": "https://192.168.77.9:8007", "tokenName": "a@pbs!b", "tokenValue": "c"}},
		{"add pmg", http.MethodPost, "/api/config/nodes", map[string]any{"type": "pmg", "name": "test-new", "host": "https://192.168.77.9:8006", "tokenName": "a@pmg!b", "tokenValue": "c"}},
		{"edit pve", http.MethodPut, "/api/config/nodes/pve-0", map[string]any{"name": "renamed"}},
		{"edit pbs", http.MethodPut, "/api/config/nodes/pbs-0", map[string]any{"name": "renamed"}},
		{"edit pmg", http.MethodPut, "/api/config/nodes/pmg-0", map[string]any{"name": "renamed"}},
		{"delete pve", http.MethodDelete, "/api/config/nodes/pve-0", nil},
		{"delete pbs", http.MethodDelete, "/api/config/nodes/pbs-0", nil},
		{"delete pmg", http.MethodDelete, "/api/config/nodes/pmg-0", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{
				DataPath:     dir,
				ConfigPath:   dir,
				PVEInstances: []config.PVEInstance{{Name: "one", Host: "https://192.168.77.1:8006", TokenName: "a@pve!b", TokenValue: "c"}, {Name: "two", Host: "https://192.168.77.2:8006", TokenName: "a@pve!b", TokenValue: "c"}},
				PBSInstances: []config.PBSInstance{{Name: "one", Host: "https://192.168.77.3:8007", TokenName: "a@pbs!b", TokenValue: "c"}},
				PMGInstances: []config.PMGInstance{{Name: "one", Host: "https://192.168.77.4:8006", TokenName: "a@pmg!b", TokenValue: "c"}},
			}
			handler := newTestConfigHandlers(t, cfg)
			if err := handler.getPersistence(t.Context()).SaveNodesConfig(cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances); err != nil {
				t.Fatal(err)
			}
			before, err := json.Marshal([]any{cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances})
			if err != nil {
				t.Fatal(err)
			}
			// Without its key file Pulse refuses to write encrypted settings.
			if err := os.Remove(dir + "/.encryption.key"); err != nil {
				t.Fatal(err)
			}

			body, _ := json.Marshal(tc.body)
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewReader(body))
			w := httptest.NewRecorder()
			switch tc.method {
			case http.MethodPost:
				handler.HandleAddNode(w, req)
			case http.MethodPut:
				handler.HandleUpdateNode(w, req)
			default:
				handler.HandleDeleteNode(w, req)
			}
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500: %s", w.Code, w.Body)
			}
			after, err := json.Marshal([]any{cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("running connections changed although the save failed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}
