package api

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Cover the other production writer of the same channel: normal settings
// saves must agree with the background updater's reload/read boundary too.
func TestSystemSettingsChannelWriterSharesConfigBoundary(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{DataPath: root, ConfigPath: root, UpdateChannel: "stable"}
	token, err := config.NewAPITokenRecord("synthetic-channel-settings-token", "Settings", []string{config.ScopeSettingsWrite})
	if err != nil {
		t.Fatal(err)
	}
	cfg.APITokens = []config.APITokenRecord{*token}
	persistence := config.NewConfigPersistence(root)
	h := newTestSystemSettingsHandler(cfg, persistence, &mockMonitor{}, func() {}, func() error { return nil })
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			config.Mu.RLock()
			channel := cfg.UpdateChannel
			config.Mu.RUnlock()
			if channel != "stable" && channel != "rc" {
				t.Errorf("incoherent channel %q", channel)
				return
			}
			runtime.Gosched()
		}
	}()
	defer func() { close(stop); <-done }()
	for i := range 32 {
		channel := "stable"
		if i%2 != 0 {
			channel = "rc"
		}
		req := httptest.NewRequest(http.MethodPost, "/api/system-settings", strings.NewReader(`{"updateChannel":"`+channel+`","autoUpdateEnabled":true}`))
		req.Header.Set("X-API-Token", "synthetic-channel-settings-token")
		rec := httptest.NewRecorder()
		h.HandleUpdateSystemSettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("channel save: %d %s", rec.Code, rec.Body.String())
		}
		loaded, err := persistence.LoadSystemSettings()
		if err != nil || loaded.UpdateChannel != channel || (channel == "rc" && loaded.AutoUpdateEnabled) {
			t.Fatal("channel precedence or RC auto-update policy changed")
		}
	}
}

// The auto-update environment veto must be read from the same config.Mu
// snapshot as the other deployment-owned fields. A monitor reload publishes a
// whole replacement Config (including EnvOverrides) under config.Mu, so an
// unlocked read here is a data race that `go test -race` reports.
func TestSystemSettingsAutoUpdateEnvVetoSharesConfigBoundary(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{
		DataPath:      root,
		ConfigPath:    root,
		UpdateChannel: "stable",
		EnvOverrides:  map[string]bool{"PULSE_DISABLE_AUTO_UPDATE": true},
	}
	token, err := config.NewAPITokenRecord("synthetic-autoupdate-veto-token", "Settings", []string{config.ScopeSettingsWrite})
	if err != nil {
		t.Fatal(err)
	}
	cfg.APITokens = []config.APITokenRecord{*token}
	persistence := config.NewConfigPersistence(root)
	h := newTestSystemSettingsHandler(cfg, persistence, &mockMonitor{}, func() {}, func() error { return nil })
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Mirror ReloadableMonitor.doReload publishing `*rm.config = *cfg`.
			config.Mu.Lock()
			next := *cfg
			next.EnvOverrides = map[string]bool{"PULSE_DISABLE_AUTO_UPDATE": true}
			*cfg = next
			config.Mu.Unlock()
			runtime.Gosched()
		}
	}()
	defer func() { close(stop); <-done }()
	for range 32 {
		req := httptest.NewRequest(http.MethodPost, "/api/system-settings", strings.NewReader(`{"autoUpdateEnabled":true}`))
		req.Header.Set("X-API-Token", "synthetic-autoupdate-veto-token")
		rec := httptest.NewRecorder()
		h.HandleUpdateSystemSettings(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "env_locked") {
			t.Fatalf("env-vetoed auto-update enable: %d %s", rec.Code, rec.Body.String())
		}
		loaded, err := persistence.LoadSystemSettings()
		if err != nil {
			t.Fatalf("load settings: %v", err)
		}
		if loaded != nil && loaded.AutoUpdateEnabled {
			t.Fatal("env-vetoed auto-update enable was persisted")
		}
	}
}
