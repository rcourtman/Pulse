package configapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type autoRegProxyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f autoRegProxyRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func seedAutoRegisterSetupToken(h *ConfigHandlers, rawToken, nodeType, desiredName string) {
	tokenHash := internalauth.HashAPIToken(rawToken)
	h.codeMutex.Lock()
	h.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt:   time.Now().Add(5 * time.Minute),
		NodeType:    nodeType,
		DesiredName: desiredName,
	}
	h.codeMutex.Unlock()
}

func TestHandleAutoRegisterBindsProxyAgentIDWhenDirectHostUnreachable(t *testing.T) {
	restoreNet := ConfigureAutoRegisterNetworkDependencies(
		func(proxmox.ClientConfig, string, []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
			return false, "", nil
		},
		func(string) (string, error) {
			return "", errors.New("dial tcp 192.168.50.10:8006: i/o timeout")
		},
	)
	defer restoreNet()

	cfg := &config.Config{DataPath: t.TempDir()}
	h := newTestConfigHandlers(t, cfg)

	const pveSetupToken = "SETUP-PVE-NAT-TOKEN"
	seedAutoRegisterSetupToken(h, pveSetupToken, "pve", "client-pve")
	bodyPVE, err := json.Marshal(AutoRegisterRequest{
		Type:         "pve",
		Host:         "https://192.168.50.10:8006",
		TokenID:      "pulse-monitor@pve!pulse-client",
		TokenValue:   "secret-pve-token",
		ServerName:   "pve-nat-01",
		AuthToken:    pveSetupToken,
		Source:       "agent",
		ProxyAgentID: "agent-nat-01",
	})
	if err != nil {
		t.Fatalf("marshal PVE request: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(bodyPVE))
	h.HandleAutoRegister(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PVE auto-register status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 || cfg.PVEInstances[0].ProxyAgentID != "agent-nat-01" {
		t.Fatalf("expected PVE ProxyAgentID=agent-nat-01, got %+v", cfg.PVEInstances)
	}

	const pbsSetupToken = "SETUP-PBS-NAT-TOKEN"
	seedAutoRegisterSetupToken(h, pbsSetupToken, "pbs", "client-pbs")
	bodyPBS, err := json.Marshal(AutoRegisterRequest{
		Type:         "pbs",
		Host:         "https://192.168.50.20:8007",
		TokenID:      "pulse-monitor@pbs!pulse-client",
		TokenValue:   "secret-pbs-token",
		ServerName:   "pbs-nat-01",
		AuthToken:    pbsSetupToken,
		Source:       "agent",
		ProxyAgentID: "agent-nat-02",
	})
	if err != nil {
		t.Fatalf("marshal PBS request: %v", err)
	}
	recPBS := httptest.NewRecorder()
	reqPBS := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(bodyPBS))
	h.HandleAutoRegister(recPBS, reqPBS)
	if recPBS.Code != http.StatusOK {
		t.Fatalf("PBS auto-register status = %d, want 200 (body=%s)", recPBS.Code, recPBS.Body.String())
	}
	if len(cfg.PBSInstances) != 1 || cfg.PBSInstances[0].ProxyAgentID != "agent-nat-02" {
		t.Fatalf("expected PBS ProxyAgentID=agent-nat-02, got %+v", cfg.PBSInstances)
	}
}

func TestHandleAutoRegisterKeepsDirectPollingWhenHostReachable(t *testing.T) {
	restoreNet := ConfigureAutoRegisterNetworkDependencies(
		func(proxmox.ClientConfig, string, []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
			return false, "", nil
		},
		func(string) (string, error) {
			return "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99", nil
		},
	)
	defer restoreNet()

	cfg := &config.Config{DataPath: t.TempDir()}
	h := newTestConfigHandlers(t, cfg)

	const lanToken = "SETUP-PVE-LAN-TOKEN"
	seedAutoRegisterSetupToken(h, lanToken, "pve", "lan-pve")
	body, err := json.Marshal(AutoRegisterRequest{
		Type:         "pve",
		Host:         "https://10.0.0.10:8006",
		TokenID:      "pulse-monitor@pve!pulse-lan",
		TokenValue:   "secret-lan-token",
		ServerName:   "pve-lan-01",
		AuthToken:    lanToken,
		Source:       "agent",
		ProxyAgentID: "agent-lan-01",
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body))
	h.HandleAutoRegister(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PVE auto-register status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 || cfg.PVEInstances[0].ProxyAgentID != "" {
		t.Fatalf("expected direct LAN PVE to keep empty ProxyAgentID, got %+v", cfg.PVEInstances)
	}
}

func TestVerifyAutoRegisterCredentialForInstanceUsesProxyTransport(t *testing.T) {
	h := newTestConfigHandlers(t, &config.Config{DataPath: t.TempDir()})
	var gotOrg, gotAgent, gotTarget, gotPath string
	h.SetAgentProxyTransportFactory(func(orgID, agentID, target string) http.RoundTripper {
		gotOrg, gotAgent, gotTarget = orgID, agentID, target
		return autoRegProxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotPath = r.URL.Path
			body := `{"data":{"version":"3.3.1","release":"1"}}`
			if target == "pve" {
				body = `{"data":[{"node":"pve1","status":"online"}]}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})
	})

	err := h.verifyAutoRegisterCredentialForInstance(context.Background(), "pve", proxmox.ClientConfig{
		Host:       "https://192.168.50.10:8006",
		TokenName:  "pulse-monitor@pve!pulse-client",
		TokenValue: "secret",
	}, "agent-nat-01")
	if err != nil {
		t.Fatalf("verifyAutoRegisterCredentialForInstance(pve) failed: %v", err)
	}
	if gotOrg != "default" || gotAgent != "agent-nat-01" || gotTarget != "pve" || gotPath != "/api2/json/nodes" {
		t.Fatalf("unexpected proxy verification call: org=%q agent=%q target=%q path=%q", gotOrg, gotAgent, gotTarget, gotPath)
	}

	err = h.verifyAutoRegisterCredentialForInstance(context.Background(), "pbs", proxmox.ClientConfig{
		Host:       "https://192.168.50.20:8007",
		TokenName:  "pulse-monitor@pbs!pulse-client",
		TokenValue: "secret",
	}, "agent-nat-02")
	if err != nil {
		t.Fatalf("verifyAutoRegisterCredentialForInstance(pbs) failed: %v", err)
	}
	if gotAgent != "agent-nat-02" || gotTarget != "pbs" || gotPath != "/api2/json/version" {
		t.Fatalf("unexpected PBS proxy verification call: agent=%q target=%q path=%q", gotAgent, gotTarget, gotPath)
	}
}

func TestNodeCRUDAndTestConnectionSupportProxyAgentID(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{
				Name:         "client-pve",
				Host:         "https://192.168.50.10:8006",
				TokenName:    "pulse-monitor@pve!pulse-client",
				TokenValue:   "secret-pve-token",
				Source:       "agent",
				ProxyAgentID: "agent-nat-01",
			},
		},
	}
	h := newTestConfigHandlers(t, cfg)
	h.SetAgentProxyTransportFactory(func(orgID, agentID, target string) http.RoundTripper {
		return autoRegProxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":[{"node":"pve1","status":"online"}]}`)),
			}, nil
		})
	})

	// 1. GetAllNodesForAPI exposes proxyAgentId.
	nodes := h.GetAllNodesForAPI(context.Background())
	if len(nodes) != 1 || nodes[0].ProxyAgentID != "agent-nat-01" {
		t.Fatalf("expected GetAllNodesForAPI to include ProxyAgentID=agent-nat-01, got %+v", nodes)
	}

	// 2. TestConnection works over proxyAgentId with no credentials supplied in request.
	proxyID := "agent-nat-01"
	testBody, err := json.Marshal(NodeConfigRequest{
		Type:         "pve",
		Name:         "client-pve",
		Host:         "https://192.168.50.10:8006",
		ProxyAgentID: &proxyID,
	})
	if err != nil {
		t.Fatalf("marshal test connection request: %v", err)
	}
	testRec := httptest.NewRecorder()
	testReq := httptest.NewRequest(http.MethodPost, "/api/config/nodes/test-config", bytes.NewReader(testBody))
	h.HandleTestConnection(testRec, testReq)
	if testRec.Code != http.StatusOK {
		t.Fatalf("HandleTestConnection status = %d, want 200 (body=%s)", testRec.Code, testRec.Body.String())
	}
	if !strings.Contains(testRec.Body.String(), `"proxyAgentId":"agent-nat-01"`) {
		t.Fatalf("expected proxyAgentId in test connection response, got %s", testRec.Body.String())
	}

	// 3. Updating an unrelated field preserves ProxyAgentID.
	monitorBackups := false
	updateBody, err := json.Marshal(NodeConfigRequest{
		Name:           "client-pve-renamed",
		MonitorBackups: &monitorBackups,
	})
	if err != nil {
		t.Fatalf("marshal update request: %v", err)
	}
	updateRec := httptest.NewRecorder()
	updateReq := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewReader(updateBody))
	h.HandleUpdateNode(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		t.Fatalf("HandleUpdateNode status = %d, want 200 (body=%s)", updateRec.Code, updateRec.Body.String())
	}
	if cfg.PVEInstances[0].Name != "client-pve-renamed" || cfg.PVEInstances[0].ProxyAgentID != "agent-nat-01" {
		t.Fatalf("expected ProxyAgentID preserved after update, got %+v", cfg.PVEInstances[0])
	}
}

