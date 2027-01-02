package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/api"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
	"github.com/rcourtman/pulse-go-rewrite/pkg/extensions"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
	"github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

func TestRunBindsPackagedVersionIdentity(t *testing.T) {
	previous := updates.BuildVersion
	t.Cleanup(func() {
		updates.BuildVersion = previous
	})

	updates.BuildVersion = "stale-image-version"
	bindRuntimeVersion(" 6.2.2-patrol.qualification.5cffa5462 ")

	versionInfo, err := updates.GetCurrentVersion()
	if err != nil {
		t.Fatalf("get current version: %v", err)
	}
	if got, want := versionInfo.Version, "6.2.2-patrol.qualification.5cffa5462"; got != want {
		t.Fatalf("runtime version = %q, want packaged version %q", got, want)
	}
}

func TestAgentIngestHandler(t *testing.T) {
	t.Parallel()

	var innerCalled bool
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		innerCalled = true
		w.WriteHeader(http.StatusOK)
	})
	h := agentIngestHandler(inner)

	cases := []struct {
		path      string
		wantInner bool
		wantCode  int
	}{
		{"/api/agents/agent/report", true, http.StatusOK},
		{"/api/agents/docker/report", true, http.StatusOK},
		{"/api/agents/kubernetes/report", true, http.StatusOK},
		{"/api/agents/agent/lookup", true, http.StatusOK},
		{"/api/agents/agent/config", true, http.StatusOK},
		{"/api/agent/ws", true, http.StatusOK},
		{"/api/agent/proxmox-proxy/ws", true, http.StatusOK},
		{"/api/auto-register", true, http.StatusOK},
		{"/api/agent/version", true, http.StatusOK},
		{"/api/server/info", true, http.StatusOK},
		{"/install.sh", true, http.StatusOK},
		{"/install.ps1", true, http.StatusOK},
		{"/download/pulse-agent", true, http.StatusOK},
		{"/download/pulse-agent-helper", true, http.StatusOK},
		{"/download/pulse-agent-runner", true, http.StatusOK},
		// Everything outside the agent-ingest surface must be rejected so the
		// dedicated port never exposes the web UI or the rest of the REST API.
		{"/", false, http.StatusNotFound},
		{"/index.html", false, http.StatusNotFound},
		{"/api/health", false, http.StatusNotFound},
		{"/api/state", false, http.StatusNotFound},
		{"/api/security/status", false, http.StatusNotFound},
		{"/api/agents", false, http.StatusNotFound},
		{"/api/agents/../security/status", false, http.StatusNotFound},
		{"/api/agents//agent/report", false, http.StatusNotFound},
		{"/api/agent/ws/extra", false, http.StatusNotFound},
		{"/api/agent/proxmox-proxy", false, http.StatusNotFound},
		{"/api/auto-unregister", false, http.StatusNotFound},
		{"/api/setup-script", false, http.StatusNotFound},
		{"/download/", false, http.StatusNotFound},
		{"/install.sh/extra", false, http.StatusNotFound},
	}
	for _, tc := range cases {
		innerCalled = false
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if innerCalled != tc.wantInner {
			t.Errorf("path %q: innerCalled=%v, want %v", tc.path, innerCalled, tc.wantInner)
		}
		if rec.Code != tc.wantCode {
			t.Errorf("path %q: status=%d, want %d", tc.path, rec.Code, tc.wantCode)
		}
	}
}

func TestAgentControlPlaneListenerAdmitsCommandWebSocket(t *testing.T) {
	t.Parallel()

	execServer := agentexec.NewServer(func(token, agentID, hostname string) bool {
		return token == "exec-token" && agentID == "docker-agent" && hostname == "docker-host"
	})
	t.Cleanup(execServer.Shutdown)
	server := httptest.NewServer(agentIngestHandler(http.HandlerFunc(execServer.HandleWebSocket)))
	defer server.Close()

	origin, err := securityutil.HTTPOriginForWebSocketBaseURL(server.URL)
	if err != nil {
		t.Fatalf("origin: %v", err)
	}
	headers := http.Header{}
	headers.Set("Origin", origin)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/agent/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("dial dedicated agent command websocket: %v", err)
	}
	defer conn.Close()

	registration, err := agentexec.NewMessage(agentexec.MsgTypeAgentRegister, "", agentexec.AgentRegisterPayload{
		AgentID: "docker-agent", Hostname: "docker-host", Token: "exec-token",
	})
	if err != nil {
		t.Fatalf("registration message: %v", err)
	}
	if err := conn.WriteJSON(registration); err != nil {
		t.Fatalf("write registration: %v", err)
	}
	var response agentexec.Message
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatalf("read registration acknowledgement: %v", err)
	}
	var acknowledged agentexec.RegisteredPayload
	if err := response.DecodePayload(&acknowledged); err != nil {
		t.Fatalf("decode acknowledgement: %v", err)
	}
	if !acknowledged.Success || !execServer.IsAgentConnected("docker-agent") {
		t.Fatalf("dedicated listener did not admit command channel: %+v", acknowledged)
	}
}

