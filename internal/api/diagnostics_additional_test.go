package api

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type stubAIPersistence struct {
	cfg     *config.AIConfig
	dataDir string
	err     error
}

func (s stubAIPersistence) LoadAIConfig() (*config.AIConfig, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.cfg, nil
}

func (s stubAIPersistence) DataDir() string {
	return s.dataDir
}

type proxmoxTestResponse struct {
	status int
	body   string
}

func newProxmoxTestServer(t *testing.T, responses map[string]proxmoxTestResponse) *httptest.Server {
	t.Helper()

	return newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, ok := responses[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		status := resp.status
		if status == 0 {
			status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if resp.body != "" {
			_, _ = w.Write([]byte(resp.body))
		}
	}))
}

func newProxmoxClient(t *testing.T, serverURL string) *proxmox.Client {
	t.Helper()

	client, err := proxmox.NewClient(proxmox.ClientConfig{
		Host:       serverURL,
		TokenName:  "user@pam!token",
		TokenValue: "secret",
		VerifySSL:  false,
	})
	if err != nil {
		t.Fatalf("proxmox.NewClient: %v", err)
	}
	return client
}

func newMonitorForDiagnostics(t *testing.T, cfg *config.Config) *monitoring.Monitor {
	t.Helper()

	if cfg == nil {
		cfg = &config.Config{DataPath: t.TempDir()}
	}
	if cfg.DataPath == "" {
		cfg.DataPath = t.TempDir()
	}

	monitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { monitor.Stop() })
	return monitor
}

func TestComputeDiagnosticsClassifiesMissingNodeSecrets(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cfg := &config.Config{
		DataPath:   tempDir,
		ConfigPath: tempDir,
		PVEInstances: []config.PVEInstance{{
			Name: "pve-no-secret",
			Host: "https://pve-no-secret.example:8006",
		}},
		PBSInstances: []config.PBSInstance{{
			Name: "pbs-no-secret",
			Host: "https://pbs-no-secret.example:8007",
		}},
	}
	monitor := newMonitorForDiagnostics(t, cfg)
	router := &Router{config: cfg, monitor: monitor}

	diag := router.computeDiagnostics(context.Background())
	if len(diag.Nodes) != 1 {
		t.Fatalf("expected one PVE diagnostic, got %d", len(diag.Nodes))
	}
	if got := diag.Nodes[0].AuthMethod; got != "none" {
		t.Fatalf("PVE auth method = %q, want none", got)
	}
	if got := diag.Nodes[0].ErrorKind; got != "no_stored_secret" {
		t.Fatalf("PVE error kind = %q, want no_stored_secret", got)
	}
	if !strings.Contains(diag.Nodes[0].Error, "no stored credentials") {
		t.Fatalf("PVE error should describe missing credentials, got %q", diag.Nodes[0].Error)
	}
	if strings.TrimSpace(diag.Nodes[0].Troubleshooting) == "" {
		t.Fatal("expected PVE troubleshooting guidance")
	}

	if len(diag.PBS) != 1 {
		t.Fatalf("expected one PBS diagnostic, got %d", len(diag.PBS))
	}
	if got := diag.PBS[0].AuthMethod; got != "none" {
		t.Fatalf("PBS auth method = %q, want none", got)
	}
	if got := diag.PBS[0].Probe.ErrorKind; got != "no_stored_secret" {
		t.Fatalf("PBS error kind = %q, want no_stored_secret", got)
	}
	if !strings.Contains(diag.PBS[0].Probe.Error, "no stored credentials") {
		t.Fatalf("PBS probe error should describe missing credentials, got %q", diag.PBS[0].Probe.Error)
	}
	if strings.TrimSpace(diag.PBS[0].Probe.Troubleshooting) == "" {
		t.Fatal("expected PBS troubleshooting guidance")
	}
}

func TestHandleDiagnostics_CacheHit(t *testing.T) {
	cached := DiagnosticsInfo{Version: "cached"}
	cachedAt := time.Now()
	scopeKey := diagnosticsScopeKey(context.Background())

	diagnosticsCacheMu.Lock()
	prevCache := diagnosticsCache
	diagnosticsCache = map[string]cachedDiagnosticsEntry{
		scopeKey: {
			diag:     cached,
			cachedAt: cachedAt,
		},
	}
	diagnosticsCacheMu.Unlock()

	t.Cleanup(func() {
		diagnosticsCacheMu.Lock()
		diagnosticsCache = prevCache
		diagnosticsCacheMu.Unlock()
	})

	router := &Router{config: &config.Config{}}
	req := httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil)
	rec := httptest.NewRecorder()

	router.handleDiagnostics(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var payload DiagnosticsInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode diagnostics: %v", err)
	}
	if payload.Version != "cached" {
		t.Fatalf("version = %q, want cached", payload.Version)
	}
	if rec.Header().Get("X-Diagnostics-Cached-At") == "" {
		t.Fatalf("expected cached-at header to be set")
	}
}

func TestAIChatDiagnosticUsesNativeAssistantRuntimeField(t *testing.T) {
	t.Parallel()
	payload := DiagnosticsInfo{
		AIChat: &AIChatDiagnostic{
			Enabled:                   true,
			Running:                   true,
			Healthy:                   true,
			AssistantRuntimeConnected: true,
		},
	}.NormalizeCollections()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal diagnostics: %v", err)
	}
	text := string(body)
	if !strings.Contains(text, `"assistantRuntimeConnected":true`) {
		t.Fatalf("diagnostics payload must expose native Assistant runtime connectivity: %s", text)
	}
	for _, forbidden := range []string{"mcpConnected", "mcpToolCount"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("diagnostics payload must not expose legacy MCP field %q: %s", forbidden, text)
		}
	}
}

func TestHandleDiagnostics_CacheIsScopedByOrg(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)
	cachedAt := time.Now()

	diagnosticsCacheMu.Lock()
	prevCache := diagnosticsCache
	diagnosticsCache = map[string]cachedDiagnosticsEntry{
		"org-a": {
			diag:     DiagnosticsInfo{Version: "cached-org-a"},
			cachedAt: cachedAt,
		},
	}
	diagnosticsCacheMu.Unlock()

	t.Cleanup(func() {
		diagnosticsCacheMu.Lock()
		diagnosticsCache = prevCache
		diagnosticsCacheMu.Unlock()
	})

	router := &Router{config: cfg, monitor: monitor}
	req := httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil)
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "org-b"))
	rec := httptest.NewRecorder()

	router.handleDiagnostics(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var payload DiagnosticsInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode diagnostics: %v", err)
	}
	if payload.Version == "cached-org-a" {
		t.Fatalf("expected org-b diagnostics to bypass org-a cache entry")
	}
}

