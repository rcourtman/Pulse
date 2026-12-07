package configapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/discovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
)

func newTestConfigHandlers(t *testing.T, cfg *config.Config) *ConfigHandlers {
	t.Helper()

	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.DataPath == "" {
		cfg.DataPath = t.TempDir()
	}
	h := NewConfigHandlers(nil, nil, func() error { return nil }, nil, nil, func() {}, false)
	h.defaultConfig = cfg
	h.defaultPersistence = config.NewConfigPersistence(cfg.DataPath)
	monitor, _, _ := newTestMonitor(t)
	// Stop the manager's background workers on cleanup: a leaked
	// periodicSaveAlerts goroutine logs through the global zerolog logger and
	// races with tests that swap it (e.g. the authorization-refusal contract
	// test under -race).
	alertManager := alerts.NewManager()
	t.Cleanup(alertManager.Stop)
	setUnexportedField(t, monitor, "alertManager", alertManager)
	h.defaultMonitor = monitor

	return h
}

func TestHandleAutoRegisterProxmoxInstallCheckBindsWithoutConsumingGrant(t *testing.T) {
	t.Parallel()
	rawToken := "proxmox-install-check.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeAgentReport}, map[string]string{
		"install_type": "pve",
		"issued_via":   agentInstallIssuedViaConfig,
	})
	cfg := &config.Config{
		DataPath:  t.TempDir(),
		APITokens: []config.APITokenRecord{record},
	}
	handler := newTestConfigHandlers(t, cfg)

	rec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
		Type:              "pve",
		Host:              "https://pve-install.local:8006",
		ServerName:        "pve-install",
		Source:            "agent",
		CheckRegistration: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("registration check status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var response autoRegisterCheckResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode registration check: %v", err)
	}
	if response.Registered || response.SourceExists || !response.CanRegister {
		t.Fatalf("fresh install registration check = %#v, want missing source with completion authority", response)
	}
	if got := cfg.APITokens[0].Metadata["bound_hostname"]; got != "pve-install" {
		t.Fatalf("bound hostname = %q, want pve-install", got)
	}
	if strings.EqualFold(cfg.APITokens[0].Metadata[proxmoxInstallRegistrationCompletedKey], "true") {
		t.Fatal("read-only registration check consumed the one-time install grant")
	}
}

func TestHandleAutoRegisterRejectsWithoutAuth(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "Pulse setup token required\n" {
		t.Fatalf("body = %q, want missing-auth guidance", body)
	}
}

func TestHandleAutoUnregisterRejectsWithoutAuth(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	reqBody := AutoUnregisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		ServerName: "pve.local",
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-unregister", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoUnregister(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "Pulse setup token required\n" {
		t.Fatalf("body = %q, want missing-auth guidance", body)
	}
}

func TestHandleAutoRegisterRejectsInvalidSetupToken(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  "invalid-setup-token",
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "Invalid or expired setup token\n" {
		t.Fatalf("body = %q, want invalid-setup-token guidance", body)
	}
}

func TestHandleAutoRegisterAcceptsWithSetupToken(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance stored, got %d", len(cfg.PVEInstances))
	}
	if cfg.PVEInstances[0].Source != "script" {
		t.Fatalf("source = %q, want script", cfg.PVEInstances[0].Source)
	}
}

func TestHandleAutoRegisterUsesSetupTokenDesiredName(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-NAMED"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt:   time.Now().Add(5 * time.Minute),
		NodeType:    "pve",
		DesiredName: "enacon",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve01.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve01-local",
		TokenValue: "secret-token",
		ServerName: "pve01.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance stored, got %d", len(cfg.PVEInstances))
	}
	// The name the user typed in the add dialog rides the setup token and
	// wins over the node's self-reported hostname.
	if cfg.PVEInstances[0].Name != "enacon" {
		t.Fatalf("name = %q, want the setup token's desired name %q", cfg.PVEInstances[0].Name, "enacon")
	}
}

func TestHandleAutoRegisterKeepsHostnameNameWithoutDesiredName(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-UNNAMED"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve01.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve01-local",
		TokenValue: "secret-token",
		ServerName: "pve01.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance stored, got %d", len(cfg.PVEInstances))
	}
	if cfg.PVEInstances[0].Name != "pve01.local" {
		t.Fatalf("name = %q, want hostname-derived default %q", cfg.PVEInstances[0].Name, "pve01.local")
	}
}

