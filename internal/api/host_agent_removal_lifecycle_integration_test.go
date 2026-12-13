package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/agenttokens"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/audit"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/stretchr/testify/require"
)

type hostRemovalLifecycleHTTPRuntime struct {
	config  *config.Config
	monitor *monitoring.Monitor
	router  *Router
}

func newHostRemovalLifecycleHTTPRuntime(
	t *testing.T,
	dataPath string,
	tokens []config.APITokenRecord,
) *hostRemovalLifecycleHTTPRuntime {
	t.Helper()
	cfg := &config.Config{
		DataPath:      dataPath,
		ConfigPath:    dataPath,
		MetricsDBPath: filepath.Join(dataPath, "lifecycle-metrics.db"),
		APITokens:     append([]config.APITokenRecord(nil), tokens...),
	}
	monitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	router := newTestRouter(t, cfg, monitor, nil, nil, func() error { return nil }, "6.1.1")
	return &hostRemovalLifecycleHTTPRuntime{
		config:  cfg,
		monitor: monitor,
		router:  router,
	}
}

func (runtime *hostRemovalLifecycleHTTPRuntime) stop() {
	if runtime == nil {
		return
	}
	if runtime.router != nil {
		runtime.router.shutdownBackgroundWorkers()
		runtime.router = nil
	}
	if runtime.monitor != nil {
		runtime.monitor.Stop()
		runtime.monitor = nil
	}
}

func serveHostRemovalLifecycleRequest(
	t *testing.T,
	runtime *hostRemovalLifecycleHTTPRuntime,
	method string,
	path string,
	rawToken string,
	body []byte,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Accept", "application/json")
	if rawToken != "" {
		req.Header.Set("X-API-Token", rawToken)
	}
	rec := httptest.NewRecorder()
	runtime.router.Handler().ServeHTTP(rec, req)
	return rec
}

func postHostRemovalLifecycleReport(
	t *testing.T,
	runtime *hostRemovalLifecycleHTTPRuntime,
	rawToken string,
	report agentshost.Report,
) (int, string, string) {
	t.Helper()
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	rec := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodPost,
		"/api/agents/agent/report",
		rawToken,
		body,
	)
	var response struct {
		AgentID string `json:"agentId"`
	}
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode report response: %v", err)
		}
	}
	return rec.Code, response.AgentID, rec.Body.String()
}

func TestHostAgentRemovalLifecycleThroughAuthenticatedRouterAndRestart(t *testing.T) {
	dataPath := t.TempDir()
	now := time.Now().UTC()
	const (
		adminRaw   = "issue-1581-admin-token-123.12345678"
		sharedRaw  = "issue-1581-shared-agent-token-123.12345678"
		expiredRaw = "issue-1581-expired-agent-token-123.12345678"
		wrongRaw   = "issue-1581-wrong-scope-token-123.12345678"
		revokedRaw = "issue-1581-revoked-token-123.12345678"
	)

	admin := newTokenRecord(t, adminRaw, []string{config.ScopeWildcard}, nil)
	shared := newTokenRecord(
		t,
		sharedRaw,
		[]string{config.ScopeAgentReport, config.ScopeAgentConfigRead},
		nil,
	)
	expired := newTokenRecord(t, expiredRaw, []string{config.ScopeAgentReport}, nil)
	expiredAt := now.Add(-time.Hour)
	expired.ExpiresAt = &expiredAt
	wrongScope := newTokenRecord(t, wrongRaw, []string{config.ScopeMonitoringRead}, nil)
	initialTokens := []config.APITokenRecord{admin, shared, expired, wrongScope}
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens(initialTokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	targetReport := agentshost.Report{
		Host: agentshost.HostInfo{
			ID:        "systemd-machine-id",
			MachineID: "systemd-machine-id",
			Hostname:  "target.local",
			Platform:  "linux",
		},
		Agent: agentshost.AgentInfo{
			ID:      "persisted-target-agent-id",
			Version: "6.1.1",
			Type:    "unified",
		},
		Timestamp: now,
	}
	keeperReport := agentshost.Report{
		Host: agentshost.HostInfo{
			ID:        "keeper-machine-id",
			MachineID: "keeper-machine-id",
			Hostname:  "keeper.local",
			Platform:  "linux",
		},
		Agent: agentshost.AgentInfo{
			ID:      "keeper-agent-id",
			Version: "6.1.1",
			Type:    "unified",
		},
		Timestamp: now,
	}

	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, initialTokens)
	t.Cleanup(func() { runtime.stop() })

	targetStatus, targetID, targetBody := postHostRemovalLifecycleReport(t, runtime, sharedRaw, targetReport)
	if targetStatus != http.StatusOK {
		t.Fatalf("target report status = %d: %s", targetStatus, targetBody)
	}
	keeperStatus, keeperID, keeperBody := postHostRemovalLifecycleReport(t, runtime, sharedRaw, keeperReport)
	if keeperStatus != http.StatusOK {
		t.Fatalf("keeper report status = %d: %s", keeperStatus, keeperBody)
	}
	if targetID == "" || keeperID == "" || targetID == keeperID {
		t.Fatalf("active IDs target=%q keeper=%q, want distinct", targetID, keeperID)
	}
	// Report acks from the live router echo the server version it was wired
	// with, so an enrolled agent can spot a server upgrade on its next report.
	var targetAck struct {
		ServerVersion string `json:"serverVersion"`
	}
	if err := json.Unmarshal([]byte(targetBody), &targetAck); err != nil {
		t.Fatalf("decode target ack: %v", err)
	}
	if targetAck.ServerVersion != "6.1.1" {
		t.Fatalf("target ack serverVersion = %q, want %q", targetAck.ServerVersion, "6.1.1")
	}

	deleteRec := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodDelete,
		"/api/agents/agent/"+targetID,
		adminRaw,
		nil,
	)
	if deleteRec.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", deleteRec.Code, deleteRec.Body.String())
	}
	if _, ok := runtime.config.ValidateAPIToken(sharedRaw); !ok {
		t.Fatal("shared token was revoked while the keeper still uses it")
	}
	if status, _, body := postHostRemovalLifecycleReport(t, runtime, sharedRaw, targetReport); status != http.StatusBadRequest {
		t.Fatalf("same-process stale target status = %d, want 400: %s", status, body)
	}
	configRec := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodGet,
		"/api/agents/agent/"+targetID+"/config",
		sharedRaw,
		nil,
	)
	if configRec.Code != http.StatusOK {
		t.Fatalf("shared-token keeper config status = %d, want 200: %s", configRec.Code, configRec.Body.String())
	}
	var configBody struct {
		AgentID string `json:"agentId"`
	}
	if err := json.NewDecoder(configRec.Body).Decode(&configBody); err != nil {
		t.Fatalf("decode shared-token keeper config after removal: %v", err)
	}
	if configBody.AgentID != keeperID {
		t.Fatalf("removed target leaked through config as %q; want active keeper %q", configBody.AgentID, keeperID)
	}

	runtime.stop()
	reloadedTokens, err := config.NewConfigPersistence(dataPath).LoadAPITokens()
	if err != nil {
		t.Fatalf("LoadAPITokens after restart: %v", err)
	}
	runtime = newHostRemovalLifecycleHTTPRuntime(t, dataPath, reloadedTokens)

	targetReport.Host.ID = targetReport.Agent.ID
	targetReport.Timestamp = now.Add(2 * time.Minute)
	if status, _, body := postHostRemovalLifecycleReport(t, runtime, sharedRaw, targetReport); status != http.StatusBadRequest {
		t.Fatalf("post-restart stale target status = %d, want 400: %s", status, body)
	}
	keeperReport.Timestamp = now.Add(2 * time.Minute)
	if status, gotID, body := postHostRemovalLifecycleReport(t, runtime, sharedRaw, keeperReport); status != http.StatusOK || gotID != keeperID {
		t.Fatalf("post-restart keeper = (%d, %q), want (200, %q): %s", status, gotID, keeperID, body)
	}

	for _, test := range []struct {
		name  string
		token string
		want  int
	}{
		{name: "revoked", token: revokedRaw, want: http.StatusUnauthorized},
		{name: "expired", token: expiredRaw, want: http.StatusUnauthorized},
		{name: "wrong scope", token: wrongRaw, want: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			probe := targetReport
			probe.Host.ID = "probe-" + test.name
			probe.Host.MachineID = "probe-" + test.name
			probe.Host.Hostname = "probe-" + test.name + ".local"
			status, _, body := postHostRemovalLifecycleReport(t, runtime, test.token, probe)
			if status != test.want {
				t.Fatalf("status = %d, want %d: %s", status, test.want, body)
			}
		})
	}

	installRec := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodPost,
		"/api/agent-install-command",
		adminRaw,
		[]byte(`{"type":"host","enableCommands":false,"name":"issue-1581-reenroll"}`),
	)
	install := decodeHostAgentInstallResponse(t, installRec)
	freshRecord, freshRecordOK := runtime.config.ValidateAPIToken(install.Token)
	if install.Token == "" ||
		install.Record == nil ||
		!freshRecordOK ||
		!freshRecord.HasScope(config.ScopeAgentReport) {
		t.Fatalf("fresh install response lacks report token: %+v", install)
	}

	freshStatus, freshID, freshBody := postHostRemovalLifecycleReport(t, runtime, install.Token, targetReport)
	if freshStatus != http.StatusOK {
		t.Fatalf("fresh-token re-enrollment status = %d: %s", freshStatus, freshBody)
	}
	if freshID != targetID {
		t.Fatalf("fresh-token re-enrollment ID = %q, want canonical %q", freshID, targetID)
	}

	targetReport.Timestamp = now.Add(3 * time.Minute)
	if status, _, body := postHostRemovalLifecycleReport(t, runtime, sharedRaw, targetReport); status != http.StatusBadRequest {
		t.Fatalf("detached shared token status = %d, want 400: %s", status, body)
	}
	if hosts := runtime.monitor.GetLiveHostsSnapshot(); len(hosts) != 2 {
		t.Fatalf("detached shared token changed active inventory: %+v", hosts)
	}

	freshConfig := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodGet,
		"/api/agents/agent/"+targetID+"/config",
		install.Token,
		nil,
	)
	if freshConfig.Code != http.StatusOK {
		t.Fatalf("fresh-token config status = %d: %s", freshConfig.Code, freshConfig.Body.String())
	}
	oldConfig := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodGet,
		"/api/agents/agent/"+targetID+"/config",
		sharedRaw,
		nil,
	)
	if oldConfig.Code != http.StatusOK {
		t.Fatalf("shared-token keeper config status = %d, want 200: %s", oldConfig.Code, oldConfig.Body.String())
	}
	var oldConfigBody struct {
		AgentID string `json:"agentId"`
	}
	if err := json.NewDecoder(oldConfig.Body).Decode(&oldConfigBody); err != nil {
		t.Fatalf("decode shared-token keeper config: %v", err)
	}
	if oldConfigBody.AgentID != keeperID {
		t.Fatalf("shared token resolved config for %q, want active keeper %q", oldConfigBody.AgentID, keeperID)
	}
}

