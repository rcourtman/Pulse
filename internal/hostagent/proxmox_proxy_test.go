package hostagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

func TestLocalProxmoxProxyEndToEnd_PVEAndPBSClients(t *testing.T) {
	stateDir := t.TempDir()
	if err := SaveLocalProxmoxProxyCredential(stateDir, agentexec.ProxmoxProxyTargetPVE, "pulse-monitor@pve!pulse", "pve-secret-value"); err != nil {
		t.Fatalf("SaveLocalProxmoxProxyCredential pve: %v", err)
	}
	if err := SaveLocalProxmoxProxyCredential(stateDir, agentexec.ProxmoxProxyTargetPBS, "pulse-monitor@pbs!pulse", "pbs-secret-value"); err != nil {
		t.Fatalf("SaveLocalProxmoxProxyCredential pbs: %v", err)
	}

	var gotPVEAuth, gotPBSAuth string
	fakePVE := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected PVE method %s", r.Method)
		}
		gotPVEAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/nodes":
			_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online","cpu":0.12,"maxcpu":8}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakePVE.Close()

	fakePBS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected PBS method %s", r.Method)
		}
		gotPBSAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/version":
			_, _ = w.Write([]byte(`{"data":{"version":"3.3.1","release":"1"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakePBS.Close()

	// Spin up real agentexec WebSocket server and hostagent CommandClient.
	execServer := agentexec.NewServer(func(token, agentID, hostname string) bool {
		return token == "agent-ws-token" && agentID == "agent-pve-1"
	})
	defer execServer.Shutdown()

	wsServer := httptest.NewServer(http.HandlerFunc(execServer.HandleWebSocket))
	defer wsServer.Close()

	nopLogger := zerolog.Nop()
	cmdClient := NewCommandClient(Config{
		PulseURL:       wsServer.URL,
		APIToken:       "agent-ws-token",
		StateDir:       stateDir,
		EnableCommands: false,
		Logger:         &nopLogger,
	}, "agent-pve-1", "pve1.local", "linux", "6.11.0-test")
	cmdClient.proxmoxProxyBaseURLOverrides = map[string]string{
		agentexec.ProxmoxProxyTargetPVE: fakePVE.URL,
		agentexec.ProxmoxProxyTargetPBS: fakePBS.URL,
	}
	cmdClient.proxmoxProxyHTTPClient = fakePVE.Client()

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = cmdClient.Run(runCtx)
	}()
	defer func() {
		cancelRun()
		<-runDone
		_ = cmdClient.Close()
	}()

	// Wait for agent WebSocket registration.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if execServer.IsAgentConnected("agent-pve-1") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !execServer.IsAgentConnected("agent-pve-1") {
		t.Fatal("agent failed to connect to agentexec WebSocket server")
	}

	orgExec := execServer.ForOrganization("default")

	// 1. Real proxmox.Client backed by outbound agent WebSocket RoundTripper (no credentials on server).
	pveRT := agentexec.NewProxmoxProxyRoundTripper(orgExec, "agent-pve-1", agentexec.ProxmoxProxyTargetPVE)
	pveClient, err := proxmox.NewClientWithTransport(context.Background(), proxmox.ClientConfig{
		Host:    "https://127.0.0.1:8006",
		Timeout: 10 * time.Second,
	}, pveRT)
	if err != nil {
		t.Fatalf("proxmox.NewClientWithTransport: %v", err)
	}
	nodes, err := pveClient.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("pveClient.GetNodes via outbound agent proxy: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Node != "pve1" {
		t.Fatalf("unexpected PVE nodes: %+v", nodes)
	}
	if gotPVEAuth != "PVEAPIToken=pulse-monitor@pve!pulse=pve-secret-value" {
		t.Fatalf("PVE auth header=%q, want local token injected by agent", gotPVEAuth)
	}

	// 2. Real pbs.Client backed by outbound agent WebSocket RoundTripper (no credentials on server).
	cmdClient.proxmoxProxyHTTPClient = fakePBS.Client()
	pbsRT := agentexec.NewProxmoxProxyRoundTripper(orgExec, "agent-pve-1", agentexec.ProxmoxProxyTargetPBS)
	pbsClient, err := pbs.NewClientWithTransport(context.Background(), pbs.ClientConfig{
		Host:    "https://127.0.0.1:8007",
		Timeout: 10 * time.Second,
	}, pbsRT)
	if err != nil {
		t.Fatalf("pbs.NewClientWithTransport: %v", err)
	}
	ver, err := pbsClient.GetVersion(context.Background())
	if err != nil {
		t.Fatalf("pbsClient.GetVersion via outbound agent proxy: %v", err)
	}
	if ver == nil || ver.Version != "3.3.1" {
		t.Fatalf("unexpected PBS version: %+v", ver)
	}
	if gotPBSAuth != "PBSAPIToken=pulse-monitor@pbs!pulse:pbs-secret-value" {
		t.Fatalf("PBS auth header=%q, want local token injected by agent", gotPBSAuth)
	}

	// 3. Reject path traversal directly on executeLocalProxmoxProxy.
	badRes := cmdClient.executeLocalProxmoxProxy(context.Background(), agentexec.ProxmoxAPIProxyPayload{
		RequestID: "bad-1",
		Target:    agentexec.ProxmoxProxyTargetPVE,
		Path:      "/api2/json/../secret",
	})
	if !strings.Contains(badRes.Error, "traversal") {
		t.Fatalf("expected traversal error, got %+v", badRes)
	}
}