func TestHandleAutoUnregisterAcceptsRecentSetupTokenAndRemovesMatchingPVEInstance(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{{
			Name:      "pve.local",
			Host:      "https://pve.local:8006",
			TokenName: "pulse-monitor@pve!pulse-pve-local",
			Source:    "script",
		}},
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-REMOVE"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		Used:      true,
		NodeType:  "pve",
		Host:      "https://pve.local:8006",
		OrgID:     "default",
	}
	handler.recentSetupTokens[tokenHash] = RecentSetupTokenRecord{
		ExpiresAt: time.Now().Add(1 * time.Minute),
		NodeType:  "pve",
		Host:      "https://pve.local:8006",
		OrgID:     "default",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoUnregisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-unregister", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoUnregister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected PVE instance to be removed, got %d remaining", len(cfg.PVEInstances))
	}

	var resp AutoUnregisterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !resp.Removed {
		t.Fatalf("removed = false, want true")
	}
	if resp.Action != "remove_connection" {
		t.Fatalf("action = %q, want remove_connection", resp.Action)
	}
}

// A setup token is issued for one host, so it must not remove the connection
// at another address, before or after it is spent, whether that connection was
// added by hand or by the setup script.
func TestHandleAutoUnregisterRefusesConnectionAtAnotherHost(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	const tokenValue = "TEMP-TOKEN-OTHER-HOST"
	tokenHash := internalauth.HashAPIToken(tokenValue)

	for _, nodeType := range []string{"pve", "pbs"} {
		for _, spent := range []bool{false, true} {
			cfg := &config.Config{
				DataPath:     tempDir,
				ConfigPath:   tempDir,
				PVEInstances: []config.PVEInstance{{Name: "production", Host: "https://192.0.2.10:8006", TokenName: "pulse@pve!monitor"}},
				PBSInstances: []config.PBSInstance{{Name: "backups", Host: "https://192.0.2.10:8007", TokenName: "pulse@pbs!monitor", Source: "script"}},
			}
			handler := newTestConfigHandlers(t, cfg)

			tokenHost := "https://192.0.2.66:8006"
			otherHost := cfg.PVEInstances[0].Host
			if nodeType == "pbs" {
				tokenHost = "https://192.0.2.66:8007"
				otherHost = cfg.PBSInstances[0].Host
			}
			record := &SetupTokenRecord{
				ExpiresAt: time.Now().Add(5 * time.Minute),
				Used:      spent,
				NodeType:  nodeType,
				Host:      tokenHost,
				OrgID:     "default",
			}
			handler.codeMutex.Lock()
			handler.setupTokens[tokenHash] = record
			if spent {
				handler.recentSetupTokens[tokenHash] = buildRecentSetupTokenRecord(record, time.Now().Add(time.Minute))
			}
			handler.codeMutex.Unlock()

			unregister := func(host string) (int, string) {
				t.Helper()
				body, err := json.Marshal(AutoUnregisterRequest{
					Type:       nodeType,
					Host:       host,
					ServerName: "edge",
					AuthToken:  tokenValue,
					Source:     "script",
				})
				if err != nil {
					t.Fatalf("failed to marshal request: %v", err)
				}
				rec := httptest.NewRecorder()
				handler.HandleAutoUnregister(rec, httptest.NewRequest(http.MethodPost, "/api/auto-unregister", bytes.NewReader(body)))
				return rec.Code, rec.Body.String()
			}

			if code, body := unregister(otherHost); code != http.StatusUnauthorized {
				t.Fatalf("%s spent=%v: another host's connection: status = %d, want 401, body=%s", nodeType, spent, code, body)
			}
			if len(cfg.PVEInstances) != 1 || len(cfg.PBSInstances) != 1 {
				t.Fatalf("%s spent=%v: connections = %d PVE, %d PBS, want both kept", nodeType, spent, len(cfg.PVEInstances), len(cfg.PBSInstances))
			}
			if !spent {
				handler.codeMutex.RLock()
				used := handler.setupTokens[tokenHash].Used
				handler.codeMutex.RUnlock()
				if used {
					t.Fatalf("%s: refused request spent the setup token", nodeType)
				}
			}
			if code, body := unregister(tokenHost); code != http.StatusOK {
				t.Fatalf("%s spent=%v: the token's own host: status = %d, want 200, body=%s", nodeType, spent, code, body)
			}
			if code, body := unregister(otherHost); code != http.StatusUnauthorized {
				t.Fatalf("%s spent=%v: another host's connection in the grace period: status = %d, want 401, body=%s", nodeType, spent, code, body)
			}
			if len(cfg.PVEInstances) != 1 || len(cfg.PBSInstances) != 1 {
				t.Fatalf("%s spent=%v: connections = %d PVE, %d PBS, want both kept", nodeType, spent, len(cfg.PVEInstances), len(cfg.PBSInstances))
			}
		}
	}
}