func TestCollectorUninstallTransactionFailsClosedAndRetriesAfterRestart(t *testing.T) {
	standardScopes := []string{config.ScopeAgentReport, config.ScopeAgentConfigRead}
	for _, failure := range []struct {
		name        string
		blockedPath func(string) string
	}{
		{name: "continuity persistence", blockedPath: func(dataPath string) string {
			return filepath.Join(dataPath, "host_continuity.json")
		}},
		{name: "credential persistence", blockedPath: func(dataPath string) string {
			return filepath.Join(dataPath, "api_tokens.json")
		}},
	} {
		credentialShapes := []struct {
			name   string
			scopes []string
		}{{name: "collector", scopes: standardScopes}}
		if failure.name == "credential persistence" {
			credentialShapes = append(credentialShapes,
				struct {
					name   string
					scopes []string
				}{name: "legacy-settings-write", scopes: []string{config.ScopeAgentReport, config.ScopeSettingsWrite}},
				struct {
					name   string
					scopes []string
				}{name: "legacy-wildcard", scopes: []string{config.ScopeWildcard}},
			)
		}
		for _, credentialShape := range credentialShapes {
			t.Run(failure.name+"/"+credentialShape.name, func(t *testing.T) {
				dataPath := t.TempDir()
				rawToken := "collector-uninstall-" + strings.ReplaceAll(failure.name, " ", "-") + "-" + credentialShape.name + "-123.12345678"
				record := newTokenRecord(t, rawToken, credentialShape.scopes, nil)
				if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{record}); err != nil {
					t.Fatalf("SaveAPITokens: %v", err)
				}

				report := agentshost.Report{
					Host: agentshost.HostInfo{
						ID:        "collector-uninstall-machine",
						MachineID: "collector-uninstall-machine",
						Hostname:  "collector-uninstall.local",
						Platform:  "linux",
					},
					Agent:     agentshost.AgentInfo{ID: "collector-uninstall-agent", Version: "6.1.1", Type: "unified"},
					Timestamp: time.Now().UTC(),
				}
				runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{record})
				status, hostID, body := postHostRemovalLifecycleReport(t, runtime, rawToken, report)
				if status != http.StatusOK {
					runtime.stop()
					t.Fatalf("initial report status = %d: %s", status, body)
				}

				blocker := failure.blockedPath(dataPath)
				// Credential writes use exclusively owned, unpredictable temporary
				// files. Block their final rename while retaining the original
				// inventory for restart, rather than guessing a temporary pathname.
				retainedCredentials := ""
				if _, statErr := os.Stat(blocker); statErr == nil {
					retainedCredentials = blocker + ".fixture-retained"
					if err := os.Rename(blocker, retainedCredentials); err != nil {
						runtime.stop()
						t.Fatalf("retain original persisted state: %v", err)
					}
				}
				if err := os.Mkdir(blocker, 0o700); err != nil {
					runtime.stop()
					t.Fatalf("create persistence blocker: %v", err)
				}
				uninstallBody, err := json.Marshal(map[string]string{"agentId": hostID})
				if err != nil {
					runtime.stop()
					t.Fatal(err)
				}
				failed := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/agent/uninstall", rawToken, uninstallBody)
				if failed.Code != http.StatusInternalServerError || !strings.Contains(failed.Body.String(), "agent_uninstall_failed") {
					runtime.stop()
					t.Fatalf("persistence failure status = %d, want uninstall failure: %s", failed.Code, failed.Body.String())
				}
				if leftovers, err := filepath.Glob(filepath.Join(dataPath, ".api_tokens.json.*.tmp")); err != nil || len(leftovers) != 0 {
					runtime.stop()
					t.Fatalf("failed publication left temporary credentials: %v (glob error: %v)", leftovers, err)
				}
				if hosts := runtime.monitor.GetLiveHostsSnapshot(); len(hosts) != 1 || hosts[0].ID != hostID {
					runtime.stop()
					t.Fatalf("failed uninstall changed live host state: %+v", hosts)
				}
				if _, ok := runtime.config.ValidateAPIToken(rawToken); !ok {
					runtime.stop()
					t.Fatal("failed uninstall revoked the retry credential")
				}

				if err := os.Remove(blocker); err != nil {
					runtime.stop()
					t.Fatalf("remove persistence blocker: %v", err)
				}
				if retainedCredentials != "" {
					if err := os.Rename(retainedCredentials, blocker); err != nil {
						runtime.stop()
						t.Fatalf("restore original credential inventory: %v", err)
					}
				}
				runtime.stop()
				reloaded, err := config.NewConfigPersistence(dataPath).LoadAPITokens()
				if err != nil {
					t.Fatalf("LoadAPITokens after failed transaction: %v", err)
				}
				if len(reloaded) != 1 || reloaded[0].ID != record.ID {
					t.Fatalf("failed uninstall did not retain durable retry credential: %+v", reloaded)
				}
				runtime = newHostRemovalLifecycleHTTPRuntime(t, dataPath, reloaded)
				t.Cleanup(runtime.stop)

				retry := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/agent/uninstall", rawToken, uninstallBody)
				if retry.Code != http.StatusOK {
					t.Fatalf("retry status = %d: %s", retry.Code, retry.Body.String())
				}
				if hosts := runtime.monitor.GetLiveHostsSnapshot(); len(hosts) != 0 {
					t.Fatalf("successful retry retained host: %+v", hosts)
				}
				if _, ok := runtime.config.ValidateAPIToken(rawToken); ok {
					t.Fatal("successful retry retained collector credential")
				}
				persisted, err := config.NewConfigPersistence(dataPath).LoadAPITokens()
				if err != nil {
					t.Fatalf("LoadAPITokens after successful retry: %v", err)
				}
				if tokenRecordByID(persisted, record.ID) != nil {
					t.Fatalf("revoked collector credential survived restart state: %+v", persisted)
				}

				runtime.stop()
				runtime = newHostRemovalLifecycleHTTPRuntime(t, dataPath, persisted)
				if hosts := runtime.monitor.GetLiveHostsSnapshot(); len(hosts) != 0 {
					t.Fatalf("restart resurrected removed collector: %+v", hosts)
				}
				report.Timestamp = report.Timestamp.Add(time.Minute)
				if status, _, body := postHostRemovalLifecycleReport(t, runtime, rawToken, report); status != http.StatusUnauthorized {
					t.Fatalf("restart accepted revoked collector credential: status=%d body=%s", status, body)
				}
			})
		}
	}
}