// TestComputeDiagnostics_PVE_HonoursStoredFingerprint verifies that the PVE
// diagnostic test client uses the per-node TLS fingerprint when one is stored.
// Regression test: previously the diagnostics handler omitted node.Fingerprint
// from its testCfg, so connections with VerifySSL=true and a self-signed cert
// (the standard Proxmox configuration) failed system-CA verification in the
// diagnostic probe even when the actual poller — which DOES pass the
// fingerprint — was connecting fine. The PBS section already passed the
// fingerprint; this test pins the PVE branch to do the same.
func TestComputeDiagnostics_PVE_HonoursStoredFingerprint(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/nodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"node":"node1","status":"online"}]}`))
		case "/api2/json/nodes/node1/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"pveversion":"pve-manager/9.1.9"}}`))
		case "/api2/json/cluster/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	cert := server.Certificate()
	if cert == nil {
		t.Fatalf("expected httptest TLS server to expose its leaf certificate")
	}
	fingerprint := sha256.Sum256(cert.Raw)
	storedFingerprint := hex.EncodeToString(fingerprint[:])

	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name:        "fingerprint-pinned",
			Host:        server.URL,
			TokenName:   "user@pam!token",
			TokenValue:  "secret",
			VerifySSL:   true, // strict TLS — must rely on stored fingerprint, not system CAs
			Fingerprint: storedFingerprint,
		}},
	}
	monitor := newMonitorForDiagnostics(t, cfg)
	router := &Router{config: cfg, monitor: monitor}

	diag := router.computeDiagnostics(context.Background())

	if len(diag.Nodes) != 1 {
		t.Fatalf("expected 1 PVE node diagnostic, got %d", len(diag.Nodes))
	}
	node := diag.Nodes[0]
	if !node.Connected {
		t.Fatalf("expected diagnostic to honour stored fingerprint and report Connected=true; got Connected=false, error=%q", node.Error)
	}
	if node.AuthMethod != "api_token" {
		t.Errorf("expected authMethod=api_token, got %q", node.AuthMethod)
	}
}

// A cluster's certificate pins are saved per endpoint, and the connection's own
// Fingerprint field is empty when they were captured at discovery. The probe
// must resolve the pin for the address it dials the way polling does, so a
// machine polling refuses never receives the stored credential from diagnostics.
func TestComputeDiagnostics_PVE_HonoursClusterEndpointTrust(t *testing.T) {
	t.Parallel()
	otherPin := strings.Repeat("0", 64)
	tests := []struct {
		name          string
		verifySSL     bool
		trust         func(instance *config.PVEInstance, host, serverPin string)
		wantConnected bool
	}{
		{name: "pin captured for the member", trust: func(instance *config.PVEInstance, host, _ string) {
			instance.ClusterEndpoints[0].Fingerprint = otherPin
		}},
		{name: "pin saved for the endpoint", trust: func(instance *config.PVEInstance, host, _ string) {
			instance.TLSFingerprintOverrides = map[string]string{host: otherPin}
		}},
		{name: "contradicting saved pins", trust: func(instance *config.PVEInstance, host, serverPin string) {
			instance.ClusterEndpoints[0].Fingerprint = serverPin
			instance.ClusterEndpoints = append(instance.ClusterEndpoints, config.ClusterEndpoint{NodeName: "node2", Host: host, Fingerprint: otherPin})
		}},
		{name: "matching member pin", verifySSL: true, wantConnected: true, trust: func(instance *config.PVEInstance, _, serverPin string) {
			instance.ClusterEndpoints[0].Fingerprint = serverPin
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/nodes":
					_, _ = w.Write([]byte(`{"data":[{"node":"node1","status":"online"}]}`))
				default:
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			}))
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			server.StartTLS()
			t.Cleanup(server.Close)
			sum := sha256.Sum256(server.Certificate().Raw)

			instance := config.PVEInstance{
				Name:             "cluster",
				Host:             server.URL,
				TokenName:        "user@pam!token",
				TokenValue:       "secret",
				VerifySSL:        tc.verifySSL,
				IsCluster:        true,
				ClusterName:      "cluster",
				ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "node1", Host: server.URL}},
			}
			tc.trust(&instance, server.URL, hex.EncodeToString(sum[:]))
			// No monitor client is built, so every request counted is the probe's.
			router := &Router{config: &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{instance}}, monitor: newMonitorForDiagnostics(t, nil)}

			diag := router.computeDiagnostics(context.Background())

			if len(diag.Nodes) != 1 {
				t.Fatalf("expected 1 PVE node diagnostic, got %d", len(diag.Nodes))
			}
			if diag.Nodes[0].Connected != tc.wantConnected {
				t.Fatalf("Connected = %v, want %v (error %q)", diag.Nodes[0].Connected, tc.wantConnected, diag.Nodes[0].Error)
			}
			if got := requests.Load(); (got > 0) != tc.wantConnected {
				t.Fatalf("server received %d authenticated requests, want any = %v", got, tc.wantConnected)
			}
		})
	}
}