func TestHandleAutoUnregisterIsIdempotentWhenNodeAlreadyMissing(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-NOOP"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
		Host:      "https://pve.local:8006",
		OrgID:     "default",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoUnregisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-unregister", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoUnregister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp AutoUnregisterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Removed {
		t.Fatalf("removed = true, want false")
	}
	if resp.Action != "noop" {
		t.Fatalf("action = %q, want noop", resp.Action)
	}
}

func TestHandleAutoRegisterCheckRegistrationUsesCanonicalCandidateHosts(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{
				Name:   "pve-node-1",
				Host:   "https://10.0.0.5:8006",
				Source: "agent",
			},
		},
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-CHECK"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:              "pve",
		Host:              "https://pve.local:8006",
		CandidateHosts:    []string{"https://pve.local:8006", "https://10.0.0.5:8006"},
		ServerName:        "pve-node-1",
		AuthToken:         tokenValue,
		Source:            "agent",
		CheckRegistration: true,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var response struct {
		Registered bool `json:"registered"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Registered {
		t.Fatalf("expected registered=true, got %#v", response)
	}
}

func TestHandleAutoRegisterCheckRegistrationReturnsFalseForMissingNode(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN-CHECK-MISSING"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:              "pve",
		Host:              "https://pve.local:8006",
		ServerName:        "pve-node-1",
		AuthToken:         tokenValue,
		Source:            "agent",
		CheckRegistration: true,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var response struct {
		Registered bool `json:"registered"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Registered {
		t.Fatalf("expected registered=false, got %#v", response)
	}
}

func TestAutoRegisteredPVEInstanceExistsTreatsClusterEndpointAsRegisteredWhenPrimaryDisconnected(t *testing.T) {
	t.Parallel()
	instances := []config.PVEInstance{
		{
			Name:        "delly",
			Host:        "https://delly:8006",
			ClusterName: "homelab",
			IsCluster:   true,
			ClusterEndpoints: []config.ClusterEndpoint{
				{
					NodeName: "minipc",
					Host:     "https://minipc:8006",
					IP:       "192.168.0.134",
				},
			},
		},
	}
	connStatuses := map[string]bool{
		"delly": false,
	}

	if !autoRegisteredPVEInstanceExists(instances, connStatuses, []string{"https://192.168.0.134:8006"}) {
		t.Fatal("expected covered cluster endpoint to remain registered even while primary connection is disconnected")
	}
}

func TestAutoRegisteredPVEInstanceExistsAllowsPrimaryDisconnectedRepair(t *testing.T) {
	t.Parallel()
	instances := []config.PVEInstance{
		{
			Name:        "delly",
			Host:        "https://delly:8006",
			ClusterName: "homelab",
			IsCluster:   true,
			ClusterEndpoints: []config.ClusterEndpoint{
				{
					NodeName: "minipc",
					Host:     "https://minipc:8006",
					IP:       "192.168.0.134",
				},
			},
		},
	}
	connStatuses := map[string]bool{
		"delly": false,
	}

	if autoRegisteredPVEInstanceExists(instances, connStatuses, []string{"https://delly:8006"}) {
		t.Fatal("expected primary configured connection to be repairable when monitor confirms it is disconnected")
	}
}

func TestHandleAutoRegisterRejectsMissingSource(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "source is required\n" {
		t.Fatalf("body = %q, want canonical missing-source guidance", body)
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected missing-source request to persist nothing, got %d nodes", len(cfg.PVEInstances))
	}
}

