package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	pulseupdates "github.com/rcourtman/pulse-go-rewrite/internal/updates"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func TestSystemSettingsAutoUpdatePreviewConsent(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	const tokenVal = "test-settings-token-0123456789abcdef"
	cfg := &config.Config{
		ConfigPath:    dir,
		UpdateChannel: "stable",
		APITokens: []config.APITokenRecord{
			{
				ID:     "test-token",
				Name:   "test",
				Hash:   auth.HashAPIToken(tokenVal),
				Scopes: []string{config.ScopeSettingsRead, config.ScopeSettingsWrite},
			},
		},
	}
	h := NewSystemSettingsHandler(cfg, p, nil, nil, nil, nil, nil)
	h.mtMonitor = nil
	h.autoUpdateCapabilityFunc = func() pulseupdates.AutoUpdateCapability {
		return pulseupdates.AutoUpdateCapability{Supported: true, PreviewSupported: true}
	}
	doPost := func(raw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/system/settings/update", bytes.NewBufferString(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Token", tokenVal)
		rec := httptest.NewRecorder()
		h.HandleUpdateSystemSettings(rec, req)
		return rec
	}

	// Dormant rc + autoUpdateEnabled:true without explicit preview consent stays disabled on GET.
	if err := p.SaveSystemSettings(config.SystemSettings{
		UpdateChannel:     "rc",
		AutoUpdateEnabled: true,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	getReq := httptest.NewRequest(http.MethodGet, "/api/system/settings", nil)
	getReq.Header.Set("X-API-Token", tokenVal)
	getRec := httptest.NewRecorder()
	h.HandleGetSystemSettings(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	var got SystemSettingsResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if got.AutoUpdateEnabled || got.AutoUpdatePreviewConsent {
		t.Fatalf("dormant rc+true should stay disabled, got enabled=%t consent=%t", got.AutoUpdateEnabled, got.AutoUpdatePreviewConsent)
	}
	if got.AutoUpdateCapability == nil || !got.AutoUpdateCapability.Supported || !got.AutoUpdateCapability.PreviewSupported {
		t.Fatalf("expected capability in GET response, got %+v", got.AutoUpdateCapability)
	}

	// Saving rc + autoUpdateEnabled:true without preview consent normalizes both false.
	postRec := doPost(`{"updateChannel":"rc","autoUpdateEnabled":true}`)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST without consent status=%d body=%s", postRec.Code, postRec.Body.String())
	}
	if cfg.AutoUpdateEnabled || cfg.AutoUpdatePreviewConsent {
		t.Fatalf("expected runtime auto-update disabled without consent")
	}

	// Explicit preview consent activates rc auto-updates and persists across reload.
	postRec = doPost(`{"updateChannel":"rc","autoUpdateEnabled":true,"autoUpdatePreviewConsent":true}`)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST with consent status=%d body=%s", postRec.Code, postRec.Body.String())
	}
	if !cfg.AutoUpdateEnabled || !cfg.AutoUpdatePreviewConsent || cfg.UpdateChannel != "rc" {
		t.Fatalf("expected rc auto-update enabled with consent, got channel=%q enabled=%t consent=%t", cfg.UpdateChannel, cfg.AutoUpdateEnabled, cfg.AutoUpdatePreviewConsent)
	}
	persisted, err := p.LoadSystemSettings()
	if err != nil || !persisted.AutoUpdateEnabled || !persisted.AutoUpdatePreviewConsent {
		t.Fatalf("expected persisted rc consent, got %+v err=%v", persisted, err)
	}

	// Saving an unrelated setting preserves explicit preview consent.
	postRec = doPost(`{"theme":"dark"}`)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST theme status=%d body=%s", postRec.Code, postRec.Body.String())
	}
	if !cfg.AutoUpdateEnabled || !cfg.AutoUpdatePreviewConsent {
		t.Fatalf("unrelated save must preserve preview auto-update consent")
	}

	// Switching back to stable clears preview consent so returning to rc requires re-consent.
	postRec = doPost(`{"updateChannel":"stable","autoUpdateEnabled":true}`)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST stable status=%d body=%s", postRec.Code, postRec.Body.String())
	}
	if !cfg.AutoUpdateEnabled || cfg.AutoUpdatePreviewConsent {
		t.Fatalf("switching to stable must clear preview consent, got enabled=%t consent=%t", cfg.AutoUpdateEnabled, cfg.AutoUpdatePreviewConsent)
	}

	// Non-boolean autoUpdatePreviewConsent is rejected.
	postRec = doPost(`{"autoUpdatePreviewConsent":"yes"}`)
	if postRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-boolean autoUpdatePreviewConsent, got %d", postRec.Code)
	}
}