// Real loopback TLS probes exercise the production PVE/PBS diagnostics, not
// just the guidance helper. No native guest, backup or trust setting is changed.
func TestComputeDiagnosticsPVEClusterNodeCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, status string
		want         int
	}{
		{name: "cluster", want: 2, status: `{"data":[
			{"type":"cluster","id":"cluster","name":"lab","nodes":2,"version":2,"quorate":1},
			{"type":"node","id":"node/pve1","name":"pve1","nodeid":1,"ip":"192.0.2.1","local":1,"online":1,"level":""},
			{"type":"node","id":"node/pve2","name":"pve2","nodeid":2,"local":0,"online":0,"level":""}]}`},
		{name: "standalone", want: 1, status: `{"data":[
			{"type":"node","id":"node/pve1","name":"pve1","nodeid":0,"ip":"192.0.2.1","local":1,"online":1,"level":""}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newProxmoxTestServer(t, map[string]proxmoxTestResponse{
				"/api2/json/nodes":          {body: `{"data":[{"node":"pve1","status":"online"}]}`},
				"/api2/json/cluster/status": {body: tc.status},
			})
			t.Cleanup(server.Close)
			router := &Router{config: &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{{
				Name: "lab", Host: server.URL, TokenName: "user@pam!token", TokenValue: "secret",
			}}}, monitor: newMonitorForDiagnostics(t, nil)}

			diag := router.computeDiagnostics(context.Background())
			if len(diag.Nodes) != 1 || diag.Nodes[0].ClusterInfo == nil {
				t.Fatalf("expected one PVE diagnostic with cluster information, got %+v", diag.Nodes)
			}
			if got := diag.Nodes[0].ClusterInfo.Nodes; got != tc.want {
				t.Fatalf("cluster nodes = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestComputeDiagnosticsTLSRefusalAndVerifiedRecovery(t *testing.T) {
	t.Parallel()
	for _, initialPin := range []string{"", strings.Repeat("0", 64)} {
		name := "untrusted-chain"
		if initialPin != "" {
			name = "changed-pin"
		}
		t.Run(name, func(t *testing.T) {
			var pveReads, pbsReads atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if req.URL.Path == "/api2/json/version" {
					pbsReads.Add(1)
					if req.Header.Get("Authorization") != "PBSAPIToken=fixture@pbs!diagnostics:fixture-token" {
						http.Error(w, "unexpected fixture auth", http.StatusUnauthorized)
						return
					}
					io.WriteString(w, `{"data":{"version":"3.4.2","release":"1"}}`)
					return
				}
				pveReads.Add(1)
				if req.Header.Get("Authorization") != "PVEAPIToken=fixture@pve!diagnostics=fixture-token" {
					http.Error(w, "unexpected fixture auth", http.StatusUnauthorized)
					return
				}
				if strings.Contains(req.URL.Path, "/agent/") {
					t.Error("empty fixture inventory unexpectedly queued a guest command")
				}
				io.WriteString(w, `{"data":[]}`)
			}))
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			server.StartTLS()
			t.Cleanup(server.Close)
			fingerprint := sha256.Sum256(server.Certificate().Raw)
			verifiedPin := hex.EncodeToString(fingerprint[:])
			cfg := &config.Config{
				DataPath: t.TempDir(),
				PVEInstances: []config.PVEInstance{{Name: "pve-fixture", Host: server.URL,
					TokenName: "fixture@pve!diagnostics", TokenValue: "fixture-token", VerifySSL: true, Fingerprint: initialPin}},
				PBSInstances: []config.PBSInstance{{Name: "pbs-fixture", Host: server.URL,
					TokenName: "fixture@pbs!diagnostics", TokenValue: "fixture-token", VerifySSL: true, Fingerprint: initialPin}},
			}
			// Diagnostics requires a runtime for uptime and scheduler state.
			// Keep it target-free: only the direct probes contact this server.
			monitor := newMonitorForDiagnostics(t, &config.Config{DataPath: t.TempDir()})
			router := &Router{config: cfg, monitor: monitor}
			diag := router.computeDiagnostics(context.Background())
			if len(diag.Nodes) != 1 || len(diag.PBS) != 1 || diag.Nodes[0].Connected || diag.PBS[0].Probe.Connected {
				t.Fatalf("TLS-refused probes reported connectivity: %+v %+v", diag.Nodes, diag.PBS)
			}
			for _, failure := range []struct{ kind, guidance string }{
				{diag.Nodes[0].ErrorKind, diag.Nodes[0].Troubleshooting},
				{diag.PBS[0].Probe.ErrorKind, diag.PBS[0].Probe.Troubleshooting},
			} {
				if failure.kind != "tls_certificate_mismatch" || !strings.Contains(failure.guidance, "independently verify") || !strings.Contains(failure.guidance, "Do not disable verification") {
					t.Errorf("unsafe or lost TLS diagnosis: %+v", failure)
				}
			}
			if pveReads.Load() != 0 || pbsReads.Load() != 0 {
				t.Fatal("HTTP credentials reached an endpoint rejected by TLS")
			}
			if !cfg.PVEInstances[0].VerifySSL || !cfg.PBSInstances[0].VerifySSL || cfg.PVEInstances[0].Fingerprint != initialPin || cfg.PBSInstances[0].Fingerprint != initialPin {
				t.Fatal("failed diagnostics changed saved trust")
			}

			// Only this fixture operator supplies the known peer identity; the
			// diagnostic path must not capture or replace the pin on its own.
			cfg.PVEInstances[0].Fingerprint = verifiedPin
			cfg.PBSInstances[0].Fingerprint = verifiedPin
			recovered := router.computeDiagnostics(context.Background())
			if !recovered.Nodes[0].Connected || !recovered.PBS[0].Probe.Connected || pveReads.Load() == 0 || pbsReads.Load() == 0 {
				t.Fatalf("verified same-endpoint recovery failed: %+v %+v", recovered.Nodes, recovered.PBS)
			}
			if recovered.PBS[0].Connected {
				t.Fatal("a successful support probe established PBS scheduler recovery without a completed poll")
			}
			if !cfg.PVEInstances[0].VerifySSL || !cfg.PBSInstances[0].VerifySSL || cfg.PVEInstances[0].Fingerprint != verifiedPin || cfg.PBSInstances[0].Fingerprint != verifiedPin || cfg.PVEInstances[0].TokenValue != "fixture-token" || cfg.PBSInstances[0].TokenValue != "fixture-token" {
				t.Fatal("successful diagnostics changed trust or credentials")
			}
		})
	}
}

// deadlineOnSignal is a context whose deadline passes when expire is called, so
// a test can time out one exact step however slowly the host reaches it.
type deadlineOnSignal struct {
	context.Context
	done   chan struct{}
	expire func()
}

func newDeadlineOnSignal(parent context.Context) deadlineOnSignal {
	done := make(chan struct{})
	return deadlineOnSignal{Context: parent, done: done, expire: sync.OnceFunc(func() { close(done) })}
}

func (c deadlineOnSignal) Done() <-chan struct{} { return c.done }

func (c deadlineOnSignal) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestComputeDiagnosticsTLSHandshakeDeadline(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"pve", "pbs"} {
		t.Run(provider, func(t *testing.T) {
			var handshakes, httpReads atomic.Int32
			// The deadline passes once the handshake is under way.
			ctx := newDeadlineOnSignal(t.Context())
			release := make(chan struct{})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { httpReads.Add(1) }))
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
				handshakes.Add(1)
				ctx.expire()
				<-release
				return nil, nil
			}}
			server.StartTLS()
			defer server.Close()
			defer close(release)
			cfg := &config.Config{DataPath: t.TempDir()}
			if provider == "pve" {
				cfg.PVEInstances = []config.PVEInstance{{Name: "pve-fixture", Host: server.URL, TokenName: "fixture@pve!diagnostics", TokenValue: "fixture-token", VerifySSL: true}}
			} else {
				cfg.PBSInstances = []config.PBSInstance{{Name: "pbs-fixture", Host: server.URL, TokenName: "fixture@pbs!diagnostics", TokenValue: "fixture-token", VerifySSL: true}}
			}
			monitor := newMonitorForDiagnostics(t, &config.Config{DataPath: t.TempDir()})
			diag := (&Router{config: cfg, monitor: monitor}).computeDiagnostics(ctx)
			var kind, guidance string
			if provider == "pve" {
				kind, guidance = diag.Nodes[0].ErrorKind, diag.Nodes[0].Troubleshooting
			} else {
				kind, guidance = diag.PBS[0].Probe.ErrorKind, diag.PBS[0].Probe.Troubleshooting
			}
			if handshakes.Load() == 0 || httpReads.Load() != 0 || kind != "connection_timeout" || strings.Contains(guidance, "fingerprint") {
				t.Fatalf("handshake deadline became a trust fault: handshakes=%d HTTP=%d kind=%q guidance=%q", handshakes.Load(), httpReads.Load(), kind, guidance)
			}
		})
	}
}

func TestDiagnosticsInfo_UsesCanonicalEmptyCollections(t *testing.T) {
	t.Parallel()
	payload, err := json.Marshal(EmptyDiagnosticsInfo())
	if err != nil {
		t.Fatalf("marshal empty diagnostics info: %v", err)
	}

	for _, want := range []string{
		`"nodes":[]`,
		`"pbs":[]`,
		`"errors":[]`,
		`"nodeSnapshots":[]`,
		`"guestSnapshots":[]`,
		`"memorySources":[]`,
		`"memorySourceBreakdown":[]`,
	} {
		if !strings.Contains(string(payload), want) {
			t.Fatalf("expected empty diagnostics info to retain %s, got %s", want, payload)
		}
	}
}

func TestComputeDiagnostics_Basic(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)

	router := &Router{config: cfg, monitor: monitor}
	diag := router.computeDiagnostics(context.Background())

	if diag.System.OS == "" {
		t.Fatalf("expected system OS to be populated")
	}
	if diag.MetricsStore == nil {
		t.Fatalf("expected metrics store diagnostics")
	}
	if diag.APITokens == nil {
		t.Fatalf("expected api token diagnostics")
	}
	if diag.Discovery == nil {
		t.Fatalf("expected discovery diagnostics")
	}
	if diag.AIChat == nil {
		t.Fatalf("expected ai chat diagnostics")
	}

	payload, err := json.Marshal(diag.NormalizeCollections())
	if err != nil {
		t.Fatalf("marshal diagnostics: %v", err)
	}
	for _, forbidden := range []string{
		"commercialFunnel",
		"infrastructureOnboarding",
		"pricing_viewed",
		"checkout_clicked",
		"credentials_opened",
	} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("customer diagnostics leaked internal analytics field %q: %s", forbidden, payload)
		}
	}
}

func TestBuildAPITokenDiagnostic_WithDockerUsage(t *testing.T) {
	t.Parallel()
	now := time.Now()
	lastUsed := now.Add(-time.Hour)
	cfg := &config.Config{
		DataPath: t.TempDir(),
		APITokens: []config.APITokenRecord{
			{
				ID:        "token-1",
				Name:      "Primary token",
				Prefix:    "pre",
				Suffix:    "suf",
				CreatedAt: now,
			},
			{
				ID:         "token-2",
				Name:       "Secondary token",
				CreatedAt:  now,
				LastUsedAt: &lastUsed,
			},
		},
	}

	monitor := newMonitorForDiagnostics(t, cfg)

	report := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{
			ID:      "agent-1",
			Version: "1.0.0",
		},
		Host: agentsdocker.HostInfo{
			Hostname:  "docker-host-1",
			MachineID: "machine-1",
		},
		Timestamp: time.Now().UTC(),
	}
	if _, err := monitor.ApplyDockerReport(report, &config.APITokenRecord{ID: "token-1"}); err != nil {
		t.Fatalf("ApplyDockerReport: %v", err)
	}

	legacyReport := report
	legacyReport.Agent.ID = "agent-2"
	legacyReport.Host.Hostname = "docker-legacy"
	legacyReport.Host.MachineID = "machine-2"
	if _, err := monitor.ApplyDockerReport(legacyReport, nil); err != nil {
		t.Fatalf("ApplyDockerReport legacy: %v", err)
	}

	diag := buildAPITokenDiagnostic(cfg, monitor, nil)
	if diag == nil || !diag.Enabled {
		t.Fatalf("expected diagnostics enabled")
	}
	if diag.TokenCount != 2 {
		t.Fatalf("token count = %d, want 2", diag.TokenCount)
	}
	if diag.UnusedTokenCount != 1 {
		t.Fatalf("unused token count = %d, want 1", diag.UnusedTokenCount)
	}
	if len(diag.Usage) != 1 || diag.Usage[0].TokenID != "token-1" {
		t.Fatalf("expected token usage for token-1")
	}
}

func TestBuildDockerAgentDiagnostic(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)

	now := time.Now().UTC()
	report := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{
			ID:      "agent-1",
			Version: "0.9.0",
		},
		Host: agentsdocker.HostInfo{
			Hostname:  "docker-old",
			MachineID: "machine-old",
		},
		Timestamp: now.Add(-5 * time.Minute),
	}
	if _, err := monitor.ApplyDockerReport(report, &config.APITokenRecord{ID: "token-1"}); err != nil {
		t.Fatalf("ApplyDockerReport: %v", err)
	}

	legacyReport := report
	legacyReport.Agent.ID = "agent-2"
	legacyReport.Agent.Version = ""
	legacyReport.Host.Hostname = "docker-legacy"
	legacyReport.Host.MachineID = "machine-legacy"
	legacyReport.Timestamp = now.Add(-20 * time.Minute)
	if _, err := monitor.ApplyDockerReport(legacyReport, nil); err != nil {
		t.Fatalf("ApplyDockerReport legacy: %v", err)
	}

	diag := buildDockerAgentDiagnostic(monitor, "1.0.0")
	if diag == nil {
		t.Fatalf("expected diagnostics")
	}
	if diag.AgentsTotal != 2 {
		t.Fatalf("agents total = %d, want 2", diag.AgentsTotal)
	}
	if diag.AgentsOutdatedVersion != 1 {
		t.Fatalf("outdated version count = %d, want 1", diag.AgentsOutdatedVersion)
	}
	if diag.AgentsWithoutVersion != 1 {
		t.Fatalf("missing version count = %d, want 1", diag.AgentsWithoutVersion)
	}
	if diag.AgentsWithoutTokenBinding != 1 {
		t.Fatalf("agents without token binding = %d, want 1", diag.AgentsWithoutTokenBinding)
	}
	if diag.AgentsNeedingAttention == 0 {
		t.Fatalf("expected agents needing attention")
	}

	diagnosticText := strings.Join(diag.Notes, "\n")
	for _, attention := range diag.Attention {
		diagnosticText += "\n" + strings.Join(attention.Issues, "\n")
	}
	if strings.Contains(strings.ToLower(diagnosticText), "container runtime") {
		t.Fatalf("Docker diagnostics should not expose generic container-runtime copy, got %q", diagnosticText)
	}
	for _, want := range []string{
		"Docker / Podman module is still using the shared API token",
		"1 Docker / Podman module is out of date",
		"Settings → Infrastructure",
	} {
		if !strings.Contains(diagnosticText, want) {
			t.Fatalf("expected Docker / Podman diagnostic copy %q in %q", want, diagnosticText)
		}
	}
}

func TestBuildDockerAgentDiagnosticEmptyUsesDockerPodmanCopy(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)

	diag := buildDockerAgentDiagnostic(monitor, "1.0.0")
	if diag == nil {
		t.Fatalf("expected diagnostics")
	}

	notes := strings.Join(diag.Notes, "\n")
	if strings.Contains(strings.ToLower(notes), "container runtime") {
		t.Fatalf("empty Docker diagnostics should not expose generic container-runtime copy, got %q", notes)
	}
	for _, want := range []string{
		"No Docker / Podman modules have reported in yet",
		"Settings → Infrastructure",
	} {
		if !strings.Contains(notes, want) {
			t.Fatalf("expected empty Docker / Podman diagnostic copy %q in %q", want, notes)
		}
	}
}

func TestBuildAlertsDiagnostic_LegacySettings(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)

	manager := monitor.GetAlertManager()
	alertCfg := manager.GetConfig()
	alertCfg.Schedule.Grouping.Window = 0
	alertCfg.Schedule.Cooldown = 0
	manager.UpdateConfig(alertCfg)

	diag := buildAlertsDiagnostic(monitor)
	if diag == nil {
		t.Fatalf("expected diagnostics")
	}
	if !diag.MissingCooldown || !diag.MissingGroupingWindow {
		t.Fatalf("expected missing schedule settings")
	}
	if len(diag.Notes) == 0 {
		t.Fatalf("expected notes to be populated")
	}
}

// Triage cases like #1341 hinge on whether a persisted override key matches
// the runtime resource ID. Surface override keys + thresholds in the
// diagnostics export so we don't have to ask users to cat the alerts config.
func TestBuildAlertsDiagnostic_OverridesEmittedForTriage(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor := newMonitorForDiagnostics(t, cfg)

	manager := monitor.GetAlertManager()
	alertCfg := manager.GetConfig()
	alertCfg.Schedule.Cooldown = 600
	alertCfg.Schedule.Grouping.Window = 30

	usage := alertconfig.HysteresisThreshold{Trigger: 50, Clear: 45}
	cpu := alertconfig.HysteresisThreshold{Trigger: 75, Clear: 70}
	alertCfg.Overrides = map[string]alertconfig.ThresholdConfig{
		"pve5-ceph-pool-data_replication": {Usage: &usage},
		"pve5-101":                        {CPU: &cpu, Disabled: true},
	}
	manager.UpdateConfig(alertCfg)

	diag := buildAlertsDiagnostic(monitor)
	if diag == nil {
		t.Fatalf("expected diagnostics")
	}
	if len(diag.Overrides) != 2 {
		t.Fatalf("override count = %d, want 2", len(diag.Overrides))
	}

	byKey := map[string]AlertsOverrideDiagnostic{}
	for _, o := range diag.Overrides {
		byKey[o.Key] = o
	}

	ceph, ok := byKey["pve5-ceph-pool-data_replication"]
	if !ok {
		t.Fatalf("expected ceph pool override key in diagnostics, got keys %v", keysOfOverrideDiag(byKey))
	}
	if got := ceph.Thresholds["usage"]; got != 50 {
		t.Fatalf("ceph usage threshold = %.1f, want 50", got)
	}
	if ceph.Disabled {
		t.Fatalf("ceph override should not be disabled")
	}

	guest, ok := byKey["pve5-101"]
	if !ok {
		t.Fatalf("expected guest override key in diagnostics, got keys %v", keysOfOverrideDiag(byKey))
	}
	if got := guest.Thresholds["cpu"]; got != 75 {
		t.Fatalf("guest cpu threshold = %.1f, want 75", got)
	}
	if !guest.Disabled {
		t.Fatalf("guest override Disabled flag lost in summary")
	}
}

func keysOfOverrideDiag(m map[string]AlertsOverrideDiagnostic) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestBuildDiscoveryDiagnostic_ConfigOnly(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DiscoveryEnabled: true,
		DiscoverySubnet:  "",
		Discovery: config.DiscoveryConfig{
			EnvironmentOverride: " 10.0.0.0/24 ",
		},
	}

	diag := buildDiscoveryDiagnostic(cfg, nil)
	if diag == nil {
		t.Fatalf("expected discovery diagnostics")
	}
	if diag.ConfiguredSubnet != "auto" {
		t.Fatalf("configured subnet = %q, want auto", diag.ConfiguredSubnet)
	}
	if diag.EnvironmentOverride != "10.0.0.0/24" {
		t.Fatalf("environment override = %q, want trimmed", diag.EnvironmentOverride)
	}
	if diag.SubnetAllowlist == nil {
		t.Fatalf("expected allowlist to be initialized")
	}
}

func TestBuildAIChatDiagnostic_WithService(t *testing.T) {
	t.Parallel()
	aiCfg := &config.AIConfig{
		Enabled:   true,
		ChatModel: "ollama:llama3",
	}
	handler := &AIHandler{
		defaultPersistence: stubAIPersistence{cfg: aiCfg, dataDir: t.TempDir()},
	}

	mockSvc := new(MockAIService)
	mockSvc.On("IsRunning").Return(true)
	mockSvc.On("GetBaseURL").Return("http://localhost:1234")
	handler.defaultService = mockSvc

	diag := buildAIChatDiagnostic(&config.Config{}, handler)
	if diag == nil || !diag.Enabled {
		t.Fatalf("expected ai chat to be enabled")
	}
	if !diag.Running || !diag.Healthy {
		t.Fatalf("expected ai chat to be running and healthy")
	}
	if diag.Port != 1234 {
		t.Fatalf("port = %d, want 1234", diag.Port)
	}
	if diag.Model != "ollama:llama3" {
		t.Fatalf("model = %q, want ollama:llama3", diag.Model)
	}
}

func TestCheckVMDiskMonitoring_Success(t *testing.T) {
	t.Parallel()
	responses := map[string]proxmoxTestResponse{
		"/api2/json/nodes":                              {body: `{"data":[{"node":"pve1","status":"online"}]}`},
		"/api2/json/nodes/pve1/qemu":                    {body: `{"data":[{"vmid":100,"name":"vm-100","node":"pve1","status":"running","template":0}]}`},
		"/api2/json/nodes/pve1/qemu/100/status/current": {body: `{"data":{"vmid":100,"status":"running","agent":1}}`},
		// Guest admission must independently verify the authoritative config lock.
		"/api2/json/nodes/pve1/qemu/100/config":           {body: `{"data":{}}`},
		"/api2/json/nodes/pve1/qemu/100/agent/get-fsinfo": {body: `{"data":{"result":[{"name":"root","type":"ext4","mountpoint":"/","total-bytes":100,"used-bytes":50}]}}`},
	}
	server := newProxmoxTestServer(t, responses)
	defer server.Close()

	client := newProxmoxClient(t, server.URL)
	router := &Router{}
	result := router.checkVMDiskMonitoring(context.Background(), client, []proxmox.Node{{Node: "pve1", Status: "online"}})

	if result.VMsFound != 1 || result.VMsWithAgent != 1 || result.VMsWithDiskData != 1 {
		t.Fatalf("unexpected VM stats: %+v", result)
	}
	if !strings.Contains(result.TestResult, "SUCCESS") {
		t.Fatalf("expected success test result, got %q", result.TestResult)
	}
}

func TestCheckVMDiskMonitoring_NoNodes(t *testing.T) {
	t.Parallel()
	result := (&Router{}).checkVMDiskMonitoring(t.Context(), nil, nil)
	if result.TestResult != "No nodes found" {
		t.Fatalf("test result = %q, want No nodes found", result.TestResult)
	}
}

// A running inventory row is not a substitute for a complete status read.
// In particular, rejecting a response must not start a guest-agent diagnostic.
func TestCheckVMDiskMonitoring_RejectsIncompleteStatus(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"data":{"agent":1}}`,
		`{"data":null}`,
		`{"data":{"status":"running","agent":1}} {"errors":"failed tail"}`,
		`{"data":{"vmid":101,"status":"running","agent":1}}`,
	} {
		t.Run(body, func(t *testing.T) {
			var guestCalls atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/nodes":
					_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online"}]}`))
				case "/api2/json/nodes/pve1/qemu":
					_, _ = w.Write([]byte(`{"data":[{"vmid":100,"name":"vm-100","node":"pve1","status":"running","template":0}]}`))
				case "/api2/json/nodes/pve1/qemu/100/status/current":
					_, _ = w.Write([]byte(body))
				default:
					guestCalls.Add(1)
					http.Error(w, "must not reach guest or config", http.StatusInternalServerError)
				}
			}))
			defer server.Close()
			result := (&Router{}).checkVMDiskMonitoring(context.Background(), newProxmoxClient(t, server.URL), []proxmox.Node{{Node: "pve1", Status: "online"}})
			if guestCalls.Load() != 0 || result.VMsWithAgent != 0 || result.VMsWithDiskData != 0 || strings.Contains(result.TestResult, "SUCCESS") {
				t.Fatalf("invalid status became guest evidence: calls=%d result=%+v", guestCalls.Load(), result)
			}
			if len(result.ProblematicVMs) != 1 || result.ProblematicVMs[0].Issue != "Failed to get VM status" {
				t.Fatalf("missing status failure: %+v", result)
			}
		})
	}
}