// A proxying agent answers with its own credential, so its reply cannot vouch
// for the token an install grant submits for a connection someone else saved.
func TestInstallGrantCannotVouchForItselfThroughAnAgentProxy(t *testing.T) {
	t.Parallel()
	const rawToken = "docker-host-install.12345678"
	for name, tc := range map[string]struct {
		savedProxy, requestedProxy string
		callerHolds                string
		wantCode                   int
	}{
		"direct connection, caller's own agent":       {"", "agent-caller", "agent-caller", http.StatusForbidden},
		"another agent's proxy, caller's own agent":   {"agent-owner", "agent-caller", "agent-caller", http.StatusForbidden},
		"another agent's proxy, naming that agent":    {"agent-owner", "agent-owner", "agent-caller", http.StatusForbidden},
		"another agent's proxy, naming none":          {"agent-owner", "", "agent-caller", http.StatusForbidden},
		"the caller's own agent already proxies this": {"agent-caller", "agent-caller", "agent-caller", http.StatusOK},
	} {
		for _, nodeType := range []string{"pve", "pbs"} {
			t.Run(nodeType+" "+name, func(t *testing.T) {
				t.Parallel()
				handler, cfg := agentAuthorityFixture(t, rawToken, hostInstallGrant())
				acceptAutoRegisterCredentials(t, handler, nil)
				handler.fetchTLSFingerprintFn = func(string) (string, error) { return "", errors.New("i/o timeout") }
				handler.SetAgentProxyTransportFactory(func(_, _, target string) http.RoundTripper {
					return autoRegProxyRoundTripFunc(func(*http.Request) (*http.Response, error) {
						body := `{"data":{"version":"3.3.1","release":"1"}}`
						if target == "pve" {
							body = `{"data":[{"node":"pve1","status":"online"}]}`
						}
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
					})
				})
				tokenID := cfg.APITokens[0].ID
				handler.SetAgentProxySessionTokenLookup(func(_, agentID string) string {
					if agentID == tc.callerHolds {
						return tokenID
					}
					return "another-token"
				})
				cfg.PVEInstances[0].ProxyAgentID = tc.savedProxy
				cfg.PBSInstances[0].ProxyAgentID = tc.savedProxy

				port := map[string]string{"pve": "8006", "pbs": "8007"}[nodeType]
				rec := runAgentAutoRegister(t, handler, rawToken, AutoRegisterRequest{
					Type: nodeType, Host: "https://" + nodeType + "-real.local:" + port, ServerName: nodeType + "-real", Source: "agent",
					TokenID: "pulse-monitor@" + nodeType + "!pulse-real", TokenValue: "made-up", ProxyAgentID: tc.requestedProxy,
				})
				if rec.Code != tc.wantCode {
					t.Fatalf("status = %d, want %d, body=%s", rec.Code, tc.wantCode, rec.Body.String())
				}
				savedValue, savedProxy := cfg.PVEInstances[0].TokenValue, cfg.PVEInstances[0].ProxyAgentID
				if nodeType == "pbs" {
					savedValue, savedProxy = cfg.PBSInstances[0].TokenValue, cfg.PBSInstances[0].ProxyAgentID
				}
				if savedProxy != tc.savedProxy {
					t.Fatalf("connection now polls through %q, want %q", savedProxy, tc.savedProxy)
				}
				if changed := savedValue == "made-up"; changed != (tc.wantCode == http.StatusOK) {
					t.Fatalf("saved token = %q after status %d", savedValue, rec.Code)
				}
			})
		}
	}
}