func TestHandleAutoRegisterRejectsMissingServerName(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "Missing required canonical auto-register fields: serverName\n" {
		t.Fatalf("body = %q, want canonical missing-serverName guidance", body)
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected missing-serverName request to persist nothing, got %d nodes", len(cfg.PVEInstances))
	}
}

func TestHandleAutoRegisterRejectsMismatchedCompletionPayload(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "tokenId and tokenValue must be provided together\n" {
		t.Fatalf("body = %q, want canonical completion-payload guidance", body)
	}
}

func TestHandleAutoRegisterRejectsUnknownSource(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!token",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "manual",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected unknown-source request to persist nothing, got %d nodes", len(cfg.PVEInstances))
	}
}

func TestHandleAutoRegisterRejectsUnknownType(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pmg",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pmg",
		Host:       "https://pmg.local:8006",
		TokenID:    "pulse-monitor@pmg!token",
		TokenValue: "secret-token",
		ServerName: "pmg.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 0 || len(cfg.PBSInstances) != 0 {
		t.Fatalf("expected unknown-type request to persist nothing, got %d PVE and %d PBS nodes", len(cfg.PVEInstances), len(cfg.PBSInstances))
	}
}

func TestHandleAutoRegisterAcceptsSecureCallerProvidedTokenWithoutCredentials(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-server",
		TokenValue: "created-locally",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "agent",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance stored, got %d", len(cfg.PVEInstances))
	}
	if cfg.PVEInstances[0].TokenName != "pulse-monitor@pve!pulse-server" {
		t.Fatalf("tokenName = %q, want caller-provided token id", cfg.PVEInstances[0].TokenName)
	}
	if cfg.PVEInstances[0].TokenValue != "created-locally" {
		t.Fatalf("tokenValue = %q, want caller-provided token value", cfg.PVEInstances[0].TokenValue)
	}
	if cfg.PVEInstances[0].Source != "agent" {
		t.Fatalf("source = %q, want agent", cfg.PVEInstances[0].Source)
	}
}

