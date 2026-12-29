package configapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestHandleAddNode(t *testing.T) {
	t.Parallel()
	tempDir, err := os.MkdirTemp("", "pulse-add-node-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Pre-populate with one node to test duplicate detection
	dummyCfg := &config.Config{
		PVEInstances: []config.PVEInstance{
			// Host must be normalized (https + port) for duplicate check to work
			{Name: "existing", Host: "https://10.0.0.1:8006"},
		},
	}
	dummyCfg.DataPath = tempDir

	// Create handler
	handler := newTestConfigHandlers(t, dummyCfg)

	tests := []struct {
		name           string
		requestBody    map[string]interface{}
		expectedStatus int
		verifyConfig   func(*testing.T, *config.Config)
	}{
		{
			name: "fail_missing_name",
			requestBody: map[string]interface{}{
				"type":     "pve",
				"host":     "10.0.0.2",
				"user":     "root@pam",
				"password": "password",
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name: "fail_missing_type",
			requestBody: map[string]interface{}{
				"name":     "test-newnode",
				"host":     "10.0.0.2",
				"user":     "root@pam",
				"password": "password",
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name: "fail_missing_host",
			requestBody: map[string]interface{}{
				"name":     "test-newnode",
				"type":     "pve",
				"user":     "root@pam",
				"password": "password",
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name: "fail_invalid_ip",
			requestBody: map[string]interface{}{
				"name":     "test-invalidip",
				"type":     "pve",
				"host":     "999.999.999.999",
				"user":     "root@pam",
				"password": "password",
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name: "fail_duplicate_host",
			requestBody: map[string]interface{}{
				"name":     "test-duplicate",
				"type":     "pve",
				"host":     "10.0.0.1", // Will normalize to https://10.0.0.1:8006 and match existing
				"user":     "root@pam",
				"password": "password",
			},
			expectedStatus: http.StatusConflict,
		},
		{
			name: "fail_missing_auth",
			requestBody: map[string]interface{}{
				"name": "test-noauth",
				"type": "pve",
				"host": "10.0.0.2",
				// No user/pass
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name: "success_add_pve_password",
			requestBody: map[string]interface{}{
				"name":     "test-new-pve",
				"type":     "pve",
				"host":     "10.0.0.2",
				"user":     "root@pam",
				"password": "secret",
			},
			expectedStatus: http.StatusCreated,
			verifyConfig: func(t *testing.T, c *config.Config) {
				found := false
				for _, node := range c.PVEInstances {
					if node.Name == "test-new-pve" {
						found = true
						if node.Password != "secret" {
							t.Errorf("expected password 'secret', got '%s'", node.Password)
						}
						// Verify host normalization
						if node.Host != "https://10.0.0.2:8006" {
							t.Errorf("expected normalized host, got '%s'", node.Host)
						}
						break
					}
				}
				if !found {
					t.Error("new PVE node not found in config")
				}
			},
		},
		{
			name: "success_add_pve_token",
			requestBody: map[string]interface{}{
				"name":       "test-token-pve",
				"type":       "pve",
				"host":       "10.0.0.3",
				"tokenName":  "root@pam!token",
				"tokenValue": "abcdef",
			},
			expectedStatus: http.StatusCreated,
			verifyConfig: func(t *testing.T, c *config.Config) {
				found := false
				for _, node := range c.PVEInstances {
					if node.Name == "test-token-pve" {
						found = true
						if node.TokenValue != "abcdef" {
							t.Errorf("expected token 'abcdef', got '%s'", node.TokenValue)
						}
						break
					}
				}
				if !found {
					t.Error("new PVE node (token) not found in config")
				}
			},
		},
		{
			name: "success_add_pve_token_aliases",
			requestBody: map[string]interface{}{
				"name":        "test-token-alias-pve",
				"type":        "pve",
				"host":        "10.0.0.4",
				"tokenId":     "root@pam!alias",
				"tokenSecret": "alias-secret",
			},
			expectedStatus: http.StatusCreated,
			verifyConfig: func(t *testing.T, c *config.Config) {
				for _, node := range c.PVEInstances {
					if node.Name == "test-token-alias-pve" {
						if node.TokenName != "root@pam!alias" {
							t.Errorf("expected token name alias to persist, got %q", node.TokenName)
						}
						if node.TokenValue != "alias-secret" {
							t.Errorf("expected token secret alias to persist, got %q", node.TokenValue)
						}
						return
					}
				}
				t.Error("new PVE node (token aliases) not found in config")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, _ := json.Marshal(tt.requestBody)
			req := httptest.NewRequest("POST", "/api/config/nodes", bytes.NewBuffer(body))
			w := httptest.NewRecorder()

			handler.HandleAddNode(w, req)

			if w.Code != tt.expectedStatus {
				t.Errorf("handler returned wrong status code: got %v want %v", w.Code, tt.expectedStatus)
			}

			if tt.verifyConfig != nil {
				tt.verifyConfig(t, dummyCfg)
			}
		})
	}
}

func TestNodeConfigRequestNormalizeTokenAliases(t *testing.T) {
	t.Parallel()
	req := NodeConfigRequest{
		TokenID:     " root@pam!token ",
		TokenSecret: " secret ",
	}
	req.normalizeTokenAliases()

	if req.TokenName != "root@pam!token" {
		t.Fatalf("TokenName = %q, want tokenId alias", req.TokenName)
	}
	if req.TokenValue != "secret" {
		t.Fatalf("TokenValue = %q, want tokenSecret alias", req.TokenValue)
	}

	req = NodeConfigRequest{
		TokenName:   " root@pam!canonical ",
		TokenValue:  " canonical-secret ",
		TokenID:     "root@pam!alias",
		TokenSecret: "alias-secret",
	}
	req.normalizeTokenAliases()

	if req.TokenName != "root@pam!canonical" || req.TokenValue != "canonical-secret" {
		t.Fatalf("canonical token fields must win over aliases, got name=%q value=%q", req.TokenName, req.TokenValue)
	}
}

func TestHandleAddNode_PBSTurnkeyTokenCreationUsesCanonicalPulseURL(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()

	var createdTokenPath string
	pbsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/access/ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]string{
					"ticket":              "pbs-ticket",
					"CSRFPreventionToken": "csrf-token",
				},
			})
		case "/api2/json/access/users":
			w.WriteHeader(http.StatusOK)
		case "/api2/json/access/acl":
			if r.Method != http.MethodPut {
				http.Error(w, "Path not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/api2/json/access/users/pulse-monitor@pbs/token/pulse-public-example-com":
			createdTokenPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]string{
					"tokenid": "pulse-monitor@pbs!pulse-public-example-com",
					"value":   "pbs-secret",
				},
			})
		default:
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer pbsServer.Close()

	cfg := &config.Config{
		DataPath:     tempDir,
		ConfigPath:   tempDir,
		PublicURL:    "https://public.example.com",
		FrontendPort: 7655,
	}
	handler := newTestConfigHandlers(t, cfg)

	body, _ := json.Marshal(map[string]any{
		"name":     "test-pbs",
		"type":     "pbs",
		"host":     pbsServer.URL,
		"user":     "root@pam",
		"password": "secret",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	req.Host = "127.0.0.1:7655"
	rec := httptest.NewRecorder()

	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if createdTokenPath != "/api2/json/access/users/pulse-monitor@pbs/token/pulse-public-example-com" {
		t.Fatalf("created token path = %q, want canonical public-url token scope", createdTokenPath)
	}
	if len(cfg.PBSInstances) != 1 {
		t.Fatalf("expected 1 PBS instance, got %d", len(cfg.PBSInstances))
	}
	if got := cfg.PBSInstances[0].TokenName; got != "pulse-monitor@pbs!pulse-public-example-com" {
		t.Fatalf("TokenName = %q, want canonical public-url token identity", got)
	}
	if got := cfg.PBSInstances[0].TokenValue; got != "pbs-secret" {
		t.Fatalf("TokenValue = %q, want returned token secret", got)
	}
	if got := cfg.PBSInstances[0].Password; got != "" {
		t.Fatalf("Password = %q, want cleared after turnkey token creation", got)
	}
}

func TestHandleAddNode_PBSTurnkeyTokenCreationHonorsRequestTLSPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		tls         func(leaf []byte) map[string]any
		wantContact bool
	}{
		{
			name: "verify ssl rejects untrusted certificate",
			tls:  func([]byte) map[string]any { return map[string]any{"verifySSL": true} },
		},
		{
			name: "pinned fingerprint rejects other certificate",
			tls:  func([]byte) map[string]any { return map[string]any{"fingerprint": strings.Repeat("ab", 32)} },
		},
		{
			name: "pinned fingerprint accepts matching certificate",
			tls: func(leaf []byte) map[string]any {
				sum := sha256.Sum256(leaf)
				return map[string]any{"verifySSL": true, "fingerprint": hex.EncodeToString(sum[:])}
			},
			wantContact: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tempDir := t.TempDir()

			// The turnkey login carries the operator's PBS password, so an
			// endpoint that fails the requested TLS policy must never see it.
			var logins atomic.Int32
			pbsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				logins.Add(1)
				http.Error(w, "authentication failure", http.StatusUnauthorized)
			}))
			defer pbsServer.Close()

			cfg := &config.Config{
				DataPath:     tempDir,
				ConfigPath:   tempDir,
				PublicURL:    "https://public.example.com",
				FrontendPort: 7655,
			}
			handler := newTestConfigHandlers(t, cfg)

			payload := map[string]any{
				"name":     "test-pbs",
				"type":     "pbs",
				"host":     pbsServer.URL,
				"user":     "root@pam",
				"password": "secret",
			}
			for key, value := range tc.tls(pbsServer.Certificate().Raw) {
				payload[key] = value
			}
			body, _ := json.Marshal(payload)

			req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
			req.Host = "127.0.0.1:7655"
			rec := httptest.NewRecorder()

			handler.HandleAddNode(rec, req)

			if got := logins.Load() > 0; got != tc.wantContact {
				t.Fatalf("PBS endpoint contacted = %v (%d request(s)), want %v", got, logins.Load(), tc.wantContact)
			}
		})
	}
}

