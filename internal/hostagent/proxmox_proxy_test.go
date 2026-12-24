package hostagent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	pubsec "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rs/zerolog"
	gohost "github.com/shirou/gopsutil/v4/host"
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

type uidOverrideCollector struct {
	SystemCollector
	uid int
}

func (c *uidOverrideCollector) EffectiveUID() int {
	return c.uid
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestLoadLocalProxmoxProxyCredentialFromDirs(t *testing.T) {
	primaryDir := t.TempDir()
	observerDir := t.TempDir()

	if err := SaveLocalProxmoxProxyCredential(primaryDir, agentexec.ProxmoxProxyTargetPVE, "pulse-monitor@pve!primary", "primary-secret"); err != nil {
		t.Fatalf("save primary credential: %v", err)
	}

	// Falls back to primary when observer-specific file does not exist.
	tokenID, tokenVal, credPath, err := LoadLocalProxmoxProxyCredentialFromDirs(agentexec.ProxmoxProxyTargetPVE, observerDir, primaryDir)
	if err != nil {
		t.Fatalf("fallback load failed: %v", err)
	}
	if tokenID != "pulse-monitor@pve!primary" || tokenVal != "primary-secret" || credPath != filepath.Join(primaryDir, "proxmox-pve-proxy.json") {
		t.Fatalf("unexpected fallback result: id=%q val=%q path=%q", tokenID, tokenVal, credPath)
	}

	// Observer-specific file takes precedence over primary when present.
	if err := SaveLocalProxmoxProxyCredential(observerDir, agentexec.ProxmoxProxyTargetPVE, "pulse-monitor@pve!observer", "observer-secret"); err != nil {
		t.Fatalf("save observer credential: %v", err)
	}
	tokenID, tokenVal, credPath, err = LoadLocalProxmoxProxyCredentialFromDirs(agentexec.ProxmoxProxyTargetPVE, observerDir, primaryDir)
	if err != nil {
		t.Fatalf("observer override load failed: %v", err)
	}
	if tokenID != "pulse-monitor@pve!observer" || tokenVal != "observer-secret" || credPath != filepath.Join(observerDir, "proxmox-pve-proxy.json") {
		t.Fatalf("unexpected observer override result: id=%q val=%q path=%q", tokenID, tokenVal, credPath)
	}

	// Malformed observer file fails immediately instead of silently falling back to primary.
	if err := os.WriteFile(filepath.Join(observerDir, "proxmox-pve-proxy.json"), []byte("{bad json"), 0o600); err != nil {
		t.Fatalf("write malformed observer file: %v", err)
	}
	if _, _, _, err := LoadLocalProxmoxProxyCredentialFromDirs(agentexec.ProxmoxProxyTargetPVE, observerDir, primaryDir); err == nil {
		t.Fatal("expected error for malformed observer credential file, got nil")
	}
}

func TestObserverProxmoxProxyRespectsPlaintextHTTPPolicy(t *testing.T) {
	pubsec.SetOperatorPlaintextHTTPConsent(true)
	t.Cleanup(func() { pubsec.SetOperatorPlaintextHTTPConsent(false) })

	// Observer without allowPlaintext rejects non-loopback HTTP even when primary process consent is set.
	obsDenied := NewProxmoxProxyClient(Config{
		PulseURL: "http://10.0.0.5:7655",
		APIToken: "obs-token",
	}, "agent-1", "node-1", "linux", "6.12.0").withProxmoxProxyDestination("obs-denied", "", true, false)
	if _, err := obsDenied.buildWebSocketURL(); err == nil {
		t.Fatal("expected observer without allowPlaintext to reject non-loopback http:// URL")
	}
	if _, err := obsDenied.buildWebSocketOrigin(); err == nil {
		t.Fatal("expected observer without allowPlaintext to reject non-loopback http:// origin")
	}

	// Loopback HTTP remains permitted for local testing.
	obsLoopback := NewProxmoxProxyClient(Config{
		PulseURL: "http://127.0.0.1:7655",
		APIToken: "obs-token",
	}, "agent-1", "node-1", "linux", "6.12.0").withProxmoxProxyDestination("obs-loopback", "", true, false)
	gotLoopback, err := obsLoopback.buildWebSocketURL()
	if err != nil || gotLoopback != "ws://127.0.0.1:7655/api/agent/proxmox-proxy/ws" {
		t.Fatalf("loopback observer ws URL = %q, err = %v", gotLoopback, err)
	}

	// Explicit observer plaintext consent permits non-loopback ws://.
	obsAllowed := NewProxmoxProxyClient(Config{
		PulseURL: "http://10.0.0.5:7655/pulse",
		APIToken: "obs-token",
	}, "agent-1", "node-1", "linux", "6.12.0").withProxmoxProxyDestination("obs-allowed", "", true, true)
	gotAllowed, err := obsAllowed.buildWebSocketURL()
	if err != nil || gotAllowed != "ws://10.0.0.5:7655/pulse/api/agent/proxmox-proxy/ws" {
		t.Fatalf("consented plaintext observer ws URL = %q, err = %v", gotAllowed, err)
	}
}

func TestAgentRunStartsObserverProxmoxProxyClients(t *testing.T) {
	stateDir := t.TempDir()
	if err := SaveLocalProxmoxProxyCredential(stateDir, agentexec.ProxmoxProxyTargetPVE, "pulse-monitor@pve!shared-ro", "shared-ro-secret"); err != nil {
		t.Fatalf("SaveLocalProxmoxProxyCredential: %v", err)
	}

	newProxyServer := func(expectedToken, expectedAgentID string) (*agentexec.Server, *httptest.Server, *atomic.Int32) {
		var wsHits atomic.Int32
		execServer := agentexec.NewServer(func(string, string, string) bool { return false })
		execServer.SetProxmoxProxyAdmissionValidator(func(token, agentID, hostname string) (agentexec.AgentAdmission, bool) {
			if token != expectedToken || agentID != expectedAgentID {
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
		mux.HandleFunc("/api/agent/proxmox-proxy/ws", func(w http.ResponseWriter, r *http.Request) {
			wsHits.Add(1)
			execServer.HandleProxmoxProxyWebSocket(w, r)
		})
		mux.HandleFunc("/api/agents/agent/report", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"agentId":"` + expectedAgentID + `"}`))
		})
		return execServer, httptest.NewServer(mux), &wsHits
	}

	primaryExec, primarySrv, _ := newProxyServer("primary-mon-token", "agent-multi-1")
	defer primarySrv.Close()
	defer primaryExec.Shutdown()

	obsEnabledExec, obsEnabledSrv, _ := newProxyServer("obs-enabled-token", "agent-multi-1")
	defer obsEnabledSrv.Close()
	defer obsEnabledExec.Shutdown()

	obsDisabledExec, obsDisabledSrv, obsDisabledWSHits := newProxyServer("obs-disabled-token", "agent-multi-1")
	defer obsDisabledSrv.Close()
	defer obsDisabledExec.Shutdown()

	var cliCalls atomic.Int32
	mc := &mockCollector{
		goos: "linux",
		hostInfoFn: func(context.Context) (*gohost.InfoStat, error) {
			return &gohost.InfoStat{Hostname: "pve-unpriv-1", OS: "linux", Platform: "debian", KernelArch: "x86_64"}, nil
		},
		lookPathFn: func(string) (string, error) {
			return "", os.ErrNotExist
		},
		commandCombinedOutputFn: func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "pveum" || name == "proxmox-backup-manager" {
				cliCalls.Add(1)
			}
			return "", os.ErrPermission
		},
	}

	var logBuf lockedBuffer
	logger := zerolog.New(&logBuf).Level(zerolog.InfoLevel)
	agent, err := New(Config{
		PulseURL:       primarySrv.URL,
		APIToken:       "primary-mon-token",
		AgentID:        "agent-multi-1",
		StateDir:       stateDir,
		Interval:       time.Hour,
		EnableProxmox:  true,
		EnableCommands: false,

		ProxmoxBackupsFromPBS: true,

		LogLevel:  zerolog.InfoLevel,
		Logger:    &logger,
		Collector: &uidOverrideCollector{SystemCollector: mc, uid: 1000},
		Observers: []ObserverTarget{
			{
				Name:             "observer-proxmox",
				ID:               "obs-pve-1",
				PulseURL:         obsEnabledSrv.URL,
				APIToken:         "obs-enabled-token",
				ProvisionProxmox: true,
			},
			{
				Name:             "observer-host-only",
				ID:               "obs-host-2",
				PulseURL:         obsDisabledSrv.URL,
				APIToken:         "obs-disabled-token",
				ProvisionProxmox: false,
			},
		},
	})
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	// Verify proxmoxDestinations attaches agentID and primary state fallback to observer setup.
	destinations := agent.proxmoxDestinations()
	if len(destinations) != 2 {
		t.Fatalf("proxmoxDestinations len = %d, want 2 (primary + observer-proxmox)", len(destinations))
	}
	if destinations[0].setup.agentID != "agent-multi-1" || destinations[1].setup.agentID != "agent-multi-1" {
		t.Fatalf("proxmoxDestinations agentIDs = [%q, %q], want agent-multi-1 on both", destinations[0].setup.agentID, destinations[1].setup.agentID)
	}
	if !destinations[0].setup.backupsFromPBS || !destinations[1].setup.backupsFromPBS {
		t.Fatal("ProxmoxBackupsFromPBS did not reach every Proxmox destination")
	}
	if destinations[1].setup.fallbackStateDir != stateDir {
		t.Fatalf("observer setup fallbackStateDir = %q, want %q", destinations[1].setup.fallbackStateDir, stateDir)
	}

	// Verify buildProxmoxProxyClients wires per-observer stateDir + primary fallback.
	proxyClients := agent.buildProxmoxProxyClients("agent-multi-1")
	if len(proxyClients) != 2 {
		t.Fatalf("buildProxmoxProxyClients len = %d, want 2", len(proxyClients))
	}
	if proxyClients[1].proxmoxProxyDestination != "observer-proxmox" ||
		proxyClients[1].proxmoxProxyFallbackStateDir != stateDir ||
		proxyClients[1].stateDir != filepath.Join(stateDir, "observers", "obs-pve-1") {
		t.Fatalf("unexpected observer proxy client config: dest=%q stateDir=%q fallback=%q",
			proxyClients[1].proxmoxProxyDestination, proxyClients[1].stateDir, proxyClients[1].proxmoxProxyFallbackStateDir)
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- agent.Run(runCtx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if primaryExec.IsProxmoxProxyConnected("agent-multi-1") && obsEnabledExec.IsProxmoxProxyConnected("agent-multi-1") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !primaryExec.IsProxmoxProxyConnected("agent-multi-1") {
		t.Fatalf("primary proxy channel did not connect; logs:\n%s", logBuf.String())
	}
	if !obsEnabledExec.IsProxmoxProxyConnected("agent-multi-1") {
		t.Fatalf("observer proxy channel did not connect; logs:\n%s", logBuf.String())
	}
	if obsDisabledWSHits.Load() != 0 || obsDisabledExec.IsProxmoxProxyConnected("agent-multi-1") {
		t.Fatalf("observer with provisionProxmox=false should not connect proxy WS (hits=%d)", obsDisabledWSHits.Load())
	}
	if primaryExec.IsAgentConnected("agent-multi-1") || obsEnabledExec.IsAgentConnected("agent-multi-1") {
		t.Fatal("read-only proxy clients must not register on command channel")
	}

	cancelRun()
	<-runDone

	if cliCalls.Load() != 0 {
		t.Fatalf("unprivileged pre-provisioned agent invoked pveum/proxmox-backup-manager %d times, want 0", cliCalls.Load())
	}
	logs := logBuf.String()
	if strings.Contains(logs, `"level":"error"`) {
		t.Fatalf("unexpected error logs during unprivileged pre-provisioned startup:\n%s", logs)
	}
	if strings.Contains(logs, "shared-ro-secret") {
		t.Fatalf("local proxy token secret leaked to logs:\n%s", logs)
	}
	if !strings.Contains(logs, "Connected and registered read-only Proxmox proxy channel") ||
		!strings.Contains(logs, `"destination":"observer-proxmox"`) {
		t.Fatalf("expected Info proxy connect log for observer-proxmox, got:\n%s", logs)
	}
}

func TestProxmoxProxyClientLogsConnectDisconnectAndFailureAtInfoWarn(t *testing.T) {
	origReconnect := reconnectDelay
	reconnectDelay = 20 * time.Millisecond
	defer func() { reconnectDelay = origReconnect }()

	stateDir := t.TempDir()
	var allowAdmit atomic.Bool

	execServer := agentexec.NewServer(func(string, string, string) bool { return false })
	defer execServer.Shutdown()
	execServer.SetProxmoxProxyAdmissionValidator(func(token, agentID, hostname string) (agentexec.AgentAdmission, bool) {
		if !allowAdmit.Load() {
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

	var logBuf lockedBuffer
	logger := zerolog.New(&logBuf).Level(zerolog.InfoLevel)
	client := NewProxmoxProxyClient(Config{
		PulseURL: wsServer.URL,
		APIToken: "obs-token",
		StateDir: stateDir,
		Logger:   &logger,
	}, "agent-log-1", "pve-log-1", "linux", "6.12.0").withProxmoxProxyDestination("obs-eu", "", false, false)

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = client.Run(runCtx)
	}()
	defer func() {
		cancelRun()
		_ = client.Close()
		<-runDone
	}()

	// 1. Initial registration rejection must log at Warn on the first failure.
	waitForLog := func(substr string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Contains(logBuf.String(), substr) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for log containing %q; logs:\n%s", substr, logBuf.String())
	}
	waitForLog("Read-only Proxmox proxy connection failed, reconnecting")

	// 2. Admit registration -> Info connect line with destination and component.
	allowAdmit.Store(true)
	waitForLog("Connected and registered read-only Proxmox proxy channel")
	if strings.Contains(logBuf.String(), "Connected and registered with Pulse command server") {
		t.Fatalf("proxmox-proxy-client must not log command-server wording; logs:\n%s", logBuf.String())
	}

	// 3. Missing local credential during a proxy request must log a Warn line.
	orgExec := execServer.ForOrganization("default")
	rt := agentexec.NewProxmoxProxyRoundTripper(orgExec, "agent-log-1", agentexec.ProxmoxProxyTargetPVE)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://127.0.0.1:8006/api2/json/nodes", nil)
	if err != nil {
		t.Fatalf("http.NewRequestWithContext: %v", err)
	}
	if _, err := rt.RoundTrip(req); err == nil {
		t.Fatal("expected error when local PVE proxy credential is missing")
	}
	waitForLog("Proxmox API proxy request failed")

	// 4. Server disconnects the proxy session -> Info/Warn disconnect line.
	execServer.Shutdown()
	waitForLog("Read-only Proxmox proxy channel disconnected, reconnecting")

	logs := logBuf.String()
	if !strings.Contains(logs, `"component":"proxmox-proxy-client"`) || !strings.Contains(logs, `"destination":"obs-eu"`) {
		t.Fatalf("expected component and destination fields in proxy logs:\n%s", logs)
	}
}