func TestHandleAutoRegisterReturnsCanonicalNodeIdentity(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://192.0.2.10:8006",
		TokenID:    "pulse-monitor@pve!pulse-node-1",
		TokenValue: "secret-token",
		ServerName: "pve-node-1",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var response struct {
		Status     string `json:"status"`
		Message    string `json:"message"`
		Type       string `json:"type"`
		Source     string `json:"source"`
		Host       string `json:"host"`
		NodeID     string `json:"nodeId"`
		NodeName   string `json:"nodeName"`
		TokenID    string `json:"tokenId"`
		TokenValue string `json:"tokenValue"`
		Action     string `json:"action"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if response.Type != "pve" {
		t.Fatalf("type = %q, want pve", response.Type)
	}
	if response.Source != "script" {
		t.Fatalf("source = %q, want script", response.Source)
	}
	if response.Host != "https://192.0.2.10:8006" {
		t.Fatalf("host = %q, want normalized host", response.Host)
	}
	if response.NodeID != "pve-node-1" {
		t.Fatalf("nodeId = %q, want canonical node identity", response.NodeID)
	}
	if response.NodeName != "pve-node-1" {
		t.Fatalf("nodeName = %q, want canonical node identity", response.NodeName)
	}
	if response.Message != "Node pve-node-1 registered successfully at https://192.0.2.10:8006" {
		t.Fatalf("message = %q", response.Message)
	}
	if response.Action != "use_token" {
		t.Fatalf("action = %q, want use_token", response.Action)
	}
	if response.TokenID != "pulse-monitor@pve!pulse-node-1" {
		t.Fatalf("tokenId = %q", response.TokenID)
	}
	if response.TokenValue != "secret-token" {
		t.Fatalf("tokenValue = %q", response.TokenValue)
	}
}

func TestBuildAutoRegisterEventDataUsesCanonicalIdentity(t *testing.T) {
	t.Parallel()
	req := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://192.0.2.10:8006",
		TokenID:    "pulse-monitor@pve!pulse-node-1",
		ServerName: "pve-node-1",
	}

	event := buildAutoRegisterEventData(req, "https://pve.local:8006", "pve-node-1 (2)", "pulse-monitor@pve!pulse-node-1")

	if got := event["host"]; got != "https://pve.local:8006" {
		t.Fatalf("host = %#v, want normalized stored host", got)
	}
	if got := event["name"]; got != "pve-node-1 (2)" {
		t.Fatalf("name = %#v, want canonical stored node name", got)
	}
	if got := event["nodeId"]; got != "pve-node-1 (2)" {
		t.Fatalf("nodeId = %#v, want canonical stored node identity", got)
	}
	if got := event["nodeName"]; got != "pve-node-1 (2)" {
		t.Fatalf("nodeName = %#v, want canonical stored node identity", got)
	}
	if got := event["tokenId"]; got != "pulse-monitor@pve!pulse-node-1" {
		t.Fatalf("tokenId = %#v, want explicit token id", got)
	}
	if got := event["verifySSL"]; got != true {
		t.Fatalf("verifySSL = %#v, want true", got)
	}
}

func TestHandleAutoRegisterPreservesExplicitAgentSource(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  tokenValue,
		Source:     "agent",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance stored, got %d", len(cfg.PVEInstances))
	}
	if cfg.PVEInstances[0].Source != "agent" {
		t.Fatalf("source = %q, want explicit agent source preserved", cfg.PVEInstances[0].Source)
	}
}

func TestHandleAutoRegisterSelectsReachableFallbackCandidateHost(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	pveServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer pveServer.Close()

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	const setupToken = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(setupToken)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:           "pve",
		Host:           "https://127.0.0.1:1",
		CandidateHosts: []string{pveServer.URL},
		TokenID:        "pulse-monitor@pve!pulse-fallback-node",
		TokenValue:     "secret-token",
		ServerName:     "pve-node-1",
		AuthToken:      setupToken,
		Source:         "agent",
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAutoRegister(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("registration failed: status=%d, body=%s", rec.Code, rec.Body.String())
	}

	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance, got %d", len(cfg.PVEInstances))
	}

	expectedHost, err := normalizeNodeHost(pveServer.URL, "pve")
	if err != nil {
		t.Fatalf("failed to normalize expected host: %v", err)
	}
	if cfg.PVEInstances[0].Host != expectedHost {
		t.Fatalf("selected host = %q, want reachable fallback %q", cfg.PVEInstances[0].Host, expectedHost)
	}

	expectedFP, err := tlsutil.FetchFingerprint(pveServer.URL)
	if err != nil {
		t.Fatalf("failed to fetch expected fingerprint: %v", err)
	}
	if cfg.PVEInstances[0].Fingerprint != expectedFP {
		t.Fatalf("fingerprint = %q, want %q", cfg.PVEInstances[0].Fingerprint, expectedFP)
	}
	if !cfg.PVEInstances[0].VerifySSL {
		t.Fatal("expected verifySSL to be enabled when fallback fingerprint capture succeeds")
	}

	var response struct {
		Host string `json:"host"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if response.Host != expectedHost {
		t.Fatalf("response host = %q, want %q", response.Host, expectedHost)
	}
}

func TestHandleAutoRegister_AllowsNewCountedSystemWithCapsRetired(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	setMaxMonitoredSystemsLicenseForTests(t, 1)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{
				Name:   "existing-node",
				Host:   "https://pve-existing.local:8006",
				Source: "manual",
			},
		},
	}
	handler := newTestConfigHandlers(t, cfg)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "existing-node",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "existing-node",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"existing-node"},
				},
			},
		},
	})
	monitor := &monitoring.Monitor{}
	monitor.SetResourceStore(unifiedresources.NewMonitorAdapter(registry))
	handler.defaultMonitor = monitor

	const tokenValue = "LIMIT-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve-new.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve-new.local",
		AuthToken:  tokenValue,
		Source:     "script",
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleAutoRegisterRejectsRemovedBodyTokenContract(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	record, err := config.NewAPITokenRecord("org-bound-body-token-123.12345678", "org-bound", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("new api token record: %v", err)
	}
	record.OrgID = "org-a"

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		APITokens:  []config.APITokenRecord{*record},
	}

	handler := newTestConfigHandlers(t, cfg)

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!pulse-pve-local",
		TokenValue: "secret-token",
		ServerName: "pve.local",
		AuthToken:  "org-bound-body-token-123.12345678",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "org-b"))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected no PVE instances stored on removed body-token contract, got %d", len(cfg.PVEInstances))
	}
}

