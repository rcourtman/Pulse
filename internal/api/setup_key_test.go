package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/configapi"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

const setupKeyTestToken = "setup-key-token-123456.12345678"

func newSetupKeyServer(t *testing.T) (*httptest.Server, *config.Config) {
	t.Helper()
	cfg := newTestConfigWithTokens(t,
		newTokenRecord(t, setupKeyTestToken, []string{config.ScopeSetupAssist}, nil),
		newTokenRecord(t, "full-access-token-123.12345678", []string{config.ScopeWildcard}, nil),
		newTokenRecord(t, "settings-token-123456.12345678", []string{config.ScopeSettingsRead, config.ScopeSettingsWrite}, nil),
	)
	server := httptest.NewServer(newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0").Handler())
	t.Cleanup(server.Close)
	return server, cfg
}

func sendWithToken(t *testing.T, server *httptest.Server, token, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Token", token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(answer)
}

func TestSetupKeyReachesOnlyItsOwnRoutes(t *testing.T) {
	handled := false
	handler := func(w http.ResponseWriter, req *http.Request) {
		if admitSetupKeyRequest(w, req) {
			handled = true
		}
	}
	key := newTokenRecord(t, setupKeyTestToken, []string{config.ScopeSetupAssist}, nil)
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

	for _, route := range allRouteAllowlist {
		method, path, hasMethod := strings.Cut(route, " ")
		tryMethods := []string{method}
		if !hasMethod {
			path, tryMethods = route, methods
		}
		if strings.HasSuffix(path, "/") {
			path += "x"
		}
		for _, method := range tryMethods {
			req := httptest.NewRequest(method, strings.NewReplacer("{", "", "}", "").Replace(path), strings.NewReader("{}"))
			attachAPITokenRecord(req, &key)
			lent := getAPITokenRecordFromRequest(req)
			allowed := setupKeyRouteFor(req) != nil

			handled = false
			rec := httptest.NewRecorder()
			handler(rec, req)
			if handled != allowed || (!allowed && rec.Code != http.StatusForbidden) {
				t.Errorf("%s %s: handled = %v, status = %d", method, path, handled, rec.Code)
			}
			for _, scope := range config.AllKnownScopes {
				if !lent.HasScope(scope) || scope == config.ScopeSetupAssist {
					continue
				}
				write := strings.HasSuffix(scope, ":write")
				if !allowed || (write && method == http.MethodGet) || (!strings.HasPrefix(scope, "monitoring:") && !strings.HasPrefix(scope, "settings:")) {
					t.Errorf("%s %s lends scope %s", method, path, scope)
				}
			}
		}
	}
}

func TestSetupKeyIsRefusedWhatItMustNotDo(t *testing.T) {
	server, _ := newSetupKeyServer(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/config/export", `{"passphrase":"a-long-passphrase"}`},
		{http.MethodPost, "/api/config/import", `{}`},
		{http.MethodGet, "/api/security/tokens", ``},
		{http.MethodPost, "/api/security/tokens", `{"scopes":["setup:assist"],"expiresIn":"1h"}`},
		{http.MethodPost, "/api/security/quick-setup", `{"force":true}`},
		{http.MethodPut, "/api/config/nodes/pve-0", `{}`},
		{http.MethodDelete, "/api/config/nodes/pve-0", ``},
		{http.MethodDelete, "/api/notifications/webhooks/one", ``},
		{http.MethodPut, "/api/resources/vm-1/operator-state", `{}`},
		{http.MethodPut, "/api/settings/ai/update", `{}`},
		{http.MethodPost, "/api/updates/apply", `{}`},
		{http.MethodGet, "/api//config/nodes", ``},
		{http.MethodPost, "/api/agent-install-command", `{"type":"host","name":"a","enableCommands":true}`},
		{http.MethodPost, "/api/agent-install-command", `{"type":"host","name":"a","repairAgentId":"b"}`},
		{http.MethodPost, "/api/agent-install-command", `{"type":"pve"}`},
		{http.MethodPost, "/api/setup-script-url", `{"type":"pve","host":"https://pve:8006"}`},
		{http.MethodPost, "/api/system/settings/update", `{"autoUpdateEnabled":true}`},
		{http.MethodPost, "/api/system/settings/update", `{"webhookAllowedPrivateCIDRs":"","AllowedOrigins":"*"}`},
	} {
		if status, body := sendWithToken(t, server, setupKeyTestToken, tc.method, tc.path, tc.body); status != http.StatusForbidden {
			t.Errorf("%s %s = %d %s, want 403", tc.method, tc.path, status, body)
		}
	}
}

func TestSetupKeyReadsSettings(t *testing.T) {
	server, _ := newSetupKeyServer(t)
	for _, path := range []string{"/api/config/nodes", "/api/resources", "/api/agent/fleet-context", "/api/recovery/postures"} {
		if status, body := sendWithToken(t, server, setupKeyTestToken, http.MethodGet, path, ""); status != http.StatusOK {
			t.Errorf("GET %s = %d %s, want 200", path, status, body)
		}
	}
}

func TestSetupKeyDoesNotLockTheGuides(t *testing.T) {
	server, _ := newSetupKeyServer(t)
	if status, body := sendWithToken(t, server, setupKeyTestToken, http.MethodGet, "/docs/API.md", ""); status == http.StatusForbidden {
		t.Errorf("GET /docs/API.md = 403 %s", body)
	}
}

func TestSetupKeyIsShortLivedAndCannotChange(t *testing.T) {
	server, cfg := newSetupKeyServer(t)
	const full, settings = "full-access-token-123.12345678", "settings-token-123456.12345678"
	for _, tc := range []struct {
		name, token, body string
		want              int
	}{
		{"no expiry", full, `{"scopes":["setup:assist"]}`, http.StatusBadRequest},
		{"empty expiry", full, `{"scopes":["setup:assist"],"expiresIn":""}`, http.StatusBadRequest},
		{"two days", full, `{"scopes":["setup:assist"],"expiresIn":"48h"}`, http.StatusBadRequest},
		{"with another scope", full, `{"scopes":["setup:assist","settings:write"],"expiresIn":"24h"}`, http.StatusBadRequest},
		{"from a token without the scope", settings, `{"scopes":["setup:assist"],"expiresIn":"24h"}`, http.StatusForbidden},
		{"one day", full, `{"scopes":["setup:assist"],"expiresIn":"24h"}`, http.StatusOK},
	} {
		if status, body := sendWithToken(t, server, tc.token, http.MethodPost, "/api/security/tokens", tc.body); status != tc.want {
			t.Errorf("%s = %d %s, want %d", tc.name, status, body, tc.want)
		}
	}

	config.Mu.RLock()
	ids := map[string]string{}
	for _, record := range cfg.APITokens {
		ids[strings.Join(record.Scopes, ",")] = record.ID
	}
	config.Mu.RUnlock()
	for from, to := range map[string]string{
		"setup:assist":                 `["settings:write"]`,
		"settings:read,settings:write": `["setup:assist"]`,
	} {
		status, body := sendWithToken(t, server, full, http.MethodPatch, "/api/security/tokens/"+ids[from], `{"scopes":`+to+`}`)
		if status != http.StatusBadRequest {
			t.Errorf("changing %s to %s = %d %s, want 400", from, to, status, body)
		}
	}
}

func TestSetupKeyCannotChangeWhatIsConnected(t *testing.T) {
	server, cfg := newSetupKeyServer(t)
	cluster := config.PVEInstance{
		Name: "home", Host: "https://127.0.0.1:8006", TokenName: "a@pve!a", TokenValue: "saved", VerifySSL: true,
		IsCluster: true, ClusterName: "home",
		ClusterEndpoints: []config.ClusterEndpoint{
			{NodeName: "n1", Host: "https://127.0.0.1:8006", IP: "127.0.0.1"},
			{NodeName: "n2", Host: "https://127.0.0.2:8006", IP: "127.0.0.2"},
		},
	}
	cfg.PVEInstances = []config.PVEInstance{cluster.DeepCopy()}

	status, body := sendWithToken(t, server, setupKeyTestToken, http.MethodPost, "/api/config/nodes",
		`{"type":"pve","name":"test-x","host":"https://127.0.0.2:8006","tokenName":"z@pve!z","tokenValue":"junk","verifySSL":false,"excludeNodes":["n1","n2"]}`)
	if status != http.StatusConflict {
		t.Errorf("adding a cluster member = %d %s, want 409", status, body)
	}
	if len(cfg.PVEInstances) != 1 || !cfg.PVEInstances[0].VerifySSL || len(cfg.PVEInstances[0].ExcludeNodes) != 0 {
		t.Errorf("the saved cluster changed: %+v", cfg.PVEInstances)
	}

	for path, connection := range map[string]string{
		"/api/truenas/connections": `{"id":"one","name":"nas","host":"127.0.0.1","apiKey":"k","username":"u","enabled":true}`,
		"/api/vmware/connections":  `{"id":"one","name":"vc","host":"127.0.0.1","username":"u","password":"p","enabled":true}`,
	} {
		if status, body := sendWithToken(t, server, setupKeyTestToken, http.MethodPost, path, connection); status != http.StatusCreated {
			t.Fatalf("POST %s = %d %s, want 201", path, status, body)
		}
		if status, body := sendWithToken(t, server, setupKeyTestToken, http.MethodPost, path, connection); status != http.StatusConflict {
			t.Errorf("POST %s with a used ID = %d %s, want 409", path, status, body)
		}
	}
}

func TestSetupKeyAgentTokenCarriesNoProxmoxGrant(t *testing.T) {
	server, cfg := newSetupKeyServer(t)
	mint := func(token, name string) *config.APITokenRecord {
		if status, body := sendWithToken(t, server, token, http.MethodPost, "/api/agent-install-command", `{"type":"host","name":"`+name+`"}`); status != http.StatusOK {
			t.Fatalf("install command = %d %s", status, body)
		}
		config.Mu.RLock()
		defer config.Mu.RUnlock()
		for i := range cfg.APITokens {
			if cfg.APITokens[i].Name == name {
				record := cfg.APITokens[i].Clone()
				return &record
			}
		}
		t.Fatalf("no token named %s", name)
		return nil
	}
	req := &configapi.AutoRegisterRequest{Type: "pve", ServerName: "pve", Source: "agent"}

	if !configapi.CanBootstrapProxmoxInstallRegistrationAt(mint("full-access-token-123.12345678", "admin"), req, time.Now()) {
		t.Error("an admin's agent token lost the install grant")
	}
	if configapi.CanBootstrapProxmoxInstallRegistrationAt(mint(setupKeyTestToken, "assistant"), req, time.Now()) {
		t.Error("a setup key's agent token can replace a saved Proxmox connection")
	}
}