func TestCollectorUninstallPreservesCredentialStillUsedByAnotherHost(t *testing.T) {
	dataPath := t.TempDir()
	const rawToken = "collector-uninstall-shared-token-123.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeAgentReport, config.ScopeAgentConfigRead}, nil)
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{record}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{record})
	t.Cleanup(runtime.stop)

	report := func(machineID, hostname string) agentshost.Report {
		return agentshost.Report{
			Host:      agentshost.HostInfo{ID: machineID, MachineID: machineID, Hostname: hostname, Platform: "linux"},
			Agent:     agentshost.AgentInfo{ID: machineID + "-agent", Version: "6.1.1", Type: "unified"},
			Timestamp: time.Now().UTC(),
		}
	}
	status, targetID, body := postHostRemovalLifecycleReport(t, runtime, rawToken, report("shared-target", "shared-target.local"))
	if status != http.StatusOK {
		t.Fatalf("target report status = %d: %s", status, body)
	}
	status, keeperID, body := postHostRemovalLifecycleReport(t, runtime, rawToken, report("shared-keeper", "shared-keeper.local"))
	if status != http.StatusOK {
		t.Fatalf("keeper report status = %d: %s", status, body)
	}
	uninstallBody, err := json.Marshal(map[string]string{"agentId": targetID})
	if err != nil {
		t.Fatal(err)
	}
	rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/agent/uninstall", rawToken, uninstallBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("shared credential uninstall status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	hosts := runtime.monitor.GetLiveHostsSnapshot()
	if len(hosts) != 1 || hosts[0].ID != keeperID {
		t.Fatalf("shared credential uninstall did not retain only the sibling host: %+v", hosts)
	}
	if _, ok := runtime.config.ValidateAPIToken(rawToken); !ok {
		t.Fatal("shared credential uninstall revoked the keeper credential")
	}
	if targetID == keeperID {
		t.Fatalf("test setup did not create distinct hosts: %q", targetID)
	}
	status, _, body = postHostRemovalLifecycleReport(t, runtime, rawToken, report("shared-target", "shared-target.local"))
	if status != http.StatusBadRequest {
		t.Fatalf("removed host resumed reporting with shared credential: status=%d body=%s", status, body)
	}
	status, reportedKeeperID, body := postHostRemovalLifecycleReport(t, runtime, rawToken, report("shared-keeper", "shared-keeper.local"))
	if status != http.StatusOK || reportedKeeperID != keeperID {
		t.Fatalf("sibling host report failed after shared credential uninstall: status=%d id=%q body=%s", status, reportedKeeperID, body)
	}
}