func TestSystemSettingsAutoUpdateProConsentAndEnvVeto(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	const tokenVal = "test-pro-settings-token-0123456789abcdef"
	cfg := &config.Config{
		ConfigPath:    dir,
		UpdateChannel: "stable",
		APITokens: []config.APITokenRecord{
			{
				ID:     "test-token",
				Name:   "test",
				Hash:   auth.HashAPIToken(tokenVal),
				Scopes: []string{config.ScopeSettingsRead, config.ScopeSettingsWrite},
			},
		},
	}
	h := NewSystemSettingsHandler(cfg, p, nil, nil, nil, nil, nil)
	h.mtMonitor = nil
	h.isProEditionFunc = func() bool { return true }
	h.autoUpdateCapabilityFunc = func() pulseupdates.AutoUpdateCapability {
		return pulseupdates.AutoUpdateCapability{
			Supported:        true,
			PreviewSupported: true,
			Mechanism:        pulseupdates.AutoUpdateMechanismInApp,
		}
	}

	doGet := func() SystemSettingsResponse {
		req := httptest.NewRequest(http.MethodGet, "/api/system/settings", nil)
		req.Header.Set("X-API-Token", tokenVal)
		rec := httptest.NewRecorder()
		h.HandleGetSystemSettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
		}
		var got SystemSettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode GET: %v", err)
		}
		return got
	}

	doPost := func(raw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/system/settings/update", bytes.NewBufferString(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Token", tokenVal)
		rec := httptest.NewRecorder()
		h.HandleUpdateSystemSettings(rec, req)
		return rec
	}

	// Dormant Pro stable config (autoUpdateEnabled:true, autoUpdateProConsent:false) stays disabled.
	if err := p.SaveSystemSettings(config.SystemSettings{
		UpdateChannel:     "stable",
		AutoUpdateEnabled: true,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	got := doGet()
	if got.AutoUpdateEnabled || got.AutoUpdateProConsent {
		t.Fatalf("dormant Pro config must stay disabled on GET, got enabled=%t proConsent=%t", got.AutoUpdateEnabled, got.AutoUpdateProConsent)
	}
	if got.AutoUpdateCapability == nil || got.AutoUpdateCapability.Mechanism != pulseupdates.AutoUpdateMechanismInApp {
		t.Fatalf("expected in_app capability, got %+v", got.AutoUpdateCapability)
	}

	// Explicit Pro opt-in activates Stable unattended updates.
	rec := doPost(`{"updateChannel":"stable","autoUpdateEnabled":true,"autoUpdateProConsent":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST Pro stable opt-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !cfg.AutoUpdateEnabled || !cfg.AutoUpdateProConsent {
		t.Fatalf("expected Pro stable opt-in active, got enabled=%t proConsent=%t", cfg.AutoUpdateEnabled, cfg.AutoUpdateProConsent)
	}

	// Switching to Preview without previewConsent still disables auto-updates on Pro.
	rec = doPost(`{"updateChannel":"rc","autoUpdateEnabled":true,"autoUpdateProConsent":true,"autoUpdatePreviewConsent":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST Pro preview without previewConsent status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cfg.AutoUpdateEnabled || cfg.AutoUpdatePreviewConsent {
		t.Fatalf("Pro preview without previewConsent must disable auto-updates")
	}

	// Explicit Pro + Preview opt-in activates Preview unattended updates.
	rec = doPost(`{"updateChannel":"rc","autoUpdateEnabled":true,"autoUpdateProConsent":true,"autoUpdatePreviewConsent":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST Pro preview opt-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !cfg.AutoUpdateEnabled || !cfg.AutoUpdateProConsent || !cfg.AutoUpdatePreviewConsent {
		t.Fatalf("expected Pro + Preview opt-in active")
	}

	// Non-boolean autoUpdateProConsent is rejected.
	rec = doPost(`{"autoUpdateProConsent":"yes"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-boolean autoUpdateProConsent, got %d", rec.Code)
	}

	// Host env veto forces autoUpdateEnabled off, reports envOverrides, and rejects enabling with 409.
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "true")
	got = doGet()
	if got.AutoUpdateEnabled || !got.EnvOverrides["autoUpdateEnabled"] {
		t.Fatalf("expected env veto on GET, got enabled=%t overrides=%+v", got.AutoUpdateEnabled, got.EnvOverrides)
	}
	rec = doPost(`{"autoUpdateEnabled":true,"autoUpdateProConsent":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when enabling under PULSE_DISABLE_AUTO_UPDATE, got %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doPost(`{"theme":"dark","autoUpdateEnabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected unrelated save with autoUpdateEnabled:false to succeed under env veto, got %d body=%s", rec.Code, rec.Body.String())
	}
}

// The router must hand Settings the updater's own view of the activation. If it
// is left out, activated Pulse Pro installs are told to activate their license
// and cannot turn automatic updates on.
func TestRouterWiresAutoUpdateCapabilityToSettings(t *testing.T) {
	dir := t.TempDir()
	router := newTestRouter(t, &config.Config{DataPath: dir, ConfigPath: dir}, nil, nil, nil, nil, "test")
	if router.systemSettingsHandler.autoUpdateCapabilityFunc == nil {
		t.Fatal("system settings handler has no activation-aware automatic update check")
	}
}