func TestBusinessHooks(t *testing.T) {
	called := false
	hook := func(store *metrics.Store) {
		called = true
	}

	SetBusinessHooks(BusinessHooks{
		OnMetricsStoreReady: hook,
	})

	globalHooksMu.Lock()
	defer globalHooksMu.Unlock()

	if globalHooks.OnMetricsStoreReady == nil {
		t.Error("expected OnMetricsStoreReady to be set")
	}

	// Manually trigger to verify it works
	globalHooks.OnMetricsStoreReady(nil)
	if !called {
		t.Error("expected hook to be called")
	}

}

func TestRuntimeIdentityForBusinessHooks(t *testing.T) {
	t.Parallel()

	if got := runtimeIdentityForBusinessHooks(BusinessHooks{}); got.Build != pkglicensing.RuntimeBuildCommunity {
		t.Fatalf("empty hooks runtime build=%q, want community", got.Build)
	}

	got := runtimeIdentityForBusinessHooks(BusinessHooks{
		BindAuditAdminEndpoints: func(defaults extensions.AuditAdminEndpoints, runtime extensions.AuditAdminRuntime) extensions.AuditAdminEndpoints {
			return defaults
		},
	})
	if got.Build != pkglicensing.RuntimeBuildPro {
		t.Fatalf("enterprise hooks runtime build=%q, want pro", got.Build)
	}

	got = runtimeIdentityForBusinessHooks(BusinessHooks{
		ResolveAuditStoreConfig: func(string) extensions.AuditStoreConfig {
			return extensions.AuditStoreConfig{}
		},
	})
	if got.Build != pkglicensing.RuntimeBuildPro {
		t.Fatalf("audit store config hook runtime build=%q, want pro", got.Build)
	}

	got = runtimeIdentityForBusinessHooks(BusinessHooks{
		ResolveMonitoredSystemAdmissionPolicy: func(context.Context, extensions.MonitoredSystemAdmissionInput) extensions.MonitoredSystemAdmissionDecision {
			return extensions.MonitoredSystemAdmissionDecision{}
		},
	})
	if got.Build != pkglicensing.RuntimeBuildPro {
		t.Fatalf("commercial admission hook runtime build=%q, want pro", got.Build)
	}
	got = runtimeIdentityForBusinessHooks(BusinessHooks{
		GenerateBackupHealthReport: func(reporting.BackupHealthData, reporting.ReportFormat) ([]byte, string, error) { return nil, "", nil },
	})
	if got.Build != pkglicensing.RuntimeBuildPro {
		t.Fatalf("private backup renderer hook runtime build=%q, want pro", got.Build)
	}
}

func TestPerformAutoImport_Success(t *testing.T) {
	capture := setCaptureAuditLogger(t)

	// Setup temp directory
	tmpDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tmpDir)

	// Create a persistence instance to generate valid encrypted payload
	sourceDir := t.TempDir()
	sourcePersistence := config.NewConfigPersistence(sourceDir)

	passphrase := "test-pass"
	encryptedData, err := sourcePersistence.ExportConfig(passphrase)
	if err != nil {
		t.Fatalf("failed to generate export data: %v", err)
	}

	t.Setenv("PULSE_INIT_CONFIG_DATA", encryptedData)
	t.Setenv("PULSE_INIT_CONFIG_FILE", "")
	t.Setenv("PULSE_INIT_CONFIG_PASSPHRASE", passphrase)

	// Run PerformAutoImport
	if err := PerformAutoImport(); err != nil {
		t.Fatalf("PerformAutoImport failed: %v", err)
	}

	if len(capture.events) != 1 {
		t.Fatalf("expected 1 audit event, got %d", len(capture.events))
	}

	event := capture.events[0]
	if event.EventType != "config_auto_import" {
		t.Fatalf("unexpected event type: %s", event.EventType)
	}
	if !event.Success {
		t.Fatal("expected success audit event")
	}
	if event.User != "system" {
		t.Fatalf("unexpected audit user: %q", event.User)
	}
	if event.Path != "/startup/auto-import" {
		t.Fatalf("unexpected audit path: %q", event.Path)
	}
	if !strings.Contains(event.Details, "source=env_data") {
		t.Fatalf("expected source in details, got %q", event.Details)
	}

	// Verify persistence file created (nodes.enc is a good indicator)
	_, err = os.Stat(filepath.Join(tmpDir, "nodes.enc"))
	if err != nil {
		if os.IsNotExist(err) {
			t.Error("expected nodes.enc to be created")
		} else {
			t.Error(err)
		}
	}
}