func TestHandleAddNode_AllowsNewCountedSystemWithCapsRetired(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	setMaxMonitoredSystemsLicenseForTests(t, 1)

	tempDir, err := os.MkdirTemp("", "pulse-add-node-limit-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	cfg := &config.Config{
		DataPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{Name: "existing", Host: "https://10.0.0.1:8006"},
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
				Name:   "existing",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "existing",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"existing"},
				},
			},
		},
	})
	monitor := &monitoring.Monitor{}
	monitor.SetResourceStore(unifiedresources.NewMonitorAdapter(registry))
	handler.defaultMonitor = monitor

	body, _ := json.Marshal(map[string]any{
		"name":     "new-node",
		"type":     "pve",
		"host":     "10.0.0.2",
		"user":     "root@pam",
		"password": "secret",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 with monitored-system caps retired, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleAddNode_AllowsCanonicalOverlapAtLimit(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	setMaxMonitoredSystemsLicenseForTests(t, 1)

	cfg := &config.Config{
		DataPath: t.TempDir(),
	}
	handler := newTestConfigHandlers(t, cfg)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "tower.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "tower.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"tower.local"},
				},
			},
		},
	})
	monitor := &monitoring.Monitor{}
	monitor.SetResourceStore(unifiedresources.NewMonitorAdapter(registry))
	handler.defaultMonitor = monitor

	body, _ := json.Marshal(map[string]any{
		"name":       "tower",
		"type":       "pve",
		"host":       "tower.local",
		"tokenName":  "root@pam!pulse",
		"tokenValue": "secret",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected overlapping Proxmox registration to be allowed at limit, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleAddNode_AllowsWhenUsageUnavailableWithCapsRetired(t *testing.T) {
	stubAutoRegisterNetworkDeps(t)

	setMaxMonitoredSystemsLicenseForTests(t, 1)

	cfg := &config.Config{
		DataPath: t.TempDir(),
	}
	handler := newTestConfigHandlers(t, cfg)
	handler.defaultMonitor = nil

	body, _ := json.Marshal(map[string]any{
		"name":       "new-node",
		"type":       "pve",
		"host":       "10.0.0.2",
		"tokenName":  "root@pam!pulse",
		"tokenValue": "secret",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 when monitored-system usage is unavailable and caps are retired, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleAddNodeConsolidatesStandaloneOverlapIntoClusterInMemory(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()

	cfg := &config.Config{
		DataPath: tempDir,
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

	body, _ := json.Marshal(map[string]any{
		"name":       "test-minipc",
		"type":       "pve",
		"host":       "10.0.0.5",
		"tokenName":  "pulse@pve!token",
		"tokenValue": "secret",
		"verifySSL":  true,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("expected 1 PVE instance after consolidation, got %d", len(cfg.PVEInstances))
	}
	cluster := cfg.PVEInstances[0]
	if got := cluster.TokenName; got != "pulse@pve!token" {
		t.Fatalf("TokenName = %q, want pulse@pve!token", got)
	}
	if got := cluster.TokenValue; got != "secret" {
		t.Fatalf("TokenValue = %q, want secret", got)
	}
	if !cluster.VerifySSL {
		t.Fatalf("expected VerifySSL to be promoted onto the surviving cluster")
	}
}

func TestHandleAddNodeKeepsDistinctSameNameClustersWithContradictingFingerprints(t *testing.T) {
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{
				Name:        "enacon",
				Host:        "https://192.168.1.253:8006",
				ClusterName: "production",
				IsCluster:   true,
				ClusterEndpoints: []config.ClusterEndpoint{
					{
						NodeName:    "pve01",
						Host:        "https://192.168.1.246:8006",
						IP:          "192.168.1.246",
						Fingerprint: "AA:AA",
					},
				},
			},
		},
	}
	handler := newTestConfigHandlers(t, cfg)

	originalDetect := detectPVEClusterContext
	t.Cleanup(func() { detectPVEClusterContext = originalDetect })
	detectPVEClusterContext = func(_ context.Context, clientConfig proxmox.ClientConfig, nodeName string, existing []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
		return true, "production", []config.ClusterEndpoint{
			{
				NodeName:    "pve01",
				Host:        "https://192.168.1.246:8006",
				IP:          "192.168.1.246",
				Fingerprint: "BB:BB",
			},
		}
	}

	body, err := json.Marshal(map[string]any{
		"name":       "rewo",
		"type":       "pve",
		"host":       "192.168.1.254",
		"tokenName":  "pulse@pve!token",
		"tokenValue": "secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 2 {
		t.Fatalf("PVE instances = %#v, want both organizations to remain configured", cfg.PVEInstances)
	}
	if cfg.PVEInstances[0].Name != "enacon" || cfg.PVEInstances[1].Name != "rewo" {
		t.Fatalf("PVE instance names = %q, %q, want enacon and rewo", cfg.PVEInstances[0].Name, cfg.PVEInstances[1].Name)
	}
}

func TestHandleAddNodeDoesNotDropGuestAgentOptOutOnClusterMerge(t *testing.T) {
	endpoints := []config.ClusterEndpoint{
		{NodeName: "one", Host: "https://192.168.1.11:8006"},
		{NodeName: "two", Host: "https://192.168.1.12:8006"},
	}
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{{
		Name: "site", Host: endpoints[0].Host, IsCluster: true, ClusterName: "lab", ClusterEndpoints: endpoints,
	}}}
	handler := newTestConfigHandlers(t, cfg)
	originalDetect := detectPVEClusterContext
	t.Cleanup(func() { detectPVEClusterContext = originalDetect })
	detectPVEClusterContext = func(context.Context, proxmox.ClientConfig, string, []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
		return true, "lab", endpoints
	}
	body := `{"name":"second","type":"pve","host":"192.168.1.12","tokenName":"pulse@pve!monitor","tokenValue":"fixture","disableGuestAgentReads":true}`
	rec := httptest.NewRecorder()
	handler.HandleAddNode(rec, httptest.NewRequest(http.MethodPost, "/api/config/nodes", strings.NewReader(body)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "guest agent readings") {
		t.Fatalf("expected guidance to edit the cluster first, got %d: %s", rec.Code, rec.Body.String())
	}
}