func TestCheckPhysicalDisks_Found(t *testing.T) {
	t.Parallel()
	responses := map[string]proxmoxTestResponse{
		"/api2/json/nodes":                 {body: `{"data":[{"node":"pve1","status":"online"}]}`},
		"/api2/json/nodes/pve1/disks/list": {body: `{"data":[{"devpath":"/dev/sda","model":"Test","serial":"ABC","type":"sata","health":"PASSED"}]}`},
	}
	server := newProxmoxTestServer(t, responses)
	defer server.Close()

	client := newProxmoxClient(t, server.URL)
	router := &Router{}
	result := router.checkPhysicalDisks(context.Background(), client, config.PVEInstance{}, []proxmox.Node{{Node: "pve1", Status: "online"}})

	if result.NodesWithDisks != 1 || result.TotalDisks != 1 {
		t.Fatalf("unexpected disk totals: %+v", result)
	}
	if !strings.Contains(result.TestResult, "Found 1 disks") {
		t.Fatalf("unexpected test result: %q", result.TestResult)
	}
}

// Listing a node's disks makes Proxmox wake its sleeping hard drives, so
// Diagnostics must not ask where disk polling is told not to (#4504).
func TestCheckPhysicalDisks_FollowsConnectionDiskSettings(t *testing.T) {
	t.Parallel()
	off := false
	for name, tc := range map[string]struct {
		instance   config.PVEInstance
		wantListed []string
		wantResult string
	}{
		"monitoring off":  {config.PVEInstance{MonitorPhysicalDisks: &off}, nil, "Not checked: physical disk monitoring is off for this connection"},
		"agent only":      {config.PVEInstance{PhysicalDiskAgentOnly: true}, nil, "Not checked: this connection reads disks only from Pulse Agent"},
		"node excluded":   {config.PVEInstance{ExcludeNodes: []string{"pve2"}}, []string{"pve1"}, "Found 1 disks across 1 of 1 nodes"},
		"default setting": {config.PVEInstance{}, []string{"pve1", "pve2"}, "Found 2 disks across 2 of 2 nodes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var listed []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if !strings.HasSuffix(r.URL.Path, "/disks/list") {
					_, _ = w.Write([]byte(`{"data":null}`))
					return
				}
				mu.Lock()
				listed = append(listed, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api2/json/nodes/"), "/disks/list"))
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":[{"devpath":"/dev/sda","type":"hdd"}]}`))
			}))
			defer server.Close()

			var diag NodeDiagnostic
			(&Router{}).checkPVENodes(t.Context(), newProxmoxClient(t, server.URL), tc.instance, []proxmox.Node{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "online"}}, &diag)
			result := diag.PhysicalDisks
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(listed, tc.wantListed) {
				t.Fatalf("listed disks on %v, want %v", listed, tc.wantListed)
			}
			if result.TestResult != tc.wantResult {
				t.Fatalf("test result = %q, want %q", result.TestResult, tc.wantResult)
			}
		})
	}
}

