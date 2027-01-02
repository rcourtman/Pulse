package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
)

// gapUpdateTokenSecret returns the raw API token carrying exactly one scope.
func gapUpdateTokenSecret(scope string) string {
	return "gap-update-token-0123456789abcdef-" + scope
}

func gapUpdateToken(t *testing.T, scope string, expiresAt *time.Time) config.APITokenRecord {
	t.Helper()
	record, err := config.NewAPITokenRecord(gapUpdateTokenSecret(scope), scope, []string{scope})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	record.ExpiresAt = expiresAt
	return *record
}

// requireRouteStatusByScope sends one request per scope through the full
// router and checks who is let in. An empty scope means no credentials.
func requireRouteStatusByScope(t *testing.T, method, path, body string, want map[string]int) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	for scope := range want {
		if scope != "" {
			cfg.APITokens = append(cfg.APITokens, gapUpdateToken(t, scope, nil))
		}
	}
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	for scope, status := range want {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if scope != "" {
			req.Header.Set("X-API-Token", gapUpdateTokenSecret(scope))
		}
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		if rec.Code != status {
			t.Errorf("%s %s with scope %q: status = %d, want %d: %s", method, path, scope, rec.Code, status, rec.Body.String())
		}
	}
}

// Rolling back replaces the server binary and its data, so it needs the same
// permission as installing an update.
func TestUpdateRollbackRequiresSettingsWrite(t *testing.T) {
	requireRouteStatusByScope(t, http.MethodPost, "/api/updates/rollback", `{"eventId":""}`, map[string]int{
		"":                         http.StatusUnauthorized,
		config.ScopeMonitoringRead: http.StatusForbidden,
		config.ScopeSettingsRead:   http.StatusForbidden,
		// The empty event id is refused by the handler itself: access was granted.
		config.ScopeSettingsWrite: http.StatusBadRequest,
	})
}

// A signed-in user without admin rights must not be able to roll the server
// back to an older version.
func TestUpdateRollbackRejectsNonAdminSession(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		DataPath:            dir,
		ConfigPath:          dir,
		ProxyAuthSecret:     "proxy-secret",
		ProxyAuthUserHeader: "X-Remote-User",
		ProxyAuthRoleHeader: "X-Remote-Roles",
		ProxyAuthAdminRole:  "admin",
	}
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	for role, want := range map[string]int{"viewer": http.StatusForbidden, "admin": http.StatusBadRequest} {
		req := httptest.NewRequest(http.MethodPost, "/api/updates/rollback", strings.NewReader(`{"eventId":""}`))
		req.Header.Set("X-Proxy-Secret", "proxy-secret")
		req.Header.Set("X-Remote-User", "sam")
		req.Header.Set("X-Remote-Roles", role)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: status = %d, want %d: %s", role, rec.Code, want, rec.Body.String())
		}
	}
}

// Release notes are open to every signed-in viewer, but not to the public or
// to an agent's reporting token.
func TestReleaseNotesRouteAuthorization(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()
	t.Setenv("PULSE_UPDATE_SERVER", upstream.URL)
	originalVersion := updates.BuildVersion
	updates.BuildVersion = "6.5.0"
	t.Cleanup(func() { updates.BuildVersion = originalVersion })
	requireRouteStatusByScope(t, http.MethodGet, "/api/updates/release-notes", "", map[string]int{
		"":                         http.StatusUnauthorized,
		config.ScopeAgentReport:    http.StatusForbidden,
		config.ScopeMonitoringRead: http.StatusNotFound, // let in: this release has no notes
	})
}

