package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Hosts installed with one shared token must each fetch their own config,
// also while only some of them have reported since a Pulse restart.
func TestSharedTokenHostsFetchTheirOwnConfigAcrossRestart(t *testing.T) {
	dataPath := t.TempDir()
	const sharedRaw = "shared-config-agent-token-123.12345678"
	shared := newTokenRecord(t, sharedRaw,
		[]string{config.ScopeAgentReport, config.ScopeAgentConfigRead}, nil)
	tokens := []config.APITokenRecord{shared}
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens(tokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	report := func(name string) agentshost.Report {
		return agentshost.Report{
			Host: agentshost.HostInfo{
				ID: name + "-machine-id", MachineID: name + "-machine-id",
				Hostname: name + ".local", Platform: "linux",
			},
			Agent:     agentshost.AgentInfo{ID: name + "-agent-id", Version: "6.1.1", Type: "unified"},
			Timestamp: time.Now().UTC(),
		}
	}

	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, tokens)
	t.Cleanup(func() { runtime.stop() })

	enroll := func(name string) string {
		t.Helper()
		status, id, body := postHostRemovalLifecycleReport(t, runtime, sharedRaw, report(name))
		if status != http.StatusOK || id == "" {
			t.Fatalf("%s report status = %d: %s", name, status, body)
		}
		return id
	}
	assertConfigFor := func(stage, requestedID, wantID string) {
		t.Helper()
		rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodGet,
			"/api/agents/agent/"+requestedID+"/config", sharedRaw, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: config for %q status = %d: %s", stage, requestedID, rec.Code, rec.Body.String())
			return
		}
		var body struct {
			AgentID string `json:"agentId"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("%s: decode config: %v", stage, err)
		}
		if body.AgentID != wantID {
			t.Errorf("%s: requested config for %q, got config of %q", stage, requestedID, body.AgentID)
		}
	}

	alphaID, bravoID := enroll("alpha"), enroll("bravo")
	if alphaID == bravoID {
		t.Fatalf("both hosts registered as %q", alphaID)
	}
	assertConfigFor("both live", alphaID, alphaID)
	assertConfigFor("both live", bravoID, bravoID)
	assertConfigFor("reported agent ID", "alpha-agent-id", alphaID)
	assertConfigFor("reported agent ID", "bravo-agent-id", bravoID)

	// An ID that matches neither host must not be answered with either one's config.
	rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodGet,
		"/api/agents/agent/unknown-host/config", sharedRaw, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown host config status = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	runtime.stop()
	runtime = newHostRemovalLifecycleHTTPRuntime(t, dataPath, tokens)
	assertConfigFor("after restart, none live", alphaID, alphaID)
	assertConfigFor("after restart, none live", bravoID, bravoID)
	enroll("alpha")
	assertConfigFor("after restart, alpha live", alphaID, alphaID)
	assertConfigFor("after restart, alpha live", bravoID, bravoID)
}