func TestCheckPhysicalDisks_PermissionDenied(t *testing.T) {
	t.Parallel()
	responses := map[string]proxmoxTestResponse{
		"/api2/json/nodes":                 {body: `{"data":[{"node":"pve1","status":"online"}]}`},
		"/api2/json/nodes/pve1/disks/list": {status: http.StatusForbidden, body: `{"errors":"forbidden"}`},
	}
	server := newProxmoxTestServer(t, responses)
	defer server.Close()

	client := newProxmoxClient(t, server.URL)
	router := &Router{}
	result := router.checkPhysicalDisks(context.Background(), client, config.PVEInstance{}, []proxmox.Node{{Node: "pve1", Status: "online"}})

	if len(result.NodeResults) != 1 {
		t.Fatalf("expected one node result")
	}
	if result.NodeResults[0].APIResponse != "Permission denied" {
		t.Fatalf("api response = %q, want Permission denied", result.NodeResults[0].APIResponse)
	}
	foundNote := false
	for _, note := range result.Recommendations {
		if strings.Contains(note, "permissions") {
			foundNote = true
			break
		}
	}
	if !foundNote {
		t.Fatalf("expected permissions recommendation")
	}
}

func TestCheckVMDiskMonitoring_BackupAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		config         proxmoxTestResponse
		agentStatus    int
		lockInFlight   bool
		wantAgentCalls int32
		wantPermission bool
	}{
		{name: "backup-only-in-config", config: proxmoxTestResponse{body: `{"data":{"lock":"backup"}}`}},
		{name: "snapshot-lock", config: proxmoxTestResponse{body: `{"data":{"lock":"snapshot"}}`}},
		{name: "lock-permission-denied", config: proxmoxTestResponse{status: http.StatusForbidden}},
		{name: "lock-unavailable", config: proxmoxTestResponse{status: http.StatusNotFound}},
		{name: "lock-null", config: proxmoxTestResponse{body: `{"data":null}`}},
		{name: "lock-malformed", config: proxmoxTestResponse{body: `{"data":{"lock":true}}`}},
		{name: "lock-starts-in-flight", config: proxmoxTestResponse{body: `{"data":{}}`}, lockInFlight: true, wantAgentCalls: 1},
		{name: "completed-agent-permission-refusal", config: proxmoxTestResponse{body: `{"data":{}}`}, agentStatus: http.StatusForbidden, wantAgentCalls: 2, wantPermission: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var locked atomic.Bool
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/nodes":
					_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online"}]}`))
				case "/api2/json/nodes/pve1/qemu":
					_, _ = w.Write([]byte(`{"data":[{"vmid":100,"name":"vm-100","node":"pve1","status":"running","template":0}]}`))
				case "/api2/json/nodes/pve1/qemu/100/status/current":
					// As on the failed CI fixture, current status alone has no lock field.
					_, _ = w.Write([]byte(`{"data":{"vmid":100,"status":"running","agent":1}}`))
				case "/api2/json/nodes/pve1/qemu/100/config":
					if locked.Load() {
						_, _ = w.Write([]byte(`{"data":{"lock":"backup"}}`))
						return
					}
					if tc.config.status != 0 {
						w.WriteHeader(tc.config.status)
					}
					_, _ = w.Write([]byte(tc.config.body))
				case "/api2/json/nodes/pve1/qemu/100/agent/get-fsinfo":
					calls.Add(1)
					if tc.lockInFlight {
						locked.Store(true)
					}
					if tc.agentStatus != 0 {
						w.WriteHeader(tc.agentStatus)
						return
					}
					_, _ = w.Write([]byte(`{"data":{"result":[{"name":"root","type":"ext4","mountpoint":"/","total-bytes":100,"used-bytes":50}]}}`))
				default:
					t.Errorf("unexpected diagnostic request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			result := (&Router{}).checkVMDiskMonitoring(context.Background(), newProxmoxClient(t, server.URL), []proxmox.Node{{Node: "pve1", Status: "online"}})
			if result.VMsFound != 1 || result.VMsWithAgent != 1 || result.VMsWithDiskData != 0 || strings.Contains(result.TestResult, "SUCCESS") {
				t.Fatalf("locked/unverified/refused data must not become successful diagnostics: %+v", result)
			}
			if calls.Load() != tc.wantAgentCalls {
				t.Fatalf("guest requests = %d, want %d", calls.Load(), tc.wantAgentCalls)
			}
			if tc.wantPermission && result.TestResult != "Permission denied accessing guest agent" {
				t.Fatalf("completed permission refusal lost: %q", result.TestResult)
			}
		})
	}
}