func TestHostAgentFreshInstallTokenReplacesStaleDisabledCommandPolicyOnce(t *testing.T) {
	dataPath := t.TempDir()
	const adminRaw = "issue-1728-admin-token-123.12345678"
	admin := newTokenRecord(t, adminRaw, []string{config.ScopeWildcard}, nil)
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{admin}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{admin})
	t.Cleanup(runtime.stop)

	const hostID = "machine-stale-command-policy"
	disabled := false
	if err := runtime.monitor.UpdateHostAgentConfig(hostID, &disabled); err != nil {
		t.Fatalf("seed stale command policy: %v", err)
	}

	installRec := serveHostRemovalLifecycleRequest(
		t,
		runtime,
		http.MethodPost,
		"/api/agent-install-command",
		adminRaw,
		[]byte(`{"type":"host","enableCommands":true,"name":"issue-1728-reinstall"}`),
	)
	install := decodeHostAgentInstallResponse(t, installRec)
	if install.Token == "" || install.Record == nil {
		t.Fatalf("commands-enabled reinstall omitted token record: %+v", install)
	}

	report := agentshost.Report{
		Agent: agentshost.AgentInfo{
			ID:              "agent-stale-command-policy",
			Version:         "6.3.1",
			Type:            "unified",
			CommandsEnabled: true,
		},
		Host: agentshost.HostInfo{
			ID:        hostID,
			MachineID: hostID,
			Hostname:  "alpine-docker",
			Platform:  "linux",
		},
		Timestamp: time.Now().UTC(),
	}

	status, gotID, body := postHostRemovalLifecycleReport(t, runtime, install.Token, report)
	if status != http.StatusOK || gotID != hostID {
		t.Fatalf("fresh reinstall report = (%d, %q), want (200, %q): %s", status, gotID, hostID, body)
	}
	if !strings.Contains(body, `"commandsEnabled":true`) {
		t.Fatalf("fresh reinstall acknowledgement retained stale disabled policy: %s", body)
	}
	if desired := runtime.monitor.GetHostAgentConfig(hostID).CommandsEnabled; desired == nil || !*desired {
		t.Fatalf("stored desired command policy = %#v, want true", desired)
	}

	record, ok := runtime.config.ValidateAPIToken(install.Token)
	if !ok || record.Metadata[agenttokens.CommandPolicyAppliedAgentIDMetadataKey] != hostID {
		t.Fatalf("install-token applied marker = %#v, want agent %q", record, hostID)
	}
	persistedTokens, err := config.NewConfigPersistence(dataPath).LoadAPITokens()
	if err != nil {
		t.Fatalf("reload install token marker: %v", err)
	}
	persistedRecord := tokenRecordByID(persistedTokens, record.ID)
	if persistedRecord == nil || persistedRecord.Metadata[agenttokens.CommandPolicyAppliedAgentIDMetadataKey] != hostID {
		t.Fatalf("persisted install token marker = %#v, want agent %q", persistedRecord, hostID)
	}

	// The install intent is one-shot. A later explicit server-side disable
	// remains authoritative instead of being undone on every report.
	if err := runtime.monitor.UpdateHostAgentConfig(hostID, &disabled); err != nil {
		t.Fatalf("disable command policy after install convergence: %v", err)
	}
	report.Timestamp = report.Timestamp.Add(time.Minute)
	status, _, body = postHostRemovalLifecycleReport(t, runtime, install.Token, report)
	if status != http.StatusOK || !strings.Contains(body, `"commandsEnabled":false`) {
		t.Fatalf("consumed install intent overrode later disabled policy: status=%d body=%s", status, body)
	}
}

// An agent started with a configured --agent-id presents that ID while Pulse
// resolves its reports to the machine's host ID, acknowledges that ID, and the
// agent persists it. Its command channel used to bind the install token to the
// configured ID on first registration, so the config gate (which judges the
// resolved ID) turned the operator's commands-enabled install off on the next
// report, and a restart under the persisted ID was refused for good. The
// acknowledgement now names the resolved ID as the command identity, the
// agent's channel binds it, and every later report, restart and gate decision
// agrees on it.
func TestHostAgentCommandChannelBindsTheIdentityPulseAcknowledges(t *testing.T) {
	dataPath := t.TempDir()
	const adminRaw = "command-identity-admin-token-123.12345678"
	admin := newTokenRecord(t, adminRaw, []string{config.ScopeWildcard}, nil)
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{admin}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{admin})
	t.Cleanup(runtime.stop)

	installRec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agent-install-command", adminRaw,
		[]byte(`{"type":"host","enableCommands":true,"name":"configured-agent-id-install"}`))
	install := decodeHostAgentInstallResponse(t, installRec)
	if install.Token == "" || install.Record == nil {
		t.Fatalf("commands-enabled install omitted token record: %+v", install)
	}

	const (
		presentedID = "configured-agent-id"
		machineID   = "machine-configured-agent-id"
		hostname    = "configured-host"
	)
	report := agentshost.Report{
		Agent:     agentshost.AgentInfo{ID: presentedID, Version: "6.5.0", Type: "unified", CommandsEnabled: true},
		Host:      agentshost.HostInfo{ID: machineID, MachineID: machineID, Hostname: hostname, Platform: "linux"},
		Timestamp: time.Now().UTC(),
	}
	ack := func() map[string]any {
		t.Helper()
		body, err := json.Marshal(report)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/agent/report", install.Token, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("report status = %d: %s", rec.Code, rec.Body.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("decode ack: %v", err)
		}
		report.Timestamp = report.Timestamp.Add(time.Minute)
		return decoded
	}

	first := ack()
	resolved, _ := first["agentId"].(string)
	if resolved != machineID {
		t.Fatalf("ack agentId = %q, want the resolved host ID %q", resolved, machineID)
	}
	if got, _ := first["commandAgentId"].(string); got != resolved {
		t.Fatalf("ack commandAgentId = %v, want the resolved %q", first["commandAgentId"], resolved)
	}

	// The agent registers its command channel under the named identity, then
	// restarts under the identity it persisted from the acknowledgement.
	if _, ok := runtime.router.admitAgentExecToken(install.Token, resolved, hostname); !ok {
		t.Fatal("first command registration under the named identity was refused")
	}
	if _, ok := runtime.router.admitAgentExecToken(install.Token, resolved, hostname); !ok {
		t.Fatal("restart registration under the acknowledged identity was refused")
	}

	// The agent still presents its configured ID in reports. The gate keeps
	// the operator's commands-enabled install on, and Pulse keeps naming the
	// bound identity.
	later := ack()
	if got, _ := later["commandAgentId"].(string); got != resolved {
		t.Fatalf("later ack commandAgentId = %v, want %q", later["commandAgentId"], resolved)
	}
	if cfg, _ := later["config"].(map[string]any); cfg == nil || cfg["commandsEnabled"] != true {
		t.Fatalf("later ack config = %v, want commands kept enabled", later["config"])
	}
	if _, ok := runtime.router.admitAgentExecToken(install.Token, presentedID, hostname); ok {
		t.Fatal("the install token admitted the presented identity as a second command identity")
	}
}

