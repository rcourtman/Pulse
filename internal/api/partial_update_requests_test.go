package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
)

func TestAgentConfigPatchNeedsCommandsEnabled(t *testing.T) {
	handler, monitor := newUnifiedAgentHandlers(t, nil)
	hostID := seedUnifiedAgentHost(t, monitor)
	patch := func(body string) int {
		rec := httptest.NewRecorder()
		handler.HandleConfig(rec, httptest.NewRequest(http.MethodPatch, "/api/agents/agent/"+hostID+"/config", strings.NewReader(body)))
		return rec.Code
	}
	override := func() *bool { return monitor.GetHostAgentConfig(hostID).CommandsEnabled }

	if code := patch(`{"commandsEnabled":true}`); code != http.StatusOK || override() == nil {
		t.Fatalf("set = %d, override %v", code, override())
	}
	for _, body := range []string{`{}`, `{"commands_enabled":false}`, `{"commandsEnabled":"yes"}`} {
		if code := patch(body); code != http.StatusBadRequest {
			t.Errorf("%s = %d", body, code)
		}
	}
	if got := override(); got == nil || !*got {
		t.Errorf("refused requests changed the override to %v", got)
	}
	if code := patch(`{"commandsEnabled":null}`); code != http.StatusOK || override() != nil {
		t.Errorf("null = %d, override %v", code, override())
	}
}

func TestDecodeCustomDisplayNameNeedsTheField(t *testing.T) {
	for body, want := range map[string]struct {
		name string
		code int
	}{
		`{}`:                      {"", http.StatusBadRequest},
		`{"name":"x"}`:            {"", http.StatusBadRequest},
		`{"displayName":5}`:       {"", http.StatusBadRequest},
		`{"displayName":""}`:      {"", http.StatusOK},
		`{"displayName":null}`:    {"", http.StatusOK},
		`{"displayName":" nas "}`: {"nas", http.StatusOK},
	} {
		rec := httptest.NewRecorder()
		name, ok := decodeCustomDisplayName(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)))
		if name != want.name || ok != (want.code == http.StatusOK) || rec.Code != want.code {
			t.Errorf("%s = %q, %v, %d", body, name, ok, rec.Code)
		}
	}
}

func TestProfileUpdateKeepsOmittedConfigAndParent(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	store, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAgentProfiles([]models.AgentProfile{
		{ID: "base", Name: "Base", Config: models.AgentConfigMap{"interval": "30s"}},
		{ID: "child", Name: "Child", ParentID: "base", Config: models.AgentConfigMap{"interval": "60s"}},
	}); err != nil {
		t.Fatal(err)
	}
	handler := NewConfigProfileHandler(mtp)
	send := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s %s = %d: %s", method, path, body, rec.Code, rec.Body)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s %s Content-Type = %q", method, path, ct)
		}
		return rec
	}
	child := func(body string) models.AgentProfile {
		var got models.AgentProfile
		if err := json.Unmarshal(send(http.MethodPut, "/child", body).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := child(`{"name":"Renamed"}`); got.Name != "Renamed" || got.ParentID != "base" || got.Config["interval"] != "60s" {
		t.Errorf("rename = %+v", got)
	}
	// What the web UI sends: no parent.
	if got := child(`{"name":"Child","config":{"interval":"90s"}}`); got.ParentID != "base" || got.Config["interval"] != "90s" {
		t.Errorf("config change = %+v", got)
	}
	if got := child(`{"name":"Child","config":{},"parent_id":""}`); got.ParentID != "" || len(got.Config) != 0 {
		t.Errorf("explicit clear = %+v", got)
	}
	send(http.MethodGet, "/", "")
	send(http.MethodGet, "/assignments", "")
}

func TestRelayUpdateRefusesUnusableValues(t *testing.T) {
	store := config.NewConfigPersistence(t.TempDir())
	cfg := *relay.DefaultConfig()
	cfg.AlertMinimumSeverity = relay.AlertMinimumSeverityCritical
	cfg.ServerURL = "http://saved-by-an-older-version"
	if err := store.SaveRelayConfig(cfg); err != nil {
		t.Fatal(err)
	}
	router := &Router{persistence: store}
	put := func(body string) int {
		rec := httptest.NewRecorder()
		router.handleUpdateRelayConfig(rec, httptest.NewRequest(http.MethodPut, "/api/settings/relay", strings.NewReader(body)))
		return rec.Code
	}
	for _, body := range []string{`{"alert_minimum_severity":"urgent"}`, `{"server_url":"https://relay.example"}`, `{"server_url":"relay.example"}`} {
		if code := put(body); code != http.StatusBadRequest {
			t.Errorf("%s = %d", body, code)
		}
	}
	saved, err := store.LoadRelayConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AlertMinimumSeverity != relay.AlertMinimumSeverityCritical || saved.ServerURL != cfg.ServerURL {
		t.Errorf("refused requests saved %+v", saved)
	}
	for _, body := range []string{`{"server_url":"http://saved-by-an-older-version"}`, `{"server_url":"wss://relay.example/ws"}`, `{"alert_minimum_severity":"ALL"}`} {
		if code := put(body); code != http.StatusOK {
			t.Errorf("%s = %d", body, code)
		}
	}
}