// Following a link or prefetching a page must never start an install.
func TestUpdateInstallNeverStartsFromGet(t *testing.T) {
	started := make(chan string, 2)
	h := NewUpdateHandlers(&MockUpdateManager{
		ApplyUpdateFunc: func(context.Context, updates.ApplyUpdateRequest) error { started <- "update"; return nil },
		CheckProRuntimeFunc: func(context.Context, string) (*updates.ProRuntimeSwitch, error) {
			return &updates.ProRuntimeSwitch{Available: true, InstallInPlace: true, Version: "6.5.0"}, nil
		},
		ApplyProRuntimeFunc: func(context.Context, string, updates.InitiatedBy, updates.InitiatedVia) error {
			started <- "switch"
			return nil
		},
	}, nil)
	for name, handle := range map[string]http.HandlerFunc{"update": h.HandleApplyUpdate, "switch": h.HandleApplyProRuntimeSwitch} {
		rec := httptest.NewRecorder()
		handle(rec, httptest.NewRequest(http.MethodGet, "/", strings.NewReader(`{"downloadUrl":"https://example.com/v6.5.0.tar.gz"}`)))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: status = %d, want %d", name, rec.Code, http.StatusMethodNotAllowed)
		}
	}
	select {
	case what := <-started:
		t.Fatalf("GET started the %s", what)
	default:
	}
}

