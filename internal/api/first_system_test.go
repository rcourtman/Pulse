package api

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestFirstSystemTrackerEndsOnceAndForGood(t *testing.T) {
	ctx := context.Background()
	monitors := false
	dir := t.TempDir()
	hasSystem := func(context.Context) bool { return monitors }
	tracker := newFirstSystemTracker(dir, hasSystem)

	if tracker.Awaiting(ctx) {
		t.Fatal("an install that never went through setup must not wait for a first system")
	}
	if _, err := tracker.Begin(ctx); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if !newFirstSystemTracker(dir, hasSystem).Awaiting(ctx) {
		t.Fatal("a new install must still wait for its first system after a restart")
	}

	monitors = true
	if tracker.Awaiting(ctx) {
		t.Fatal("an install with a system must not wait for one")
	}
	monitors = false
	if tracker.Awaiting(ctx) {
		t.Fatal("removing the last system must not bring the first page back")
	}
}

func TestFirstSystemTrackerIgnoresSetupOfAnInstallInUse(t *testing.T) {
	dir := t.TempDir()
	tracker := newFirstSystemTracker(dir, func(context.Context) bool { return true })
	if _, err := tracker.Begin(context.Background()); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, firstSystemFileName)); !os.IsNotExist(err) {
		t.Fatalf("setup of an install in use left a mark: %v", err)
	}
}

func TestRouterMonitorsAnything(t *testing.T) {
	ctx := context.Background()
	newRouter := func(t *testing.T) *Router {
		dir := t.TempDir()
		return &Router{config: &config.Config{DataPath: dir}, persistence: config.NewConfigPersistence(dir)}
	}

	if newRouter(t).monitorsAnything(ctx) {
		t.Fatal("an empty install monitors nothing")
	}

	saved := newRouter(t)
	saved.config.PVEInstances = []config.PVEInstance{{Name: "pve"}}
	if !saved.monitorsAnything(ctx) {
		t.Fatal("a saved Proxmox connection counts before its first reading")
	}

	reporting := newRouter(t)
	reporting.monitor = monitorWithHostAgent(t, "box")
	if !reporting.monitorsAnything(ctx) {
		t.Fatal("an agent that reported counts without any saved connection")
	}

	checked := newRouter(t)
	target := config.NewAvailabilityTarget()
	target.Name, target.Address = "site", "https://example.com"
	if err := checked.persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{target}); err != nil {
		t.Fatalf("save availability target: %v", err)
	}
	if !checked.monitorsAnything(ctx) {
		t.Fatal("an availability check counts as something to monitor")
	}
}

func TestRuntimeDisplayAwaitsFirstSystem(t *testing.T) {
	handler := newRuntimeDisplayHandler(t, nil, nil)
	if got, _ := fetchRuntimeDisplay(t, handler); got.AwaitingFirstSystem {
		t.Fatal("an install without a tracker must not wait for a first system")
	}
	handler.firstSystem = newFirstSystemTracker(t.TempDir(), func(context.Context) bool { return false })
	if _, err := handler.firstSystem.Begin(context.Background()); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if got, _ := fetchRuntimeDisplay(t, handler); !got.AwaitingFirstSystem {
		t.Fatal("a new install must be reported as waiting for its first system")
	}
}