// Only target-free diagnostics runtime state and a pinned synthetic TLS peer.
// No native ACL, credential, backup, guest-agent or installed target is changed.
func newDiagnosticsAPIRejectionFixture(t *testing.T, pveStatus, pbsStatus int) (*Router, *atomic.Int32, *atomic.Int32, *atomic.Bool) {
	t.Helper()
	var pveReads, pbsReads atomic.Int32
	var recovered atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet || strings.Contains(r.URL.Path, "/agent/") || strings.HasSuffix(r.URL.Path, "/access/ticket") {
			t.Errorf("diagnostic made unexpected guest or credential request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		status := pveStatus
		wantAuth := "PVEAPIToken=fixture@pve!reader=fixture-token"
		payload := `{"data":[]}`
		if r.URL.Path == "/api2/json/version" {
			pbsReads.Add(1)
			status = pbsStatus
			wantAuth = "PBSAPIToken=fixture@pbs!reader:fixture-token"
			payload = `{"data":{"version":"3.4.2","release":"fixture"}}`
		} else {
			pveReads.Add(1)
		}
		if r.Header.Get("Authorization") != wantAuth {
			t.Error("diagnostic changed the fixture credential")
			w.WriteHeader(401)
			return
		}
		if recovered.Load() {
			io.WriteString(w, payload)
		} else {
			w.WriteHeader(status)
			io.WriteString(w, "API error 401: permission denied; private-fixture-body")
		}
	}))
	t.Cleanup(server.Close)
	pin := sha256.Sum256(server.Certificate().Raw)
	cfg := &config.Config{DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{Name: "private-pve-fixture", Host: server.URL, TokenName: "fixture@pve!reader", TokenValue: "fixture-token", VerifySSL: true, Fingerprint: hex.EncodeToString(pin[:])}},
		PBSInstances: []config.PBSInstance{{Name: "private-pbs-fixture", Host: server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture-token", VerifySSL: true, Fingerprint: hex.EncodeToString(pin[:])}},
	}
	monitor := newMonitorForDiagnostics(t, &config.Config{DataPath: t.TempDir()})
	return &Router{config: cfg, monitor: monitor}, &pveReads, &pbsReads, &recovered
}

