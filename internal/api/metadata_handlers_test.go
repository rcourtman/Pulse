package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestGuestMetadataHandler(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	handler := NewGuestMetadataHandler(mtp)

	req := httptest.NewRequest(http.MethodGet, "/api/guests/metadata", nil)
	resp := httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	var all map[string]config.GuestMetadata
	if err := json.Unmarshal(resp.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode all guests: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("expected empty metadata, got %v", all)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/guests/metadata/", strings.NewReader(`{}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected bad request, got %d", resp.Code)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/guests/metadata/100", strings.NewReader(`{"customUrl":"ftp://example.com"}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected bad request, got %d", resp.Code)
	}
	if !strings.Contains(resp.Body.String(), "http:// or https://") {
		t.Fatalf("unexpected error: %s", resp.Body.String())
	}

	req = httptest.NewRequest(http.MethodPut, "/api/guests/metadata/100", strings.NewReader(`{"customUrl":"https://example.com","description":"desc"}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	var meta config.GuestMetadata
	if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode guest metadata: %v", err)
	}
	if meta.CustomURL != "https://example.com" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/guests/metadata/100", nil)
	resp = httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode guest metadata: %v", err)
	}
	if meta.CustomURL != "https://example.com" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/guests/metadata/100", nil)
	resp = httptest.NewRecorder()
	handler.HandleDeleteMetadata(resp, req)
	if resp.Code != http.StatusNoContent {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
}

func TestHostMetadataHandler(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	handler := NewHostMetadataHandler(mtp)

	req := httptest.NewRequest(http.MethodGet, "/api/agents/metadata", nil)
	resp := httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	var all map[string]config.HostMetadata
	if err := json.Unmarshal(resp.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode all hosts: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("expected empty metadata, got %v", all)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/agents/metadata/host1", strings.NewReader(`{"customUrl":"http://host.local"}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	var meta config.HostMetadata
	if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode host metadata: %v", err)
	}
	if meta.CustomURL != "http://host.local" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/agents/metadata/host1", nil)
	resp = httptest.NewRecorder()
	handler.HandleDeleteMetadata(resp, req)
	if resp.Code != http.StatusNoContent {
		t.Fatalf("unexpected status: %d", resp.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/agents/metadata", nil)
	resp = httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status for agent alias list: %d", resp.Code)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/agents/metadata/agent1", strings.NewReader(`{"customUrl":"https://agent.local"}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status for agent alias update: %d", resp.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/agents/metadata/agent1", nil)
	resp = httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status for agent alias get: %d", resp.Code)
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode host metadata via agent alias: %v", err)
	}
	if meta.CustomURL != "https://agent.local" {
		t.Fatalf("unexpected metadata via agent alias: %+v", meta)
	}
}

func TestMetadataURLPatchesPreserveUnrelatedFields(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	persistence, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatalf("get persistence: %v", err)
	}

	t.Run("guest", func(t *testing.T) {
		store := persistence.GetGuestMetadataStore()
		if err := store.Set("guest-1", &config.GuestMetadata{
			Description:   "critical workload",
			Tags:          []string{"production"},
			Notes:         []string{"owned by operations"},
			LastKnownName: "web",
			LastKnownType: "qemu",
		}); err != nil {
			t.Fatalf("seed guest metadata: %v", err)
		}

		handler := NewGuestMetadataHandler(mtp)
		req := httptest.NewRequest(
			http.MethodPut,
			"/api/guests/metadata/guest-1",
			strings.NewReader(`{"customUrl":"https://guest.internal"}`),
		)
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
		}

		got := store.Get("guest-1")
		if got == nil ||
			got.CustomURL != "https://guest.internal" ||
			got.Description != "critical workload" ||
			len(got.Tags) != 1 || got.Tags[0] != "production" ||
			len(got.Notes) != 1 || got.Notes[0] != "owned by operations" ||
			got.LastKnownName != "web" ||
			got.LastKnownType != "qemu" {
			t.Fatalf("guest metadata after URL patch = %#v", got)
		}
	})

	t.Run("host", func(t *testing.T) {
		commandsEnabled := true
		store := persistence.GetHostMetadataStore()
		if err := store.Set("host-1", &config.HostMetadata{
			Description:     "edge host",
			Tags:            []string{"edge"},
			Notes:           []string{"maintenance Sunday"},
			CommandsEnabled: &commandsEnabled,
		}); err != nil {
			t.Fatalf("seed host metadata: %v", err)
		}

		handler := NewHostMetadataHandler(mtp)
		req := httptest.NewRequest(
			http.MethodPut,
			"/api/agents/metadata/host-1",
			strings.NewReader(`{"customUrl":"https://host.internal"}`),
		)
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
		}

		got := store.Get("host-1")
		if got == nil ||
			got.CustomURL != "https://host.internal" ||
			got.Description != "edge host" ||
			len(got.Tags) != 1 || got.Tags[0] != "edge" ||
			len(got.Notes) != 1 || got.Notes[0] != "maintenance Sunday" ||
			got.CommandsEnabled == nil || !*got.CommandsEnabled {
			t.Fatalf("host metadata after URL patch = %#v", got)
		}
	})
}

func TestHostMetadataCustomDisplayNamePatch(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	handler := NewHostMetadataHandler(mtp)
	patch := func(body string) (*httptest.ResponseRecorder, config.HostMetadata) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/agents/metadata/host-1", strings.NewReader(body))
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		var meta config.HostMetadata
		if resp.Code == http.StatusOK {
			if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
				t.Fatalf("decode host metadata: %v", err)
			}
		}
		return resp, meta
	}

	if resp, meta := patch(`{"customDisplayName":"  Basement NAS  "}`); resp.Code != http.StatusOK || meta.CustomDisplayName != "Basement NAS" {
		t.Fatalf("save name: status %d, metadata %+v", resp.Code, meta)
	}
	if _, meta := patch(`{"customUrl":"https://nas.internal"}`); meta.CustomDisplayName != "Basement NAS" {
		t.Fatalf("saving the web link changed the name: %+v", meta)
	}
	for _, name := range []string{strings.Repeat("a", 101), `two\nlines`} {
		if resp, _ := patch(`{"customDisplayName":"` + name + `"}`); resp.Code != http.StatusBadRequest {
			t.Fatalf("name %q: status %d, want 400", name, resp.Code)
		}
	}
	if resp, meta := patch(`{"customDisplayName":""}`); resp.Code != http.StatusOK ||
		meta.CustomDisplayName != "" || meta.CustomURL != "https://nas.internal" {
		t.Fatalf("clear name: status %d, metadata %+v", resp.Code, meta)
	}
}

func TestHostMetadataSensorPreferencesPatch(t *testing.T) {
	handler := NewHostMetadataHandler(config.NewMultiTenantPersistence(t.TempDir()))
	patch := func(body string) (*httptest.ResponseRecorder, config.HostMetadata) {
		t.Helper()
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, httptest.NewRequest(http.MethodPut, "/api/agents/metadata/host-1", strings.NewReader(body)))
		var meta config.HostMetadata
		if resp.Code == http.StatusOK {
			if err := json.Unmarshal(resp.Body.Bytes(), &meta); err != nil {
				t.Fatalf("decode host metadata: %v", err)
			}
		}
		return resp, meta
	}

	battery := config.HostSensorPreference{Name: "Battery", History: true}
	resp, meta := patch(`{"sensorPreferences":{"applesmc-isa-0300/temp1":{"name":"  Battery ","history":true},"nvme-pci-0100/temp1":{"name":" "}}}`)
	if resp.Code != http.StatusOK || len(meta.SensorPreferences) != 1 || meta.SensorPreferences["applesmc-isa-0300/temp1"] != battery {
		t.Fatalf("save: status %d, preferences %+v", resp.Code, meta.SensorPreferences)
	}
	if _, meta := patch(`{"customDisplayName":"MacBook"}`); meta.SensorPreferences["applesmc-isa-0300/temp1"] != battery {
		t.Fatalf("saving the machine name changed the sensors: %+v", meta.SensorPreferences)
	}

	overCap := make([]string, 0, config.MaxHostSensorHistory+1)
	for i := 1; i <= config.MaxHostSensorHistory+1; i++ {
		overCap = append(overCap, fmt.Sprintf(`"chip/temp%d":{"history":true}`, i))
	}
	for name, preferences := range map[string]string{
		"long name":       `{"chip/temp1":{"name":"` + strings.Repeat("a", 61) + `"}}`,
		"control in name": `{"chip/temp1":{"name":"two\nlines"}}`,
		"no channel":      `{"temp1":{"history":true}}`,
		"fan":             `{"chip/fan1":{"history":true}}`,
		"control in id":   `{"chi\u0000p/temp1":{"history":true}}`,
		"long id":         `{"` + strings.Repeat("c", 256) + `/temp1":{"history":true}}`,
		"over the cap":    `{` + strings.Join(overCap, ",") + `}`,
	} {
		if resp, _ := patch(`{"sensorPreferences":` + preferences + `}`); resp.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, resp.Code)
		}
	}

	if resp, meta := patch(`{"sensorPreferences":{}}`); resp.Code != http.StatusOK || len(meta.SensorPreferences) != 0 || meta.CustomDisplayName != "MacBook" {
		t.Fatalf("clear: status %d, metadata %+v", resp.Code, meta)
	}
}

func TestHostWebInterfaceMetadataIsTenantIsolated(t *testing.T) {
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	handler := NewHostMetadataHandler(mtp)

	update := func(orgID, customURL string) {
		t.Helper()
		req := httptest.NewRequest(
			http.MethodPut,
			"/api/agents/metadata/shared-host-id",
			strings.NewReader(`{"customUrl":"`+customURL+`"}`),
		)
		req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, orgID))
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("tenant %s update status = %d, body = %s", orgID, resp.Code, resp.Body.String())
		}
	}
	update("tenant-a", "https://tenant-a.internal")
	update("tenant-b", "https://tenant-b.internal")

	for orgID, want := range map[string]string{
		"tenant-a": "https://tenant-a.internal",
		"tenant-b": "https://tenant-b.internal",
	} {
		persistence, err := mtp.GetPersistence(orgID)
		if err != nil {
			t.Fatalf("get persistence for %s: %v", orgID, err)
		}
		got := persistence.GetHostMetadataStore().Get("shared-host-id")
		if got == nil || got.CustomURL != want {
			t.Fatalf("tenant %s metadata = %#v, want URL %q", orgID, got, want)
		}
	}
}

func TestMetadataHandlersUseLiveMonitorStoresForImmediateRoundTrips(t *testing.T) {
	fallbackPersistence := config.NewMultiTenantPersistence(t.TempDir())
	defaultPersistence, err := fallbackPersistence.GetPersistence("default")
	if err != nil {
		t.Fatalf("get default persistence: %v", err)
	}

	t.Run("guest", func(t *testing.T) {
		livePath := t.TempDir()
		liveStore := config.NewGuestMetadataStore(livePath, nil)
		defaultPersistence.SetMetadataStores(liveStore, nil, nil)
		handler := NewGuestMetadataHandler(fallbackPersistence)
		resolvedOrgID := ""
		handler.SetStoreResolver(func(ctx context.Context) *config.GuestMetadataStore {
			resolvedOrgID = GetOrgID(ctx)
			return liveStore
		})

		req := httptest.NewRequest(
			http.MethodPut,
			"/api/guests/metadata/app-container:host:name:app",
			strings.NewReader(`{"customUrl":"https://app.internal"}`),
		)
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("update status = %d, body = %s", resp.Code, resp.Body.String())
		}
		if meta := liveStore.Get("app-container:host:name:app"); meta == nil || meta.CustomURL != "https://app.internal" {
			t.Fatalf("live guest store metadata = %#v", meta)
		}
		if defaultPersistence.GetGuestMetadataStore() != liveStore {
			t.Fatal("persistence and monitor guest stores do not share one live instance")
		}

		// A config import writes the same file out of band, then Reload must
		// refresh the monitor-owned in-memory store rather than a parallel
		// persistence cache.
		importWriter := config.NewGuestMetadataStore(livePath, nil)
		if err := importWriter.Set("imported", &config.GuestMetadata{
			CustomURL: "https://imported.internal",
		}); err != nil {
			t.Fatalf("write imported guest metadata: %v", err)
		}
		tenantContext := context.WithValue(context.Background(), OrgIDContextKey, "tenant-a")
		if err := handler.Reload(tenantContext); err != nil {
			t.Fatalf("reload live guest metadata: %v", err)
		}
		if resolvedOrgID != "tenant-a" {
			t.Fatalf("reload resolved org %q, want tenant-a", resolvedOrgID)
		}
		if meta := liveStore.Get("imported"); meta == nil || meta.CustomURL != "https://imported.internal" {
			t.Fatalf("reloaded live guest store metadata = %#v", meta)
		}
	})

	t.Run("docker", func(t *testing.T) {
		liveStore := config.NewDockerMetadataStore(t.TempDir(), nil)
		defaultPersistence.SetMetadataStores(nil, liveStore, nil)
		handler := NewDockerMetadataHandler(fallbackPersistence)
		handler.SetStoreResolver(func(context.Context) *config.DockerMetadataStore {
			return liveStore
		})

		req := httptest.NewRequest(
			http.MethodPut,
			"/api/docker/metadata/docker-host:container:runtime-id",
			strings.NewReader(`{"customUrl":"https://container.internal"}`),
		)
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("update status = %d, body = %s", resp.Code, resp.Body.String())
		}
		if meta := liveStore.Get("docker-host:container:runtime-id"); meta == nil || meta.CustomURL != "https://container.internal" {
			t.Fatalf("live Docker store metadata = %#v", meta)
		}
		if defaultPersistence.GetDockerMetadataStore() != liveStore {
			t.Fatal("persistence and monitor Docker stores do not share one live instance")
		}
	})

	t.Run("host", func(t *testing.T) {
		liveStore := config.NewHostMetadataStore(t.TempDir(), nil)
		defaultPersistence.SetMetadataStores(nil, nil, liveStore)
		handler := NewHostMetadataHandler(fallbackPersistence)
		handler.SetStoreResolver(func(context.Context) *config.HostMetadataStore {
			return liveStore
		})

		req := httptest.NewRequest(
			http.MethodPut,
			"/api/agents/metadata/agent-live",
			strings.NewReader(`{"customUrl":"https://agent.internal"}`),
		)
		resp := httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("update status = %d, body = %s", resp.Code, resp.Body.String())
		}
		if meta := liveStore.Get("agent-live"); meta == nil || meta.CustomURL != "https://agent.internal" {
			t.Fatalf("live host store metadata = %#v", meta)
		}
		if defaultPersistence.GetHostMetadataStore() != liveStore {
			t.Fatal("persistence and monitor host stores do not share one live instance")
		}
	})
}

// commandsEnabled shares the host metadata record with the notes, tags and
// URL, but it is the administrator's command policy: the admin-only agent
// config route owns it. The metadata routes need only monitoring:write (and no
// administrator for sessions), so they must neither change nor remove it.
func TestAgentMetadataRoutesCannotChangeCommandPolicy(t *testing.T) {
	const writeToken = "agent-metadata-write-scope.12345678"
	cfg := newTestConfigWithTokens(t,
		newTokenRecord(t, writeToken, []string{config.ScopeMonitoringWrite}, nil),
	)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	persistence, err := router.multiTenant.GetPersistence("default")
	if err != nil {
		t.Fatalf("get default persistence: %v", err)
	}
	store := persistence.GetHostMetadataStore()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-API-Token", writeToken)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}

	// The config route refuses this token outright.
	rec := do(http.MethodPatch, "/api/agents/agent/host-off/config", `{"commandsEnabled":true}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), config.ScopeAgentManage) {
		t.Fatalf("config route = %d %q, want 403 naming %s", rec.Code, rec.Body.String(), config.ScopeAgentManage)
	}

	disabled := false
	if err := store.SetCommandsEnabled("host-off", &disabled); err != nil {
		t.Fatalf("seed command policy: %v", err)
	}
	for _, body := range []string{
		`{"commandsEnabled":true}`,
		`{"commandsEnabled":null,"notes":["maintenance Sunday"]}`,
	} {
		rec := do(http.MethodPut, "/api/agents/metadata/host-off", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s = %d, body = %s", body, rec.Code, rec.Body.String())
		}
		var echoed config.HostMetadata
		if err := json.Unmarshal(rec.Body.Bytes(), &echoed); err != nil {
			t.Fatalf("decode PUT %s response: %v", body, err)
		}
		got := store.Get("host-off")
		if got == nil || got.CommandsEnabled == nil || *got.CommandsEnabled ||
			echoed.CommandsEnabled == nil || *echoed.CommandsEnabled {
			t.Fatalf("after PUT %s: stored = %#v, response = %s, want commandsEnabled false", body, got, rec.Body.String())
		}
	}
	if got := store.Get("host-off"); len(got.Notes) != 1 || got.Notes[0] != "maintenance Sunday" {
		t.Fatalf("metadata fields of the same patch were not saved: %#v", got)
	}

	// Without an override the agent keeps its own default; the route must not create one.
	rec = do(http.MethodPut, "/api/agents/metadata/host-default", `{"commandsEnabled":true,"description":"edge"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT without stored policy = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := store.Get("host-default"); got == nil || got.Description != "edge" || got.CommandsEnabled != nil {
		t.Fatalf("metadata route created a command policy: %#v", got)
	}

	// Deleting metadata clears the user's fields and keeps the policy.
	rec = do(http.MethodDelete, "/api/agents/metadata/host-off", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := store.Get("host-off")
	if got == nil || got.CommandsEnabled == nil || *got.CommandsEnabled || len(got.Notes) != 0 {
		t.Fatalf("after DELETE: stored = %#v, want only commandsEnabled false", got)
	}
	rec = do(http.MethodDelete, "/api/agents/metadata/host-default", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE without stored policy = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := store.Get("host-default"); got != nil {
		t.Fatalf("record without a policy survived DELETE: %#v", got)
	}
}