func TestQuickSetupMarksANewInstall(t *testing.T) {
	setup := func(t *testing.T, tokens []config.APITokenRecord) (bool, map[string]bool) {
		resetPersistentAuthStoresForTests()
		t.Cleanup(resetPersistentAuthStoresForTests)
		dir := t.TempDir()
		cfg := &config.Config{DataPath: dir, ConfigPath: dir}
		router := &Router{config: cfg, persistence: config.NewConfigPersistence(dir)}
		router.systemSettingsHandler = &SystemSettingsHandler{
			persistence: router.persistence,
			firstSystem: newFirstSystemTracker(dir, router.monitorsAnything),
		}
		router.initializeBootstrapToken()
		InitPersistentAuthStores(dir)
		bootstrap, _, _, err := loadOrCreateBootstrapToken(dir)
		if err != nil {
			t.Fatalf("bootstrap token: %v", err)
		}
		cfg.APITokens = tokens

		body := `{"username":"admin","password":"StrongPass!1","apiToken":"` + strings.Repeat("ac", 32) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/security/quick-setup", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set(bootstrapTokenHeader, bootstrap)
		rec := httptest.NewRecorder()
		authLimiter.Reset("127.0.0.1")
		handleQuickSecuritySetupFixed(router)(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("quick setup status = %d: %s", rec.Code, rec.Body.String())
		}
		settings, err := router.persistence.LoadSystemSettings()
		if err != nil {
			t.Fatalf("load system settings: %v", err)
		}
		return router.systemSettingsHandler.firstSystem.Awaiting(context.Background()), settings.AddedPages
	}

	t.Run("new", func(t *testing.T) {
		awaiting, pages := setup(t, nil)
		if !awaiting {
			t.Fatal("setup of a new install must wait for its first system")
		}
		want := map[string]bool{"patrol": false, "summary": false}
		if !maps.Equal(pages, want) {
			t.Fatalf("optional pages = %v, want %v", pages, want)
		}
	})
	t.Run("simple start is off", func(t *testing.T) {
		available := simpleStartAvailable
		t.Cleanup(func() { simpleStartAvailable = available })
		simpleStartAvailable = func() bool { return false }
		awaiting, pages := setup(t, nil)
		if awaiting || len(pages) > 0 {
			t.Fatal("turning the simple start on later must not take pages from this install")
		}
	})
	t.Run("already had API tokens", func(t *testing.T) {
		awaiting, pages := setup(t, []config.APITokenRecord{{ID: "agent", Name: "agent", Hash: strings.Repeat("a", 64)}})
		if awaiting || len(pages) > 0 {
			t.Fatal("an install whose agents already had tokens must keep its pages")
		}
	})
}

func TestAddedPagesChangeOneAtATime(t *testing.T) {
	for name, value := range map[string]interface{}{
		"not an object": true,
		"unknown page":  map[string]interface{}{"alerts": false},
		"not a boolean": map[string]interface{}{"summary": "yes"},
	} {
		if validateAddedPages(value) == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
	if err := validateAddedPages(map[string]interface{}{"summary": true}); err != nil {
		t.Fatalf("a known page: %v", err)
	}

	before := map[string]bool{"patrol": false, "summary": false}
	after := mergeAddedPages(before, map[string]bool{"summary": true})
	if want := map[string]bool{"patrol": false, "summary": true}; !maps.Equal(after, want) {
		t.Fatalf("merged = %v, want %v", after, want)
	}
	if before["summary"] {
		t.Fatal("merging must not change the saved settings in place")
	}
}

func TestStartsWithoutSetup(t *testing.T) {
	login := config.Config{NewInstall: true, AuthUser: "admin", AuthPass: "hash"}
	for name, tc := range map[string]struct {
		change func(*Router)
		want   bool
	}{
		"login from the deployment": {func(*Router) {}, true},
		"proxy login": {func(r *Router) {
			r.config.AuthUser, r.config.AuthPass, r.config.ProxyAuthSecret = "", "", "secret"
		}, true},
		"waits for setup": {func(r *Router) { r.config.AuthPass = "" }, false},
		"already in use":  {func(r *Router) { r.config.NewInstall = false }, false},
		"demo":            {func(r *Router) { r.config.DemoMode = true }, false},
		"hosted":          {func(r *Router) { r.hostedMode = true }, false},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := login
			router := &Router{config: &cfg}
			tc.change(router)
			if got := router.startsWithoutSetup(); got != tc.want {
				t.Fatalf("startsWithoutSetup() = %v, want %v", got, tc.want)
			}
		})
	}
}