func TestHandleAutoRegisterRejectsRemovedHeaderTokenContract(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	record, err := config.NewAPITokenRecord("org-bound-header-token-123.12345678", "org-bound", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("new api token record: %v", err)
	}
	record.OrgID = "org-a"

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		APITokens:  []config.APITokenRecord{*record},
	}

	handler := newTestConfigHandlers(t, cfg)

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://pve.local:8006",
		TokenID:    "pulse-monitor@pve!token",
		TokenValue: "secret-token",
		ServerName: "pve.local",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	req.Header.Set("X-API-Token", "org-bound-header-token-123.12345678")
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "org-b"))
	rec := httptest.NewRecorder()

	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("expected no PVE instances stored on org mismatch, got %d", len(cfg.PVEInstances))
	}
}

func TestHandleAutoRegisterRejectsNonCanonicalTokenID(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{
				Name:        "homelab",
				ClusterName: "cluster-A",
				IsCluster:   true,
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeName: "minipc", Host: "https://10.0.0.5:8006"},
				},
			},
		},
	}
	handler := newTestConfigHandlers(t, cfg)

	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.5:8006",
		TokenID:    "pulse@pve!token",
		TokenValue: "secret",
		ServerName: "minipc",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleAutoRegister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected canonical cluster instance to remain unchanged, got %d", len(cfg.PVEInstances))
	}
	cluster := cfg.PVEInstances[0]
	if got := cluster.TokenName; got != "" {
		t.Fatalf("TokenName = %q, want empty unchanged token id", got)
	}
	if got := cluster.TokenValue; got != "" {
		t.Fatalf("TokenValue = %q, want empty unchanged token value", got)
	}
}

// TestDisambiguateNodeName verifies that duplicate hostnames get disambiguated
// with their IP address appended. Issue #891.
func TestDisambiguateNodeName(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{Name: "px1", Host: "https://10.0.1.100:8006"},
		},
	}

	handler := newTestConfigHandlers(t, cfg)

	tests := []struct {
		name     string
		nodeName string
		host     string
		nodeType string
		want     string
	}{
		{
			name:     "unique name unchanged",
			nodeName: "px2",
			host:     "https://10.0.2.200:8006",
			nodeType: "pve",
			want:     "px2", // No disambiguation needed
		},
		{
			name:     "duplicate name gets IP appended",
			nodeName: "px1",
			host:     "https://10.0.2.224:8006",
			nodeType: "pve",
			want:     "px1 (10.0.2.224)", // Disambiguated with IP
		},
		{
			name:     "same host same name is not duplicate",
			nodeName: "px1",
			host:     "https://10.0.1.100:8006", // Same host as existing
			nodeType: "pve",
			want:     "px1", // Same host = same node, no disambiguation
		},
		{
			name:     "empty name unchanged",
			nodeName: "",
			host:     "https://10.0.3.100:8006",
			nodeType: "pve",
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := handler.disambiguateNodeName(context.Background(), tt.nodeName, tt.host, tt.nodeType)
			if got != tt.want {
				t.Errorf("disambiguateNodeName() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestAutoRegisterDuplicateHostnameSeparateNodes verifies that two Proxmox hosts
// with the same hostname but different IPs are stored as separate nodes.
// This is a regression test for Issue #891.
func TestAutoRegisterDuplicateHostnameSeparateNodes(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
	}

	handler := newTestConfigHandlers(t, cfg)

	// Create setup token
	const tokenValue = "TEMP-TOKEN"
	tokenHash := internalauth.HashAPIToken(tokenValue)

	// Register first node "px1" at 10.0.1.100
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody1 := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.1.100:8006",
		TokenID:    "pulse-monitor@pve!pulse-px1-a",
		TokenValue: "secret-token-1",
		ServerName: "px1",
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body1, _ := json.Marshal(reqBody1)
	req1 := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body1))
	rec1 := httptest.NewRecorder()
	handler.HandleAutoRegister(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("first registration failed: status=%d, body=%s", rec1.Code, rec1.Body.String())
	}

	// Register second node "px1" at 10.0.2.224 (same hostname, different host)
	handler.codeMutex.Lock()
	handler.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt: time.Now().Add(5 * time.Minute),
		NodeType:  "pve",
	}
	handler.codeMutex.Unlock()

	reqBody2 := AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.2.224:8006",
		TokenID:    "pulse-monitor@pve!pulse-px1-b",
		TokenValue: "secret-token-2",
		ServerName: "px1", // Same hostname as first node
		AuthToken:  tokenValue,
		Source:     "script",
	}

	body2, _ := json.Marshal(reqBody2)
	req2 := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body2))
	rec2 := httptest.NewRecorder()
	handler.HandleAutoRegister(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("second registration failed: status=%d, body=%s", rec2.Code, rec2.Body.String())
	}

	// Verify we have TWO separate nodes (regression test for Issue #891)
	if len(cfg.PVEInstances) != 2 {
		t.Fatalf("expected 2 PVE instances, got %d (duplicate hostnames were incorrectly merged!)", len(cfg.PVEInstances))
	}

	// Verify the names are disambiguated
	node1 := cfg.PVEInstances[0]
	node2 := cfg.PVEInstances[1]

	if node1.Host == node2.Host {
		t.Error("both nodes have the same host - they should be different!")
	}

	// First node should keep original name, second should be disambiguated
	if node1.Name != "px1" {
		t.Errorf("first node name = %q, want %q", node1.Name, "px1")
	}

	if node2.Name != "px1 (10.0.2.224)" {
		t.Errorf("second node name = %q, want %q (should be disambiguated)", node2.Name, "px1 (10.0.2.224)")
	}
}

