package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A person who leaves the page while the checks run must not leave failed
// checks in the result that the next person gets from the cache.
func TestDiagnosticsOutliveTheCallerThatStartedThem(t *testing.T) {
	diagnosticsCacheMu.Lock()
	previous := diagnosticsCache
	diagnosticsCache = map[string]cachedDiagnosticsEntry{}
	diagnosticsCacheMu.Unlock()
	t.Cleanup(func() {
		diagnosticsCacheMu.Lock()
		diagnosticsCache = previous
		diagnosticsCacheMu.Unlock()
	})

	server := newProxmoxTestServer(t, map[string]proxmoxTestResponse{
		"/api2/json/nodes": {body: `{"data":[{"node":"pve1","status":"online"}]}`},
		"/api2/json/cluster/status": {body: `{"data":[
			{"type":"node","id":"node/pve1","name":"pve1","nodeid":0,"ip":"192.0.2.1","local":1,"online":1,"level":""}]}`},
	})
	t.Cleanup(server.Close)
	router := &Router{config: &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{{
		Name: "lab", Host: server.URL, TokenName: "user@pam!token", TokenValue: "secret",
	}}}, monitor: newMonitorForDiagnostics(t, nil)}

	left, leave := context.WithCancel(context.Background())
	leave()
	request := httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil)
	router.handleDiagnostics(httptest.NewRecorder(), request.WithContext(left))

	rec := httptest.NewRecorder()
	router.handleDiagnostics(rec, httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil))
	var diag DiagnosticsInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &diag); err != nil {
		t.Fatalf("decode diagnostics: %v", err)
	}
	if len(diag.Nodes) != 1 || !diag.Nodes[0].Connected {
		t.Fatalf("a reachable connection is reported as failed: %+v", diag.Nodes)
	}
}