// An install token is minted before Pulse knows its host, so its command
// channel binds the first agent ID it presents. Admission judged only that
// token's own record, so an unused token could present the ID of a host
// enrolled under another token: it was bound to that ID for good, replaced
// the host's command session by registering under the host's name, and then
// received the host's approved actions and had invented results recorded for
// it. First use now binds only an identity no other token holds, and a refused
// token stays free for the machine it was minted for.
func TestUnusedInstallTokenCannotBindAnotherTokensCommandIdentity(t *testing.T) {
	dataPath := t.TempDir()
	const adminRaw = "command-identity-owner-admin-token.12345678"
	admin := newTokenRecord(t, adminRaw, []string{config.ScopeWildcard}, nil)
	if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{admin}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{admin})
	t.Cleanup(runtime.stop)

	mint := func(name string) AgentInstallCommandResponse {
		t.Helper()
		rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agent-install-command", adminRaw,
			[]byte(`{"type":"host","enableCommands":true,"name":"`+name+`"}`))
		install := decodeHostAgentInstallResponse(t, rec)
		if install.Token == "" || install.Record == nil {
			t.Fatalf("commands-enabled install %q omitted token record: %+v", name, install)
		}
		return install
	}
	// enroll is an agent's first contact: a report, then a command registration
	// under the identity the acknowledgement names.
	enroll := func(install AgentInstallCommandResponse, machineID, hostname string) (string, bool) {
		t.Helper()
		status, resolved, body := postHostRemovalLifecycleReport(t, runtime, install.Token, agentshost.Report{
			Agent:     agentshost.AgentInfo{ID: machineID, Version: "6.5.0", Type: "unified", IntervalSeconds: 30, CommandsEnabled: true},
			Host:      agentshost.HostInfo{ID: machineID, MachineID: machineID, Hostname: hostname, Platform: "linux"},
			Timestamp: time.Now().UTC(),
		})
		if status != http.StatusOK {
			t.Fatalf("report for %s = %d: %s", hostname, status, body)
		}
		_, ok := runtime.router.admitAgentExecToken(install.Token, resolved, hostname)
		return resolved, ok
	}
	boundAgentID := func(install AgentInstallCommandResponse) string {
		t.Helper()
		config.Mu.Lock()
		defer config.Mu.Unlock()
		record := tokenRecordByID(runtime.config.APITokens, install.Record.ID)
		if record == nil {
			t.Fatalf("install token %s is gone", install.Record.ID)
		}
		return record.Metadata["bound_agent_id"]
	}

	const (
		nasMachineID = "machine-command-identity-nas01"
		nasHostname  = "nas01"
	)
	nas := mint("nas01")
	nasID, ok := enroll(nas, nasMachineID, nasHostname)
	if !ok || nasID != nasMachineID {
		t.Fatalf("nas01 enrollment = (%q, %v), want its own identity admitted", nasID, ok)
	}

	// Whatever hostname it claims, another token does not get nas01's identity.
	spare := mint("spare")
	for _, hostname := range []string{"attacker-box", nasHostname} {
		if _, ok := runtime.router.admitAgentExecToken(spare.Token, nasID, hostname); ok {
			t.Fatalf("an unused install token bound nas01's identity as %q", hostname)
		}
	}
	// Live state loses agent-reported hosts across a restart until the next
	// report lands. The token nas01 bound still says whose identity this is.
	if _, ok := (&Router{config: runtime.config}).admitAgentExecToken(spare.Token, nasID, nasHostname); ok {
		t.Fatal("an unused install token bound nas01's identity while the monitor held no host for it")
	}
	if got := boundAgentID(spare); got != "" {
		t.Fatalf("a refused registration left the token bound to %q", got)
	}
	if _, ok := runtime.router.admitAgentExecToken(nas.Token, nasID, nasHostname); !ok {
		t.Fatal("nas01's own token lost its command identity")
	}

	// The refused token still enrolls the machine it was minted for.
	spareID, ok := enroll(spare, "machine-command-identity-spare", "spare01")
	if !ok || spareID == nasID || boundAgentID(spare) != spareID {
		t.Fatalf("spare enrollment = (%q, %v), bound %q, want its own identity", spareID, ok, boundAgentID(spare))
	}

	// While nas01 holds a live command session, even a fresh install token that
	// posts a host report claiming nas01's machine ID and hostname must not
	// bind or replace its command identity.
	wsServer := httptest.NewServer(http.HandlerFunc(runtime.router.agentExecServer.HandleWebSocket))
	t.Cleanup(wsServer.Close)
	wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http")
	nasConn, _, err := websocket.DefaultDialer.Dial(wsURL, wsHeadersForHTTP(t, wsServer.URL))
	require.NoError(t, err)
	regMsg, err := agentexec.NewMessage(agentexec.MsgTypeAgentRegister, "", agentexec.AgentRegisterPayload{
		AgentID:  nasID,
		Hostname: nasHostname,
		Token:    nas.Token,
	})
	require.NoError(t, err)
	require.NoError(t, nasConn.WriteJSON(regMsg))
	var ackMsg agentexec.Message
	require.NoError(t, nasConn.ReadJSON(&ackMsg))
	var ackPayload agentexec.RegisteredPayload
	require.NoError(t, json.Unmarshal(ackMsg.Payload, &ackPayload))
	require.True(t, ackPayload.Success, "nas01 websocket register failed: %s", ackPayload.Message)

	reinstall := mint("nas01-reinstall")
	reinstalledID, ok := enroll(reinstall, nasMachineID, nasHostname)
	if reinstalledID != nasID {
		t.Fatalf("reinstall resolved to %q, want the host's identity %q", reinstalledID, nasID)
	}
	if ok || boundAgentID(reinstall) != "" {
		t.Fatal("a fresh token bound nas01's command identity while nas01's live command session was still connected")
	}

	// Once nas01's live command session disconnects (genuine reinstall), the
	// fresh token is admitted immediately without waiting for an idle window.
	require.NoError(t, nasConn.Close())
	require.Eventually(t, func() bool {
		_, connected := runtime.router.agentExecServer.ConnectedAgentTokenIDForOrganization("default", nasID)
		return !connected
	}, 2*time.Second, 20*time.Millisecond)
	if _, ok := runtime.router.admitAgentExecToken(reinstall.Token, nasID, nasHostname); !ok {
		t.Fatal("a reinstalled agent was refused the identity the report path handed to its token after the old session closed")
	}

	// That first bind leaves nas01's superseded token bound to the same ID,
	// and conflicting durable ownership is refused even for the live holder,
	// so the reinstall's next registration is refused while the superseded
	// token stays unexpired (#1891). Reinstalling again only mints another
	// token. The refusal must name the token still bound, without credential
	// material, and revoking that token must be enough to recover.
	if got := boundAgentID(reinstall); got != nasID {
		t.Fatalf("reinstall token bound %q after admission, want %q", got, nasID)
	}
	logs := captureTestLogs(t)
	if _, ok := runtime.router.admitAgentExecToken(reinstall.Token, nasID, nasHostname); ok {
		t.Fatal("a registration was admitted while two unexpired tokens are bound to the same agent identity")
	}
	refusal := logs.String()
	if !strings.Contains(refusal, nas.Record.ID) || !strings.Contains(refusal, "revoke the superseded token") {
		t.Fatalf("refusal does not name the superseded token %s or the recourse:\n%s", nas.Record.ID, refusal)
	}
	if strings.Contains(refusal, nas.Token) || strings.Contains(refusal, reinstall.Token) {
		t.Fatal("refusal log carries raw token material")
	}

	if rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodDelete, "/api/security/tokens/"+nas.Record.ID, adminRaw, nil); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("revoke superseded token = %d: %s", rec.Code, rec.Body.String())
	}
	if _, ok := runtime.router.admitAgentExecToken(reinstall.Token, nasID, nasHostname); !ok {
		t.Fatal("the reinstall token was still refused after the superseded token was revoked")
	}
	reinstallConn, _, err := websocket.DefaultDialer.Dial(wsURL, wsHeadersForHTTP(t, wsServer.URL))
	require.NoError(t, err)
	t.Cleanup(func() { _ = reinstallConn.Close() })
	reinstallReg, err := agentexec.NewMessage(agentexec.MsgTypeAgentRegister, "", agentexec.AgentRegisterPayload{
		AgentID:  nasID,
		Hostname: nasHostname,
		Token:    reinstall.Token,
	})
	require.NoError(t, err)
	require.NoError(t, reinstallConn.WriteJSON(reinstallReg))
	var reinstallAck agentexec.Message
	require.NoError(t, reinstallConn.ReadJSON(&reinstallAck))
	var reinstallAckPayload agentexec.RegisteredPayload
	require.NoError(t, json.Unmarshal(reinstallAck.Payload, &reinstallAckPayload))
	require.True(t, reinstallAckPayload.Success, "reinstalled agent's command channel was refused after the superseded token was revoked: %s", reinstallAckPayload.Message)
}