func TestComputeDiagnosticsAPIRejectionsPreserveCredentials(t *testing.T) {
	t.Parallel()
	for _, status := range []int{401, 403, 502} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			router, pveReads, pbsReads, recovered := newDiagnosticsAPIRejectionFixture(t, status, status)
			originalPVE := append([]config.PVEInstance(nil), router.config.PVEInstances...)
			originalPBS := append([]config.PBSInstance(nil), router.config.PBSInstances...)
			diag := router.computeDiagnostics(context.Background())
			wantKind := map[int]string{401: "proxmox_auth_rejected", 403: "proxmox_permission_denied", 502: "proxmox_api_error"}[status]
			if len(diag.Nodes) != 1 || len(diag.PBS) != 1 || diag.Nodes[0].ErrorKind != wantKind || diag.PBS[0].Probe.ErrorKind != wantKind || diag.Nodes[0].Connected || diag.PBS[0].Probe.Connected {
				t.Fatalf("diagnostic refusal lost at producer: nodes=%+v PBS=%+v", diag.Nodes, diag.PBS)
			}
			if pveReads.Load() != 1 || pbsReads.Load() != 1 {
				t.Fatalf("token diagnostics repeated rejected requests: PVE=%d PBS=%d", pveReads.Load(), pbsReads.Load())
			}
			if len(diag.Errors) != 2 || !strings.HasPrefix(diag.Errors[0], "PVE connection 1 check:") || !strings.HasPrefix(diag.Errors[1], "PBS connection 1 live check:") {
				t.Fatalf("existing displayed summary omits/misattributes safe API guidance: %+v", diag.Errors)
			}
			for _, summary := range diag.Errors {
				for _, private := range []string{"private-fixture-body", "private-pve-fixture", "private-pbs-fixture", router.config.PVEInstances[0].Host, "fixture-token", "fixture@"} {
					if strings.Contains(summary, private) {
						t.Errorf("display/share summary introduced private identity %q: %s", private, summary)
					}
				}
			}
			rec := httptest.NewRecorder()
			writeDiagnosticsResponse(rec, diag, time.Time{})
			var wire DiagnosticsInfo
			if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(wire.Errors, diag.Errors) || wire.Nodes[0].Troubleshooting != diag.Nodes[0].Troubleshooting || wire.PBS[0].Probe.ErrorKind != wantKind {
				t.Fatal("actual HTTP serializer lost guidance or source attribution")
			}
			recovered.Store(true) // Change only this synthetic server's ACL outcome.
			current := router.computeDiagnostics(context.Background())
			if !current.Nodes[0].Connected || !current.PBS[0].Probe.Connected || current.PBS[0].Connected || len(current.Errors) != 0 {
				t.Fatalf("normal read recovery/independent scheduler state lost: nodes=%+v PBS=%+v errors=%+v", current.Nodes, current.PBS, current.Errors)
			}
			if !reflect.DeepEqual(router.config.PVEInstances, originalPVE) || !reflect.DeepEqual(router.config.PBSInstances, originalPBS) {
				t.Fatal("diagnostics changed saved TLS trust, credentials or target configuration")
			}
		})
	}
}