// TestExtractHostIP verifies the IP extraction from host URLs.
func TestExtractHostIP(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		hostURL  string
		expected string
	}{
		{
			name:     "IP-based URL",
			hostURL:  "https://192.168.1.100:8006",
			expected: "192.168.1.100",
		},
		{
			name:     "hostname URL returns empty",
			hostURL:  "https://pve.local:8006",
			expected: "",
		},
		{
			name:     "IPv6 URL",
			hostURL:  "https://[::1]:8006",
			expected: "::1",
		},
		{
			name:     "empty URL",
			hostURL:  "",
			expected: "",
		},
		{
			name:     "invalid URL",
			hostURL:  "not-a-url",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractHostIP(tt.hostURL)
			if got != tt.expected {
				t.Errorf("extractHostIP(%q) = %q, want %q", tt.hostURL, got, tt.expected)
			}
		})
	}
}

// TestHandleAutoRegisterInstallGrantIsPerCanonicalType pins the wire contract
// for #1644 on a combined PVE+PBS host: the install token's source-creation
// grant is spent per canonical type, so the PBS leg still answers
// canRegister=true and completes after the PVE leg consumed its own grant,
// while a repeat of either type is refused. Consumption used to be recorded per
// token, which turned the second product of a supported deployment into a 403
// and an installer error banner over a successful first registration.
func TestHandleAutoRegisterInstallGrantIsPerCanonicalType(t *testing.T) {
	t.Parallel()
	stubAutoRegisterNetworkDeps(t)

	rawToken := "install-per-type-grant.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeAgentReport}, map[string]string{
		"install_type": agentInstallTypeHost,
		"issued_via":   agentInstallIssuedViaConfig,
	})
	cfg := &config.Config{
		DataPath:  t.TempDir(),
		APITokens: []config.APITokenRecord{record},
	}
	handler := newTestConfigHandlers(t, cfg)

	for _, leg := range []struct {
		nodeType string
		host     string
		tokenID  string
	}{
		{nodeType: "pve", host: "https://per-type.local:8006", tokenID: "pulse-monitor@pve!pulse-per-type"},
		{nodeType: "pbs", host: "https://per-type.local:8007", tokenID: "pulse-monitor@pbs!pulse-per-type"},
	} {
		checkRec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
			Type:              leg.nodeType,
			Host:              leg.host,
			ServerName:        "per-type",
			Source:            "agent",
			CheckRegistration: true,
		})
		if checkRec.Code != http.StatusOK {
			t.Fatalf("%s registration check status = %d, body=%s", leg.nodeType, checkRec.Code, checkRec.Body.String())
		}
		var check autoRegisterCheckResponse
		if err := json.Unmarshal(checkRec.Body.Bytes(), &check); err != nil {
			t.Fatalf("decode %s registration check: %v", leg.nodeType, err)
		}
		if !check.CanRegister {
			t.Fatalf("%s leg reported canRegister=false; the per-type grant was not available", leg.nodeType)
		}

		registerRec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
			Type:       leg.nodeType,
			Host:       leg.host,
			TokenID:    leg.tokenID,
			TokenValue: "proxmox-secret-" + leg.nodeType,
			ServerName: "per-type",
			Source:     "agent",
		})
		if registerRec.Code != http.StatusOK {
			t.Fatalf("%s registration status = %d, body=%s", leg.nodeType, registerRec.Code, registerRec.Body.String())
		}
	}

	if len(cfg.PVEInstances) != 1 || len(cfg.PBSInstances) != 1 {
		t.Fatalf("combined host sources = %d PVE / %d PBS, want 1 each", len(cfg.PVEInstances), len(cfg.PBSInstances))
	}

	// Both grants are now spent. A third create of either type is refused, and
	// the read-only check reports the refusal before the agent touches local
	// Proxmox credentials.
	for _, nodeType := range []string{"pve", "pbs"} {
		port := "8006"
		if nodeType == "pbs" {
			port = "8007"
		}
		host := "https://per-type-replay.local:" + port

		checkRec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
			Type:              nodeType,
			Host:              host,
			ServerName:        "per-type",
			Source:            "agent",
			CheckRegistration: true,
		})
		if checkRec.Code != http.StatusOK {
			t.Fatalf("%s replay check status = %d, body=%s", nodeType, checkRec.Code, checkRec.Body.String())
		}
		var check autoRegisterCheckResponse
		if err := json.Unmarshal(checkRec.Body.Bytes(), &check); err != nil {
			t.Fatalf("decode %s replay check: %v", nodeType, err)
		}
		if check.CanRegister {
			t.Fatalf("%s replay check reported canRegister=true for a spent grant", nodeType)
		}

		replayRec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
			Type:       nodeType,
			Host:       host,
			TokenID:    "pulse-monitor@" + nodeType + "!pulse-per-type-replay",
			TokenValue: "proxmox-secret-replay",
			ServerName: "per-type",
			Source:     "agent",
		})
		if replayRec.Code != http.StatusForbidden {
			t.Fatalf("%s replay status = %d, want 403; body=%s", nodeType, replayRec.Code, replayRec.Body.String())
		}
	}
	if len(cfg.PVEInstances) != 1 || len(cfg.PBSInstances) != 1 {
		t.Fatalf("spent grants created extra sources: %d PVE / %d PBS", len(cfg.PVEInstances), len(cfg.PBSInstances))
	}
}

