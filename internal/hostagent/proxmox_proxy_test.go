package hostagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestProxmoxProxyOnlyClientUsesDedicatedEndpointAndAvoidsReceiptsDB(t *testing.T) {
	stateDir := t.TempDir()
	if err := SaveLocalProxmoxProxyCredential(stateDir, agentexec.ProxmoxProxyTargetPVE, "pulse-monitor@pve!pulse", "pve-secret-ro"); err != nil {
		t.Fatalf("SaveLocalProxmoxProxyCredential pve: %v", err)
	}

	fakePVE := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/nodes" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"node":"pve-ro-1","status":"online"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer fakePVE.Close()

	// Command endpoint rejects everything; only /api/agent/proxmox-proxy/ws admits monitoring-only token.
	execServer := agentexec.NewServer(func(token, agentID, hostname string) bool {
		return false
	})
	defer execServer.Shutdown()
	execServer.SetProxmoxProxyAdmissionValidator(func(token, agentID, hostname string) (agentexec.AgentAdmission, bool) {
		if token != "mon-only-token" || agentID != "agent-ro-1" {
			return agentexec.AgentAdmission{}, false
		}
		return agentexec.AgentAdmission{
			OrganizationID: "default",
			AgentID:        agentID,
			Hostname:       hostname,
			RuntimeRole:    "monitoring_collector",
		}, true
	}, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/agent/proxmox-proxy/ws", execServer.HandleProxmoxProxyWebSocket)
	wsServer := httptest.NewServer(mux)
	defer wsServer.Close()

	nopLogger := zerolog.Nop()
	proxyClient := NewProxmoxProxyClient(Config{
		PulseURL:       wsServer.URL,
		APIToken:       "mon-only-token",
		StateDir:       stateDir,
		EnableCommands: false,
		EnableProxmox:  true,
		Logger:         &nopLogger,
	}, "agent-ro-1", "pve-ro-1.local", "linux", "6.11.0-test")
	proxyClient.proxmoxProxyBaseURLOverrides = map[string]string{
		agentexec.ProxmoxProxyTargetPVE: fakePVE.URL,
	}
	proxyClient.proxmoxProxyHTTPClient = fakePVE.Client()

	wsURL, err := proxyClient.buildWebSocketURL()
	if err != nil {
		t.Fatalf("buildWebSocketURL: %v", err)
	}
	if !strings.HasSuffix(wsURL, "/api/agent/proxmox-proxy/ws") {
		t.Fatalf("expected /api/agent/proxmox-proxy/ws, got %q", wsURL)
	}
	if _, statErr := os.Stat(filepath.Join(stateDir, "operation-receipts.db")); !os.IsNotExist(statErr) {
		t.Fatalf("proxmox-proxy-only client must not open operation-receipts.db (statErr=%v)", statErr)
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = proxyClient.Run(runCtx)
	}()
	defer func() {
		cancelRun()
		<-runDone
		_ = proxyClient.Close()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if execServer.IsProxmoxProxyConnected("agent-ro-1") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !execServer.IsProxmoxProxyConnected("agent-ro-1") {
		t.Fatal("monitoring-only proxy client failed to connect to /api/agent/proxmox-proxy/ws")
	}
	if execServer.IsAgentConnected("agent-ro-1") {
		t.Fatal("monitoring-only proxy client must not be registered in command-execution map")
	}

	orgExec := execServer.ForOrganization("default")
	pveRT := agentexec.NewProxmoxProxyRoundTripper(orgExec, "agent-ro-1", agentexec.ProxmoxProxyTargetPVE)
	pveClient, err := proxmox.NewClientWithTransport(context.Background(), proxmox.ClientConfig{
		Host:    "https://127.0.0.1:8006",
		Timeout: 10 * time.Second,
	}, pveRT)
	if err != nil {
		t.Fatalf("proxmox.NewClientWithTransport: %v", err)
	}
	nodes, err := pveClient.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("pveClient.GetNodes via read-only proxy channel: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Node != "pve-ro-1" {
		t.Fatalf("unexpected proxied nodes: %+v", nodes)
	}
}