// A monitoring-only install token never binds a command channel, so it keeps
// looking like a fresh install command. Once it has enrolled its own host it
// must not inherit a stopped host's identity by reporting that host's machine
// ID and hostname, nor be handed the remote config stored under it. That has to
// hold after the token's own host record is gone too: a Kubernetes report
// keeps the credential valid through the host's uninstall.
func TestHostInstallTokenInUseElsewhereCannotClaimStoppedHostIdentity(t *testing.T) {
	for _, test := range []struct {
		name          string
		removeOwnHost bool
	}{
		{name: "own host still reports"},
		{name: "own host uninstalled", removeOwnHost: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataPath := t.TempDir()
			const adminRaw = "install-handoff-admin-token-123.12345678"
			admin := newTokenRecord(t, adminRaw, []string{config.ScopeWildcard}, nil)
			if err := config.NewConfigPersistence(dataPath).SaveAPITokens([]config.APITokenRecord{admin}); err != nil {
				t.Fatalf("SaveAPITokens: %v", err)
			}
			runtime := newHostRemovalLifecycleHTTPRuntime(t, dataPath, []config.APITokenRecord{admin})
			t.Cleanup(runtime.stop)

			mint := func(name string) AgentInstallCommandResponse {
				t.Helper()
				rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agent-install-command", adminRaw,
					[]byte(`{"type":"host","enableCommands":false,"name":"`+name+`"}`))
				install := decodeHostAgentInstallResponse(t, rec)
				if install.Token == "" || install.Record == nil {
					t.Fatalf("monitoring-only install omitted token record: %+v", install)
				}
				return install
			}
			report := func(machineID, hostname string) agentshost.Report {
				return agentshost.Report{
					Agent:     agentshost.AgentInfo{ID: machineID, Version: "6.5.0", Type: "unified", IntervalSeconds: 30},
					Host:      agentshost.HostInfo{ID: machineID, MachineID: machineID, Hostname: hostname, Platform: "linux"},
					Timestamp: time.Now().UTC(),
				}
			}

			const (
				stoppedMachineID = "machine-stopped-db01"
				stoppedHostname  = "db01"
				labMachineID     = "machine-lab"
			)
			stoppedInstall := mint("db01-install")
			status, stoppedID, body := postHostRemovalLifecycleReport(t, runtime, stoppedInstall.Token, report(stoppedMachineID, stoppedHostname))
			if status != http.StatusOK || stoppedID != stoppedMachineID {
				t.Fatalf("db01 report = (%d, %q), want (200, %q): %s", status, stoppedID, stoppedMachineID, body)
			}

			labInstall := mint("lab-install")
			status, labID, body := postHostRemovalLifecycleReport(t, runtime, labInstall.Token, report(labMachineID, "lab"))
			if status != http.StatusOK || labID != labMachineID {
				t.Fatalf("lab report = (%d, %q), want (200, %q): %s", status, labID, labMachineID, body)
			}
			if test.removeOwnHost {
				rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/kubernetes/report", labInstall.Token,
					[]byte(`{"agent":{"id":"lab-kubernetes","version":"6.5.0","type":"unified","intervalSeconds":30},"cluster":{"id":"lab-cluster","name":"lab-cluster"}}`))
				if rec.Code != http.StatusOK {
					t.Fatalf("lab kubernetes report status = %d: %s", rec.Code, rec.Body.String())
				}
				rec = serveHostRemovalLifecycleRequest(t, runtime, http.MethodPost, "/api/agents/agent/uninstall", labInstall.Token,
					[]byte(`{"agentId":"`+labID+`"}`))
				if rec.Code != http.StatusOK {
					t.Fatalf("lab uninstall status = %d: %s", rec.Code, rec.Body.String())
				}
				if _, ok := runtime.config.ValidateAPIToken(labInstall.Token); !ok {
					t.Fatal("test setup revoked the lab credential its Kubernetes report still uses")
				}
			}

			status, claimedID, body := postHostRemovalLifecycleReport(t, runtime, labInstall.Token, report(stoppedMachineID, stoppedHostname))
			if status != http.StatusOK {
				t.Fatalf("claiming report status = %d: %s", status, body)
			}
			if claimedID == stoppedID {
				t.Fatalf("install token in use on %q was filed as the stopped host %q", labID, stoppedID)
			}
			stoppedTokenID := ""
			for _, host := range runtime.monitor.GetLiveHostsSnapshot() {
				if host.ID == stoppedID {
					stoppedTokenID = host.TokenID
				}
			}
			if stoppedTokenID != stoppedInstall.Record.ID {
				t.Fatalf("stopped host after the claim is held by token %q, want it kept under its own token %q", stoppedTokenID, stoppedInstall.Record.ID)
			}

			rec := serveHostRemovalLifecycleRequest(t, runtime, http.MethodGet, "/api/agents/agent/"+stoppedID+"/config", labInstall.Token, nil)
			var fetched struct {
				AgentID string `json:"agentId"`
			}
			if rec.Code == http.StatusOK {
				if err := json.Unmarshal(rec.Body.Bytes(), &fetched); err != nil {
					t.Fatalf("decode config response: %v", err)
				}
			}
			if fetched.AgentID == stoppedID {
				t.Fatalf("install token in use on %q was served the stopped host's remote config: %s", labID, rec.Body.String())
			}
		})
	}
}