func TestAutoRegistrationEventsStayWithRequestOrganization(t *testing.T) {
	t.Parallel()
	for _, orgID := range []string{"org-a", "default", ""} {
		t.Run("org="+orgID, func(t *testing.T) {
			hub := websocket.NewHub(nil)
			owner, other := tenantEventConnections(t, hub, orgID)
			h := NewConfigHandlers(nil, nil, nil, hub, nil, nil, false)
			monitor, _, _ := newTestMonitor(t)
			service := discovery.NewService(nil, orgID, time.Hour, "auto", nil)
			service.Stop()
			setUnexportedField(t, monitor, "discoveryService", service)
			h.defaultMonitor = monitor
			ctx := context.WithValue(context.Background(), apicontext.OrgIDContextKey, orgID)
			req := &AutoRegisterRequest{Type: "pve", Source: "script"}
			h.notifyAutoRegistrationSuccess(ctx, req, "192.0.2.10", "node-a", "token-id", true)
			h.notifyAutoRegistrationSuccess(ctx, req, "192.0.2.10", "node-a", "token-id", false)
			h.notifyAutoUnregisterSuccess(ctx, &AutoUnregisterRequest{Type: "pve"})
			assertTenantEvents(t, owner, other,
				"node_auto_registered", "discovery_update", "nodes_changed", "discovery_update", "node_deleted", "discovery_update")
		})
	}
}