func availableTCPPort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	return listener.Addr().(*net.TCPAddr).Port
}

func waitForHTTPStatus(t *testing.T, url string, want int) {
	t.Helper()

	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	var lastStatus int
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			lastStatus = resp.StatusCode
			resp.Body.Close()
			if lastStatus == want {
				return
			}
		} else {
			lastErr = err
		}
		time.Sleep(50 * time.Millisecond)
	}

	if lastErr != nil {
		t.Fatalf("timed out waiting for %s: last error: %v", url, lastErr)
	}
	t.Fatalf("timed out waiting for %s: last status %d, want %d", url, lastStatus, want)
}

// Minimal test for Server startup context cancellation
func TestServerRun_Shutdown(t *testing.T) {
	// Setup minimal environment
	tmpDir := t.TempDir()
	// Run() reports startup failures over outbound telemetry; a test boot is
	// not an installation, so opt this process out at the config layer too.
	t.Setenv("PULSE_TELEMETRY", "false")
	t.Setenv("PULSE_DATA_DIR", tmpDir)
	t.Setenv("PULSE_CONFIG_PATH", tmpDir)
	t.Setenv("BIND_ADDRESS", "127.0.0.1")
	t.Setenv("FRONTEND_PORT", fmt.Sprintf("%d", availableTCPPort(t)))

	oldMetricsPort := MetricsPort
	MetricsPort = 0
	defer func() { MetricsPort = oldMetricsPort }()

	// Create a minimal config; environment variables own the listener ports for this test.
	configFile := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configFile, []byte("bindAddress: 127.0.0.1\nfrontendPort: 0"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	// Cancel immediately/shortly to trigger shutdown path
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	err := Run(ctx, "test-version")

	if err != nil && err != context.Canceled {
		t.Logf("Run returned: %v", err)
	}
}

// An open event stream never finishes by itself. Docker kills Pulse 10 seconds
// after asking it to stop, so the stream must not hold up the rest of shutdown.
func TestStopHTTPServersClosesOpenStreams(t *testing.T) {
	streamEnded := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(streamEnded)
	}))
	defer ts.Close()

	resp, err := http.Get(ts.URL)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer resp.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	stopHTTPServers(ctx, 100*time.Millisecond, nil, ts.Config)
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("shutdown waited %s for an open stream", elapsed)
	}
	select {
	case <-streamEnded:
	case <-time.After(3 * time.Second):
		t.Fatal("stream was left running after shutdown")
	}
}

func TestServerRunFailsFastWhenFrontendPortIsAlreadyBound(t *testing.T) {
	// Run() reports startup failures over outbound telemetry; a test boot is
	// not an installation, so opt this process out at the config layer too.
	t.Setenv("PULSE_TELEMETRY", "false")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	tmpDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tmpDir)
	t.Setenv("BIND_ADDRESS", "127.0.0.1")
	t.Setenv("FRONTEND_PORT", fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port))

	oldMetricsPort := MetricsPort
	MetricsPort = 0
	defer func() { MetricsPort = oldMetricsPort }()

	err = Run(context.Background(), "test-version")
	if err == nil || !strings.Contains(err.Error(), "failed to bind UI/API server") {
		t.Fatalf("expected frontend bind failure, got %v", err)
	}
}

func TestServerRunKeepsFrontendWhenMetricsPortConflicts(t *testing.T) {
	// Run() reports startup failures over outbound telemetry; a test boot is
	// not an installation, so opt this process out at the config layer too.
	t.Setenv("PULSE_TELEMETRY", "false")
	port := availableTCPPort(t)

	tmpDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tmpDir)
	t.Setenv("BIND_ADDRESS", "127.0.0.1")
	t.Setenv("FRONTEND_PORT", fmt.Sprintf("%d", port))

	oldMetricsPort := MetricsPort
	MetricsPort = port
	defer func() { MetricsPort = oldMetricsPort }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, "test-version")
	}()

	waitForHTTPStatus(t, fmt.Sprintf("http://127.0.0.1:%d/api/health", port), http.StatusOK)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Run to shut down")
	}
}