// Unless the person explicitly asks for a downgrade the request must not
// permit one, and the channel they chose must reach the updater, which uses it
// to refuse preview builds on stable.
func TestApplyUpdateRequestCarriesSafeDefaults(t *testing.T) {
	received := make(chan updates.ApplyUpdateRequest, 1)
	h := NewUpdateHandlers(&MockUpdateManager{
		ApplyUpdateFunc: func(_ context.Context, req updates.ApplyUpdateRequest) error { received <- req; return nil },
	}, nil)
	rec := httptest.NewRecorder()
	h.HandleApplyUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/updates/apply?channel=Stable",
		strings.NewReader(`{"downloadUrl":" https://example.com/v6.5.0/pulse.tar.gz "}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	req := <-received
	if req.AllowDowngrade {
		t.Fatal("an ordinary update request allows a downgrade")
	}
	if req.Channel != "stable" || req.DownloadURL != "https://example.com/v6.5.0/pulse.tar.gz" || req.InitiatedBy != updates.InitiatedByUser {
		t.Fatalf("unexpected request: %+v", req)
	}
}

func gapReadinessHandlers(t *testing.T, manager UpdateManager, cfg *config.Config, now time.Time, hosts ...models.Host) *UpdateHandlers {
	t.Helper()
	originalVersion := updates.BuildVersion
	updates.BuildVersion = "6.4.0"
	t.Cleanup(func() { updates.BuildVersion = originalVersion })
	h := NewUpdateHandlers(manager, nil)
	h.now = func() time.Time { return now }
	h.SetUpdateReadinessSources(
		func(context.Context) *config.Config { return cfg },
		func(context.Context) []models.Host { return hosts },
	)
	// Whatever this machine's deployment type is, plan it as self-updating.
	h.registry.Register(updates.GetDeploymentType(), &mockUpdater{prepareFunc: func(context.Context, updates.UpdateRequest) (*updates.UpdatePlan, error) {
		return &updates.UpdatePlan{CanAutoUpdate: true, RollbackSupport: true}, nil
	}})
	return h
}

func gapReportingAgent(now time.Time) models.Host {
	return models.Host{ID: "host-1", Hostname: "host-1", LastSeen: now.Add(-10 * time.Second), IntervalSeconds: 30, AgentVersion: "6.4.0"}
}

// With the live readiness checks wired in, a stable request for a preview
// build is refused before anything starts, while the preview channel may
// install it.
func TestApplyUpdateRefusesPreviewBuildOnStable(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	for channel, want := range map[string]int{"stable": http.StatusConflict, "rc": http.StatusOK} {
		t.Run(channel, func(t *testing.T) {
			started := make(chan struct{}, 1)
			h := gapReadinessHandlers(t, &MockUpdateManager{
				ApplyUpdateFunc: func(context.Context, updates.ApplyUpdateRequest) error { started <- struct{}{}; return nil },
			}, &config.Config{}, now)
			rec := httptest.NewRecorder()
			h.HandleApplyUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/updates/apply?channel="+channel,
				strings.NewReader(`{"downloadUrl":"https://github.com/rcourtman/Pulse/releases/download/v6.5.0-beta.1/pulse-v6.5.0-beta.1-linux-amd64.tar.gz"}`)))
			if rec.Code != want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
			}
			if want != http.StatusOK && len(started) != 0 {
				t.Fatal("the refused update was started")
			}
		})
	}
}

// Switching to the Pro runtime restarts the server like an update does, so a
// blocking readiness check has to stop it too.
func TestProRuntimeSwitchHonoursBlockedReadiness(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	started := make(chan struct{}, 1)
	h := gapReadinessHandlers(t, &MockUpdateManager{
		CheckProRuntimeFunc: func(context.Context, string) (*updates.ProRuntimeSwitch, error) {
			return &updates.ProRuntimeSwitch{Available: true, InstallInPlace: true, Version: "6.5.0"}, nil
		},
		ApplyProRuntimeFunc: func(context.Context, string, updates.InitiatedBy, updates.InitiatedVia) error {
			started <- struct{}{}
			return nil
		},
	}, &config.Config{}, now, gapReportingAgent(now))
	rec := httptest.NewRecorder()
	h.HandleApplyProRuntimeSwitch(rec, httptest.NewRequest(http.MethodPost, "/api/updates/pro-runtime/apply", nil))
	if rec.Code != http.StatusConflict || len(started) != 0 {
		t.Fatalf("status = %d, started = %d; want a 409 and no switch: %s", rec.Code, len(started), rec.Body.String())
	}
}

// The readiness verdict decides whether the Install button works. It must stop
// an update that would strand agents, and must not stop one for a token
// problem that does not affect them.
func TestUpdateReadinessAgentTokenVerdict(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	agent := gapReportingAgent(now)
	integration := agent
	integration.IntegrationSource = "vsphere"
	agentToken := func(expiry *time.Time) config.APITokenRecord {
		return gapUpdateToken(t, config.ScopeAgentReport, expiry)
	}

	for _, tc := range []struct {
		name   string
		tokens []config.APITokenRecord
		host   models.Host
		want   string
	}{
		{name: "lasting token", tokens: []config.APITokenRecord{agentToken(nil)}, host: agent, want: "ready"},
		{name: "token valid for months", tokens: []config.APITokenRecord{agentToken(at(90 * 24 * time.Hour))}, host: agent, want: "ready"},
		{name: "token about to expire", tokens: []config.APITokenRecord{agentToken(at(24 * time.Hour))}, host: agent, want: "attention"},
		{name: "one of two tokens expired", tokens: []config.APITokenRecord{agentToken(at(-time.Hour)), agentToken(nil)}, host: agent, want: "attention"},
		{name: "every agent token expired", tokens: []config.APITokenRecord{agentToken(at(-time.Hour)), gapUpdateToken(t, config.ScopeSettingsRead, nil)}, host: agent, want: "blocked"},
		{name: "host from an integration needs no agent token", host: integration, want: "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := gapReadinessHandlers(t, &MockUpdateManager{}, &config.Config{APITokens: tc.tokens}, now, tc.host)
			rec := httptest.NewRecorder()
			h.HandleGetUpdatePlan(rec, httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v6.5.0", nil))
			var plan updates.UpdatePlan
			if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil || plan.Readiness == nil {
				t.Fatalf("plan = %s (%v), want a readiness verdict", rec.Body.String(), err)
			}
			if plan.Readiness.Status != tc.want {
				t.Fatalf("readiness = %q, want %q: %+v", plan.Readiness.Status, tc.want, plan.Readiness.Checks)
			}
		})
	}
}

// A lesser warning listed after a blocking check must not soften the verdict.
func TestUpdateReadinessStaysBlockedWhenAWarningFollows(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	readiness := buildUpdateReadiness(updateReadinessInputs{
		cfg:            &config.Config{},
		hosts:          []models.Host{gapReportingAgent(now)},
		targetVersion:  "v6.5.0",
		plan:           updates.UpdatePlan{CanAutoUpdate: true, RollbackSupport: true},
		now:            now,
		dockerDataRisk: updates.DockerDataContainerLayer,
		dataDir:        "/data",
	})
	if readiness.Status != "blocked" {
		t.Fatalf("readiness = %q, want blocked: %+v", readiness.Status, readiness.Checks)
	}
}
