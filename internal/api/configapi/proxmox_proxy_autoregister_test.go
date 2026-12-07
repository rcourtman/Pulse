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