func tokenRecordByID(records []config.APITokenRecord, tokenID string) *config.APITokenRecord {
	for index := range records {
		if records[index].ID == tokenID {
			return &records[index]
		}
	}
	return nil
}

// TestHostAgentRenameKeepsCommandGateAlignedWithChannelAdmission covers the
// host-rename leg of the agent lifecycle: a host that renames itself (or
// starts reporting a fully-qualified hostname) after its exec token was bound
// must keep its command channel. v6.1.2 rejected the drifted hostname at
// channel admission while the config gate kept telling the agent commands
// were enabled, so renamed hosts were stranded on "Remote control blocked"
// until the agent was reinstalled.
func TestHostAgentRenameKeepsCommandGateAlignedWithChannelAdmission(t *testing.T) {
	const rawToken = "rename-lifecycle-token-123.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeAgentExec}, map[string]string{
		"bound_agent_id":           "agent-1",
		"bound_hostname":           "docker01",
		agentExecBindingVersionKey: agentExecBindingVersion,
	})
	cfg := newTestConfigWithTokens(t, record)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	tokenRecord := &cfg.APITokens[0]

	// The same machine starts reporting its fully-qualified name.
	if !commandConfigAllowedForToken(tokenRecord, models.Host{ID: "agent-1", Hostname: "docker01.lan"}) {
		t.Fatal("config gate rejected the fully-qualified variant of the bound hostname")
	}
	if _, ok := router.admitAgentExecToken(rawToken, "agent-1", "docker01.lan"); !ok {
		t.Fatal("channel admission rejected the fully-qualified variant of the bound hostname")
	}

	// The host is renamed outright; the immutable agent ID still matches.
	if !commandConfigAllowedForToken(tokenRecord, models.Host{ID: "agent-1", Hostname: "web01"}) {
		t.Fatal("config gate rejected a renamed host with a matching immutable agent ID")
	}
	if _, ok := router.admitAgentExecToken(rawToken, "agent-1", "web01"); !ok {
		t.Fatal("channel admission rejected a renamed host with a matching immutable agent ID")
	}
	if got := tokenRecord.Metadata["bound_hostname"]; got != "web01" {
		t.Fatalf("admission did not re-bind the drifted hostname: bound_hostname = %q", got)
	}

	// A different machine presenting the original hostname stays rejected.
	if commandConfigAllowedForToken(tokenRecord, models.Host{ID: "agent-2", Hostname: "web01"}) {
		t.Fatal("config gate admitted a different agent ID on a matching hostname")
	}
	if _, ok := router.admitAgentExecToken(rawToken, "agent-2", "web01"); ok {
		t.Fatal("channel admission admitted a different agent ID on a matching hostname")
	}
}

// Agents poll their config every minute. Only deliveries that tell an auditor
// something new are recorded, while every failed fetch still is.
func TestAgentConfigFetchAuditsNewDeliveriesAndEveryFailure(t *testing.T) {
	capture := &auditCaptureLogger{}
	prevLogger := audit.GetLogger()
	prevManager := GetTenantAuditManager()
	audit.SetLogger(capture)
	SetTenantAuditManager(nil)
	t.Cleanup(func() {
		audit.SetLogger(prevLogger)
		SetTenantAuditManager(prevManager)
	})

	cfg := &config.Config{DataPath: t.TempDir()}
	handler, monitor := newUnifiedAgentHandlers(t, cfg)
	hostID := seedUnifiedAgentHost(t, monitor)
	monitorState(t, monitor).UpsertHost(models.Host{ID: hostID, Hostname: "node-1", TokenID: "runtime-token"})
	fetch := func(scopes ...string) int {
		t.Helper()
		tok := config.APITokenRecord{ID: "runtime-token", Hash: internalauth.HashAPIToken("runtime-token-audit-secret"), OrgIDs: []string{"default"}, Scopes: scopes}
		config.Mu.Lock()
		cfg.APITokens = []config.APITokenRecord{tok}
		config.Mu.Unlock()
		req := httptest.NewRequest(http.MethodGet, "/api/agents/agent/"+hostID+"/config", nil)
		attachAPITokenRecord(req, &tok)
		rec := httptest.NewRecorder()
		handler.HandleConfig(rec, req)
		return rec.Code
	}

	for i := 0; i < 3; i++ {
		if code := fetch(config.ScopeAgentConfigRead, config.ScopeAgentReport); code != http.StatusOK {
			t.Fatalf("config fetch %d status = %d, want 200", i, code)
		}
	}
	commandsEnabled := true
	if err := monitor.UpdateHostAgentConfig(hostID, &commandsEnabled); err != nil {
		t.Fatalf("UpdateHostAgentConfig: %v", err)
	}
	for i := 0; i < 2; i++ {
		if code := fetch(config.ScopeAgentConfigRead, config.ScopeAgentReport); code != http.StatusOK {
			t.Fatalf("config fetch after change %d status = %d, want 200", i, code)
		}
	}
	for i := 0; i < 2; i++ {
		if code := fetch(config.ScopeMonitoringRead); code == http.StatusOK {
			t.Fatalf("config fetch with only %s succeeded", config.ScopeMonitoringRead)
		}
	}

	capture.mu.Lock()
	events := append([]audit.Event(nil), capture.events...)
	capture.mu.Unlock()
	var successes []string
	failures := 0
	for _, event := range events {
		if event.EventType != "agent_config_fetch" {
			continue
		}
		if event.Success {
			successes = append(successes, event.Details)
		} else {
			failures++
		}
	}
	if len(successes) != 2 ||
		!strings.Contains(successes[0], "reason=first_since_start") ||
		!strings.Contains(successes[1], "reason=config_changed") {
		t.Fatalf("successful fetch audit events = %q, want the first delivery and the config change", successes)
	}
	if failures != 2 {
		t.Fatalf("failed fetch audit events = %d, want every failure", failures)
	}
}

const hostedClientOrgID = "t-CLIENT0001"

type hostedClientWorkspace struct {
	cfg    *config.Config
	mtm    *monitoring.MultiTenantMonitor
	router *Router
}