func TestServerRun_RejectsWildcardTrustedProxyCIDR(t *testing.T) {
	tmpDir := t.TempDir()
	// Run() reports startup failures over outbound telemetry; a test boot is
	// not an installation, so opt this process out at the config layer too.
	t.Setenv("PULSE_TELEMETRY", "false")
	t.Setenv("PULSE_DATA_DIR", tmpDir)
	t.Setenv("PULSE_CONFIG_PATH", tmpDir)
	t.Setenv("PULSE_TRUSTED_PROXY_CIDRS", "0.0.0.0/0")

	configFile := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configFile, []byte("bindAddress: 127.0.0.1\nfrontendPort: 0"), 0644); err != nil {
		t.Fatal(err)
	}

	err := Run(context.Background(), "test-version")
	if err == nil || !strings.Contains(err.Error(), "wildcard trust range") {
		t.Fatalf("expected wildcard trusted proxy configuration to be rejected, got %v", err)
	}
}

// Node connection test counts must reach the telemetry snapshot, and counts
// older than the reporting window must not, otherwise the add-node stall this
// counter exists to measure cannot be read from the fleet.
func TestApplyNodeTestTelemetrySnapshotReadsTallyWithinWindow(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	now := time.Now().UTC()

	if err := persistence.RecordNodeTestOutcome(true, now.AddDate(0, 0, -40)); err != nil {
		t.Fatalf("record stale outcome: %v", err)
	}
	if err := persistence.RecordNodeTestOutcome(true, now); err != nil {
		t.Fatalf("record failure: %v", err)
	}
	if err := persistence.RecordNodeTestOutcome(false, now); err != nil {
		t.Fatalf("record success: %v", err)
	}

	var snap telemetry.Snapshot
	applyNodeTestTelemetrySnapshot(&snap, persistence, now)

	if snap.NodeTestAttempts30d != 2 {
		t.Fatalf("NodeTestAttempts30d = %d, want 2", snap.NodeTestAttempts30d)
	}
	if snap.NodeTestFailures30d != 1 {
		t.Fatalf("NodeTestFailures30d = %d, want 1", snap.NodeTestFailures30d)
	}
}

// A missing tally is the normal state on an install that has never opened the
// add-node dialog, and must report zero rather than fail the snapshot.
func TestApplyNodeTestTelemetrySnapshotToleratesMissingTally(t *testing.T) {
	t.Parallel()

	var snap telemetry.Snapshot
	applyNodeTestTelemetrySnapshot(&snap, config.NewConfigPersistence(t.TempDir()), time.Now().UTC())
	if snap.NodeTestAttempts30d != 0 || snap.NodeTestFailures30d != 0 {
		t.Fatalf("counts = %d/%d, want 0/0", snap.NodeTestAttempts30d, snap.NodeTestFailures30d)
	}
}