func TestDiagnosticsProxmoxNodeSelection(t *testing.T) {
	for name, tc := range map[string]struct {
		instance config.PVEInstance
		want     int
	}{
		"include":      {config.PVEInstance{IncludeNodes: []string{" A "}}, 1},
		"exclude wins": {config.PVEInstance{IncludeNodes: []string{"a", "c"}, ExcludeNodes: []string{"C"}}, 1},
		"no match":     {config.PVEInstance{IncludeNodes: []string{"other"}}, 0},
		"reads off":    {config.PVEInstance{IncludeNodes: []string{"a"}, DisableGuestAgentReads: true}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			// An opaque transport permits status reads but deliberately
			// cannot run guest commands. Check both the initial status
			// and detailed sample without simulating guest success.
			statusReads := 0
			tr := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				path := strings.TrimPrefix(req.URL.Path, "/api2/json")
				var data string
				switch path {
				case "/nodes/a/status":
					data = `{"pveversion":"selected"}`
				case "/nodes/a/disks/list":
					data = `[]`
				case "/nodes/a/qemu":
					if tc.instance.DisableGuestAgentReads {
						t.Error("VM disk diagnostics started despite guest agent opt-out")
					}
					data = `[{"vmid":103,"node":"c","status":"running"},{"vmid":101,"node":"a","status":"running"}]`
				case "/nodes/a/qemu/101/status/current":
					statusReads++
					data = `{"vmid":101,"status":"running","agent":1}`
				default:
					t.Errorf("unexpected request: %s", path)
					data = "null"
				}
				if tc.want == 0 {
					t.Errorf("no selected node: %s", path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":` + data + `}`)), Header: make(http.Header)}, nil
			})
			client, err := proxmox.NewClientWithTransport(t.Context(), proxmox.ClientConfig{Host: "https://pve.invalid", TokenName: "test@pam!monitor", TokenValue: "test"}, tr)
			if err != nil {
				t.Fatal(err)
			}
			nodes := []proxmox.Node{{Node: "c", Status: "online"}, {Node: "a", Status: "online"}}
			var diag NodeDiagnostic
			(&Router{}).checkPVENodes(t.Context(), client, tc.instance, nodes, &diag)
			vm := diag.VMDiskCheck
			if tc.instance.DisableGuestAgentReads {
				if statusReads != 0 || !strings.Contains(vm.TestResult, "turned off") || diag.PhysicalDisks.NodesChecked != tc.want {
					t.Fatalf("status reads=%d disks=%+v vm=%+v", statusReads, diag.PhysicalDisks, vm)
				}
				return
			}
			if diag.ClusterInfo.Nodes != tc.want || diag.PhysicalDisks.NodesChecked != tc.want || vm.VMsFound != tc.want || vm.VMsWithAgent != tc.want || vm.VMsWithDiskData != 0 || statusReads != 2*tc.want {
				t.Fatalf("wrong selection: status reads=%d cluster=%+v disks=%+v vm=%+v", statusReads, diag.ClusterInfo, diag.PhysicalDisks, vm)
			}
			if tc.want == 1 && (diag.Details == nil || diag.Details.NodeCount != 1 || diag.Details.Version != "selected" || vm.TestVMID != 101) {
				t.Fatalf("wrong sample: %+v %+v", diag.Details, vm)
			}
		})
	}
}