// newHostedClientWorkspace builds a hosted runtime whose client workspace is
// the tenant organization hostedClientOrgID, the shape of every provider MSP
// client runtime.
func newHostedClientWorkspace(t *testing.T) *hostedClientWorkspace {
	t.Helper()
	t.Cleanup(func() { SetMultiTenantEnabled(false) })
	SetMultiTenantEnabled(true)
	t.Setenv("PULSE_DEV", "true")
	t.Setenv("PULSE_HOSTED_MODE", "true")
	setMockModeForTest(t, false)

	dataDir := t.TempDir()
	cfg := &config.Config{
		DataPath:   dataDir,
		ConfigPath: dataDir,
		// seedHostedAIBillingState signs its lease for this instance host.
		PublicURL: "https://t-hostedai.cloud.pulserelay.pro",
	}
	multiTenant := config.NewMultiTenantPersistence(dataDir)
	_, err := multiTenant.GetPersistence(hostedClientOrgID)
	require.NoError(t, err)
	seedHostedAIBillingState(t, multiTenant, hostedClientOrgID)
	mtm := monitoring.NewMultiTenantMonitor(cfg, multiTenant, nil)
	t.Cleanup(mtm.Stop)
	_, err = mtm.GetMonitor(hostedClientOrgID)
	require.NoError(t, err)

	return &hostedClientWorkspace{cfg: cfg, mtm: mtm, router: newTestRouter(t, cfg, nil, mtm, nil, nil, "1.0.0")}
}

// mintFromSettings generates an install token the way the client workspace's
// Settings > Infrastructure page does: in the client organization.
func (w *hostedClientWorkspace) mintFromSettings(t *testing.T, body string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/agent-install-command", strings.NewReader(body))
	req.Host = "t-hostedai.cloud.pulserelay.pro"
	req = req.WithContext(context.WithValue(req.Context(), apicontext.OrgIDContextKey, hostedClientOrgID))
	rec := httptest.NewRecorder()
	w.router.configHandlers.HandleAgentInstallCommand(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var minted AgentInstallCommandResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &minted))
	require.NotEmpty(t, minted.Token, "client workspace returned no install token")
	return minted.Token
}

// report posts a host report the way an installed agent does: with its token
// and without naming an organization.
func (w *hostedClientWorkspace) report(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(agentshost.Report{
		Agent: agentshost.AgentInfo{ID: "agent-client-host", Version: "1.0.0", Type: "unified"},
		Host: agentshost.HostInfo{
			ID:        "machine-client-host",
			MachineID: "machine-client-host",
			Hostname:  "client-host",
			Platform:  "linux",
		},
		Timestamp: time.Now().UTC(),
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/agents/agent/report", bytes.NewReader(body))
	req.Header.Set("X-API-Token", token)
	rec := httptest.NewRecorder()
	w.router.Handler().ServeHTTP(rec, req)
	return rec
}

func (w *hostedClientWorkspace) clientMonitor(t *testing.T) *monitoring.Monitor {
	t.Helper()
	monitor, ok := w.mtm.PeekMonitor(hostedClientOrgID)
	require.True(t, ok)
	return monitor
}

// On v6.5.0-v6.6.0 a Settings install token landed only in the client
// organization's config copy, which agent authentication never reads, so
// every report was rejected with 401 and the client never received data.
func TestHostedClientWorkspaceInstallTokenAuthenticatesAgentReports(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "host agent", body: `{"type":"host","name":"client-host"}`},
		{name: "proxmox agent", body: `{"type":"pve"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newHostedClientWorkspace(t)
			token := w.mintFromSettings(t, tc.body)

			rec := w.report(t, token)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			record, ok := w.cfg.ValidateAPIToken(token)
			require.True(t, ok, "install token is missing from the instance inventory agents authenticate against")
			require.Equal(t, hostedClientOrgID, record.OrgID, "install token must be bound to the client organization")
			require.Empty(t, w.clientMonitor(t).GetConfig().APITokens, "the instance record must be the only copy")

			// The client's Connections view judges the agent's credential
			// from the same inventory.
			monitor := w.clientMonitor(t)
			inputs := buildAggregatorInputsWithRuntimeSources(context.Background(), monitor.GetConfig(), nil, monitor, aggregatorRuntimeSources{orgID: hostedClientOrgID})
			require.True(t, inputs.agentTokenInventoryKnown)
			visible := false
			for _, candidate := range inputs.apiTokens {
				visible = visible || candidate.ID == record.ID
			}
			require.True(t, visible, "Connections cannot see the client agent's credential")

			require.Len(t, w.clientMonitor(t).GetLiveHostsSnapshot(), 1, "agent report must land in the client organization")
			if defaultMonitor, ok := w.mtm.PeekMonitor("default"); ok {
				require.Empty(t, defaultMonitor.GetLiveHostsSnapshot(), "agent report leaked into the default organization")
			}
		})
	}
}

// The client runtime can reload between minting and the agent's first
// report. The token must not depend on in-memory state of the old runtime,
// and the install-time command policy must still be applied.
func TestHostedClientWorkspaceInstallTokenSurvivesTenantReload(t *testing.T) {
	w := newHostedClientWorkspace(t)
	token := w.mintFromSettings(t, `{"type":"host","name":"client-host","enableCommands":true}`)

	_, err := w.mtm.ReloadTenant(hostedClientOrgID)
	require.NoError(t, err)

	rec := w.report(t, token)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, w.clientMonitor(t).GetLiveHostsSnapshot(), 1)

	config.Mu.RLock()
	record, _, found := monitoring.FindAPITokenLocked(w.clientMonitor(t).APITokenInventories(), w.cfg.APITokens[0].ID)
	applied := ""
	if found {
		applied = record.Metadata[agenttokens.CommandPolicyAppliedAgentIDMetadataKey]
	}
	config.Mu.RUnlock()
	require.True(t, found, "reloaded client runtime cannot see its agent token")
	require.NotEmpty(t, applied, "install-time command policy was not applied after a reload")
}

// Removing the client's last agent revokes its credential. The credential
// lives in the instance inventory, so that is where revocation must land.
func TestHostedClientWorkspaceAgentRemovalRevokesInstanceToken(t *testing.T) {
	w := newHostedClientWorkspace(t)
	token := w.mintFromSettings(t, `{"type":"host","name":"client-host"}`)
	require.Equal(t, http.StatusOK, w.report(t, token).Code)

	hosts := w.clientMonitor(t).GetLiveHostsSnapshot()
	require.Len(t, hosts, 1)
	_, err := w.clientMonitor(t).RemoveHostAgent(hosts[0].ID)
	require.NoError(t, err)

	require.False(t, w.cfg.IsValidAPIToken(token), "removed agent's credential is still live in the instance inventory")
	persisted, err := config.NewConfigPersistence(w.cfg.DataPath).LoadAPITokens()
	require.NoError(t, err)
	require.Empty(t, persisted, "revocation did not reach the persisted instance inventory")
	require.Equal(t, http.StatusUnauthorized, w.report(t, token).Code)
}