func TestProductionTelemetrySnapshotCollector_ReadOnlyLegacyFilesUnchanged(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	// Seed legacy plaintext files across every config & history store read by
	// collectTelemetrySnapshot and applyPulseIntelligenceTelemetrySnapshotWithMode.
	legacyFiles := map[string]string{
		"truenas.enc":                   `[{"id":"tn1","name":"nas","host":"https://nas.local"}]`,
		"vmware.enc":                    `[{"id":"vc1","name":"vc","host":"https://vc.local"}]`,
		"availability_targets.enc":      `[{"id":"av1","name":"web","type":"http","target":"https://example.com"}]`,
		"email.enc":                     `{"enabled":true,"smtpHost":"smtp.example.com","smtpPort":587}`,
		"apprise.enc":                   `{"enabled":true,"mode":"cli","targets":["mailto://a@example.com"]}`,
		"webhooks.json":                 `[{"id":"wh1","name":"legacy","url":"https://example.com/hook","enabled":true}]`,
		"relay.enc":                     `{"enabled":false}`,
		"oidc.enc":                      `{"enabled":true,"issuerUrl":"https://idp.example.com","clientId":"cid"}`,
		"ai.enc":                        `{"enabled":true,"provider":"openai","patrol_enabled":true}`,
		"ai_findings.json":              `{"version":2,"findings":{"f1":{"id":"f1","severity":"warning"}},"suppression_rules":{}}`,
		"ai_usage_history.json":         `{"version":1,"events":[]}`,
		"ai_patrol_runs.json":           `{"version":1,"runs":[]}`,
		"external_agent_activity.json":  `{"version":1,"events":[]}`,
		"workflow_prompt_activity.json": `{"version":1,"events":[]}`,
		"audit_read_activity.json":      `{"version":1,"events":[]}`,
		"agent_profiles.json":           `[{"id":"prof-1","name":"default"}]`,
	}
	beforeContents := make(map[string][]byte, len(legacyFiles))
	for name, content := range legacyFiles {
		fp := filepath.Join(dir, name)
		if err := os.WriteFile(fp, []byte(content), 0o600); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
		beforeContents[name] = []byte(content)
	}

	entriesBefore, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir before: %v", err)
	}
	beforeSet := make(map[string]struct{}, len(entriesBefore))
	for _, e := range entriesBefore {
		beforeSet[e.Name()] = struct{}{}
	}

	now := time.Now().UTC()
	var snap telemetry.Snapshot
	applyPersistedConnectionsTelemetrySnapshot(&snap, p)
	applyPersistedFeatureConfigTelemetrySnapshot(&snap, p, now, true, false, 0)
	applyNodeTestTelemetrySnapshot(&snap, p, now)
	applyPulseIntelligenceTelemetrySnapshotWithMode(&snap, p, &config.Config{}, telemetry.PulseIntelligenceActionSnapshot{}, now, true)

	if snap.ConfiguredConnections != 3 || !snap.NotificationsEnabled || !snap.SSOEnabled || !snap.AIEnabled || snap.AgentProfiles != 1 {
		t.Fatalf("expected legacy files to be read accurately: conns=%d notif=%v sso=%v ai=%v profiles=%d",
			snap.ConfiguredConnections, snap.NotificationsEnabled, snap.SSOEnabled, snap.AIEnabled, snap.AgentProfiles)
	}

	entriesAfter, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir after: %v", err)
	}
	if len(entriesAfter) != len(entriesBefore) {
		t.Fatalf("directory file count changed during read-only telemetry collection: before=%d after=%d", len(entriesBefore), len(entriesAfter))
	}
	for _, e := range entriesAfter {
		if _, ok := beforeSet[e.Name()]; !ok {
			t.Fatalf("unexpected new file created during read-only telemetry collection: %s", e.Name())
		}
	}
	for name, expected := range beforeContents {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("file %s missing after read-only collection: %v", name, err)
		}
		if string(got) != string(expected) {
			t.Fatalf("legacy file %s was rewritten during read-only telemetry collection", name)
		}
	}
}

func TestRound35_OptedOutPreviewDoesNotChmodLicenseKey(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	keyPath := filepath.Join(dir, ".license-key")
	keyBytes := make([]byte, 32)
	for i := range keyBytes {
		keyBytes[i] = byte(i + 1)
	}
	if err := os.WriteFile(keyPath, keyBytes, 0o644); err != nil {
		t.Fatalf("seed .license-key: %v", err)
	}
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("chmod .license-key 0644: %v", err)
	}

	mtp := config.NewMultiTenantPersistence(dir)
	lh := api.NewLicenseHandlers(mtp, false)
	t.Cleanup(lh.StopAllBackgroundLoops)

	// Case 1: Service not yet loaded; read-only preview must not initialize
	// persistence or chmod .license-key.
	previewCtx := telemetry.WithPreviewMode(context.Background())
	var snap1 telemetry.Snapshot
	applyLicenseTelemetrySnapshot(&snap1, previewCtx, lh, true)

	info1, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat .license-key after unloaded preview: %v", err)
	}
	if perm := info1.Mode().Perm(); perm != 0o644 {
		t.Fatalf("unloaded preview mutated .license-key permissions: got %o want 0644", perm)
	}

	// Case 2: Service already loaded in cache, then key permissions observed at
	// 0644; read-only preview must read the cached service without invoking
	// getPersistenceForOrg (which would chmod .license-key back to 0600).
	_ = lh.Service(context.Background())
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("restore .license-key 0644: %v", err)
	}
	var snap2 telemetry.Snapshot
	applyLicenseTelemetrySnapshot(&snap2, previewCtx, lh, true)

	info2, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat .license-key after cached preview: %v", err)
	}
	if perm := info2.Mode().Perm(); perm != 0o644 {
		t.Fatalf("cached preview mutated .license-key permissions: got %o want 0644", perm)
	}
}
