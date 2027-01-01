package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func newSystemSettingsFieldsHarness(t *testing.T, saved config.SystemSettings) (*config.ConfigPersistence, *config.Config, func(method, body string) *httptest.ResponseRecorder) {
	t.Helper()
	dir := t.TempDir()
	const token = "system-settings-fields-token-123.12345678"
	p := config.NewConfigPersistence(dir)
	if err := p.SaveSystemSettings(saved); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataPath: dir, ConfigPath: dir, LogLevel: "warn", FrontendPort: 7655, PVEPollingInterval: 10 * time.Second, DiscoverySubnet: saved.DiscoverySubnet,
		APITokens: []config.APITokenRecord{{ID: "t", Name: "t", Hash: auth.HashAPIToken(token), Scopes: []string{config.ScopeSettingsRead, config.ScopeSettingsWrite}}}}
	h := NewSystemSettingsHandler(cfg, p, nil, nil, nil, nil, nil)
	h.mtMonitor = nil
	return p, cfg, func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/system/settings/update", bytes.NewBufferString(body))
		req.Header.Set("X-API-Token", token)
		rec := httptest.NewRecorder()
		if method == http.MethodGet {
			h.HandleGetSystemSettings(rec, req)
		} else {
			h.HandleUpdateSystemSettings(rec, req)
		}
		return rec
	}
}

func TestSystemSettingsThemeCanFollowTheBrowserAgain(t *testing.T) {
	for _, theme := range []string{"system", ""} {
		p, _, send := newSystemSettingsFieldsHarness(t, config.SystemSettings{Theme: "dark"})
		if rec := send(http.MethodPost, `{"fullWidthMode":true}`); rec.Code != http.StatusOK {
			t.Fatalf("unrelated save = %d: %s", rec.Code, rec.Body)
		}
		if saved, _ := p.LoadSystemSettings(); saved.Theme != "dark" {
			t.Fatalf("unrelated save changed theme to %q", saved.Theme)
		}
		if rec := send(http.MethodPost, `{"theme":"`+theme+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("theme %q = %d: %s", theme, rec.Code, rec.Body)
		}
		if saved, _ := p.LoadSystemSettings(); saved.Theme != "" {
			t.Errorf("theme %q left %q saved", theme, saved.Theme)
		}
	}
}

func TestSystemSettingsDiscoverySubnet(t *testing.T) {
	p, cfg, send := newSystemSettingsFieldsHarness(t, config.SystemSettings{DiscoverySubnet: "old nonsense"})
	// A bad value saved by an older version does not block other settings.
	if rec := send(http.MethodPost, `{"discoverySubnet":"old nonsense","fullWidthMode":true}`); rec.Code != http.StatusOK {
		t.Fatalf("unchanged subnet = %d: %s", rec.Code, rec.Body)
	}
	for _, subnet := range []string{"nonsense", "192.168.1.0/24,nonsense", "192.168.1.5", ","} {
		if rec := send(http.MethodPost, `{"discoverySubnet":"`+subnet+`"}`); rec.Code != http.StatusBadRequest {
			t.Errorf("subnet %q = %d", subnet, rec.Code)
		}
	}
	for sent, want := range map[string]string{"10.0.0.0/24, 10.1.0.0/24": "10.0.0.0/24, 10.1.0.0/24", "auto": "auto", "": "auto"} {
		if rec := send(http.MethodPost, `{"discoverySubnet":"10.9.0.0/24"}`); rec.Code != http.StatusOK {
			t.Fatalf("subnet = %d: %s", rec.Code, rec.Body)
		}
		if rec := send(http.MethodPost, `{"discoverySubnet":"`+sent+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("subnet %q = %d: %s", sent, rec.Code, rec.Body)
		}
		if saved, _ := p.LoadSystemSettings(); saved.DiscoverySubnet != want || cfg.DiscoverySubnet != want {
			t.Errorf("subnet %q saved %q, in effect %q", sent, saved.DiscoverySubnet, cfg.DiscoverySubnet)
		}
	}
}

func TestSystemSettingsDiscoveryTimeoutsAreBounded(t *testing.T) {
	_, _, send := newSystemSettingsFieldsHarness(t, *config.DefaultSystemSettings())
	for body, want := range map[string]int{
		`{"discoveryConfig":{"dialTimeoutMs":99999999999999}}`: http.StatusBadRequest,
		`{"discoveryConfig":{"httpTimeoutMs":600001}}`:         http.StatusBadRequest,
		`{"discoveryConfig":{"httpTimeoutMs":600000}}`:         http.StatusOK,
	} {
		if rec := send(http.MethodPost, body); rec.Code != want {
			t.Errorf("%s = %d: %s", body, rec.Code, rec.Body)
		}
	}
}

func TestSystemSettingsReadCanBeSentBack(t *testing.T) {
	saved := *config.DefaultSystemSettings()
	saved.Theme = "light"
	saved.LogLevel = "info"
	saved.SSHPort = 2222
	saved.DiscoveryConfig.ScanGateways = false
	p, _, send := newSystemSettingsFieldsHarness(t, saved)
	got := send(http.MethodGet, "")
	var fields map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	discovery := fields["discoveryConfig"].(map[string]any)
	discovery["max_concurrent"] = 7
	body, _ := json.Marshal(fields)
	if rec := send(http.MethodPost, string(body)); rec.Code != http.StatusOK {
		t.Fatalf("sending settings back = %d: %s", rec.Code, rec.Body)
	}
	after, _ := p.LoadSystemSettings()
	if after.DiscoveryConfig.MaxConcurrent != 7 || after.DiscoveryConfig.ScanGateways || after.Theme != "light" {
		t.Errorf("after = %+v", after.DiscoveryConfig)
	}
}

func TestSystemSettingsReadOnlyFieldsDoNotReportSuccess(t *testing.T) {
	p, _, send := newSystemSettingsFieldsHarness(t, config.SystemSettings{LogLevel: "info"})
	for _, body := range []string{
		`{"logLevel":"debug","fullWidthMode":true}`, `{"frontendPort":8080,"fullWidthMode":true}`,
		`{"sshPort":22,"fullWidthMode":true}`, `{"metricsRetentionDailyDays":365,"fullWidthMode":true}`,
		`{"adaptivePollingEnabled":true,"fullWidthMode":true}`,
	} {
		if rec := send(http.MethodPost, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", body, rec.Code)
		}
	}
	if saved, _ := p.LoadSystemSettings(); saved.FullWidthMode {
		t.Error("a refused update was saved in part")
	}
	// Saved, in effect, and unset values are no change.
	for _, body := range []string{`{"logLevel":"info"}`, `{"logLevel":"warn"}`, `{"frontendPort":7655}`, `{"sshPort":0}`, `{"adaptivePollingEnabled":null}`} {
		if rec := send(http.MethodPost, body); rec.Code != http.StatusOK {
			t.Errorf("%s = %d: %s", body, rec.Code, rec.Body)
		}
	}
}
