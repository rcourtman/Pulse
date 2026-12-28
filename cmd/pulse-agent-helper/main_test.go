package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agenthelper"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

type committerValidationProvider struct {
	digest     string
	validation chan error
}

func (p *committerValidationProvider) Stage(context.Context, agenthelper.UpdateStageRequest) (agenthelper.UpdateStageResult, error) {
	return agenthelper.UpdateStageResult{}, errors.New("unexpected stage operation")
}

func (p *committerValidationProvider) Activate(context.Context, agenthelper.UpdateActivateRequest) (agenthelper.UpdateResult, error) {
	return agenthelper.UpdateResult{}, errors.New("unexpected activate operation")
}

func (p *committerValidationProvider) Commit(ctx context.Context, request agenthelper.UpdateCommitRequest) (agenthelper.UpdateResult, error) {
	err := validatePulseAgentCommitter(ctx, p.digest)
	p.validation <- err
	if err != nil {
		return agenthelper.UpdateResult{}, &agenthelper.ProviderError{
			Code:    agenthelper.ErrorStateConflict,
			Message: err.Error(),
		}
	}
	return agenthelper.UpdateResult{
		Action:       "committed",
		ActivationID: request.ActivationID,
		ActiveSHA256: request.CurrentSHA256,
	}, nil
}

func (p *committerValidationProvider) Rollback(context.Context, agenthelper.UpdateRollbackRequest) (agenthelper.UpdateResult, error) {
	return agenthelper.UpdateResult{}, errors.New("unexpected rollback operation")
}

func exerciseCommitterValidation(t *testing.T, digest string) (error, error) {
	t.Helper()

	socketPath := filepath.Join(t.TempDir(), "helper.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen on helper socket: %v", err)
	}
	provider := &committerValidationProvider{
		digest:     digest,
		validation: make(chan error, 1),
	}
	server, err := agenthelper.NewServer(agenthelper.ServerConfig{
		AllowedUID:          uint32(os.Getuid()),
		PeerResolver:        agenthelper.PlatformPeerResolver{},
		Registry:            agenthelper.NewRegistryWithProviders(nil, nil, agenthelper.Providers{Updates: provider}),
		MaxOperationTimeout: 30 * time.Second,
	})
	if err != nil {
		_ = listener.Close()
		t.Fatalf("configure helper server: %v", err)
	}
	serverCtx, cancelServer := context.WithCancel(context.Background())
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- server.Serve(serverCtx, listener)
	}()

	client, err := agenthelper.NewClient(agenthelper.ClientConfig{
		SocketPath:   socketPath,
		MaxDeadline:  30 * time.Second,
		NewRequestID: func() (string, error) { return "committer-validation", nil },
	})
	if err != nil {
		cancelServer()
		_ = listener.Close()
		<-serverDone
		t.Fatalf("configure helper client: %v", err)
	}
	var result agenthelper.UpdateResult
	_, callErr := client.Call(t.Context(), agenthelper.OperationAgentUpdateCommit, agenthelper.OperationVersion1, 30*time.Second, agenthelper.UpdateCommitRequest{
		ActivationID:  "committer-validation:0123456789abcdef",
		CurrentSHA256: digest,
	}, &result)
	validationErr := <-provider.validation

	cancelServer()
	_ = listener.Close()
	if err := <-serverDone; err != nil {
		t.Fatalf("serve helper protocol: %v", err)
	}
	return callErr, validationErr
}

func TestValidatePulseAgentCommitterAcceptsCurrentExecutableDigest(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc executable identity is Linux-specific")
	}
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatalf("read current executable: %v", err)
	}
	digest := sha256.Sum256(data)
	callErr, validationErr := exerciseCommitterValidation(t, fmt.Sprintf("%x", digest))
	if validationErr != nil || callErr != nil {
		t.Fatalf("current executable was rejected: validation=%v call=%v", validationErr, callErr)
	}
}

func TestValidatePulseAgentCommitterRejectsIncorrectExecutableDigest(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc executable identity is Linux-specific")
	}
	callErr, validationErr := exerciseCommitterValidation(t, strings.Repeat("0", sha256.Size*2))
	if validationErr == nil || !strings.Contains(validationErr.Error(), "not executing the pending agent binary") {
		t.Fatalf("incorrect executable digest validation error = %v", validationErr)
	}
	var remoteErr *agenthelper.RemoteError
	if !errors.As(callErr, &remoteErr) || remoteErr.Code != agenthelper.ErrorStateConflict {
		t.Fatalf("incorrect executable digest helper error = %v", callErr)
	}
}

func TestInspectPulseAgentVersionRejectsWrongGoCommand(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inspectPulseAgentVersion(context.Background(), executable); err == nil || !strings.Contains(err.Error(), "not the pulse-agent package") {
		t.Fatalf("helper test command accepted as pulse-agent: %v", err)
	}
}

func TestParseFlagsAcceptsOnlyLocalHelperConfiguration(t *testing.T) {
	config, err := parseFlags([]string{
		"--socket", "/run/pulse-agent/custom-helper.sock",
		"--allowed-uid", "1001",
		"--socket-gid", "1002",
		"--max-deadline", "45s",
	})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if config.socketPath != "/run/pulse-agent/custom-helper.sock" ||
		config.allowedUID != 1001 || config.socketGID != 1002 || config.maxDeadline != 45*time.Second {
		t.Fatalf("config = %#v", config)
	}

	for _, forbidden := range [][]string{
		{"--url", "https://pulse.example"},
		{"--token", "secret"},
		{"--listen", "tcp://127.0.0.1:9999"},
		{"positional"},
	} {
		if _, err := parseFlags(forbidden); err == nil {
			t.Fatalf("network/credential/positional flags accepted: %v", forbidden)
		}
	}
}

func TestParseFlagsRejectsUnsafeValues(t *testing.T) {
	tests := [][]string{
		{"--socket", "relative.sock"},
		{"--socket", "/run/../tmp/helper.sock"},
		{"--max-deadline", "0s"},
		{"--max-deadline", "1ns"},
		{"--max-deadline", "6m"},
		{"--allowed-uid", "-2"},
		{"--socket-gid", "-2"},
		{"--allowed-uid", "4294967296"},
		{"--socket-gid", "4294967296"},
	}
	for _, args := range tests {
		if _, err := parseFlags(args); err == nil {
			t.Fatalf("unsafe flags accepted: %v", args)
		}
	}
}

func TestResolveIdentityUsesExplicitNumericValues(t *testing.T) {
	uid, gid, err := resolveIdentity(1001, 1002)
	if err != nil {
		t.Fatalf("resolveIdentity: %v", err)
	}
	if uid != 1001 || gid != 1002 {
		t.Fatalf("uid=%d gid=%d", uid, gid)
	}
}

func TestResolveIdentityRejectsOutOfRangeNumericValues(t *testing.T) {
	if _, _, err := resolveIdentity(int64(^uint32(0))+1, 1002); err == nil {
		t.Fatal("UID above uint32 accepted")
	}
	if strconv.IntSize == 32 {
		if _, _, err := resolveIdentity(1001, int64(math.MaxInt32)+1); err == nil {
			t.Fatal("GID above 32-bit int accepted")
		}
	}
}

func TestInheritedSystemdListenerRejectsMalformedActivation(t *testing.T) {
	t.Setenv("LISTEN_PID", "")
	t.Setenv("LISTEN_FDS", "")
	if listener, ok, err := inheritedSystemdListener(); err != nil || ok || listener != nil {
		t.Fatalf("no activation = listener=%v ok=%t err=%v", listener, ok, err)
	}

	t.Setenv("LISTEN_PID", "not-a-pid")
	t.Setenv("LISTEN_FDS", "1")
	if _, _, err := inheritedSystemdListener(); err == nil {
		t.Fatal("malformed LISTEN_PID accepted")
	}

	t.Setenv("LISTEN_PID", strings.TrimSpace(strings.Repeat("0", 1)))
	t.Setenv("LISTEN_FDS", "2")
	if _, _, err := inheritedSystemdListener(); err == nil {
		t.Fatal("foreign LISTEN_PID accepted")
	}
}

func TestOpenListenerRefusesToReplaceNonSocket(t *testing.T) {
	t.Setenv("LISTEN_PID", "")
	t.Setenv("LISTEN_FDS", "")
	path := filepath.Join(t.TempDir(), "helper.sock")
	if err := os.WriteFile(path, []byte("do-not-replace"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openListener(path, os.Getgid()); err == nil {
		t.Fatal("regular file at socket path was replaced")
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "do-not-replace" {
		t.Fatalf("protected file changed: contents=%q err=%v", contents, err)
	}
}

func TestCommandRegistryWiresTypedLocalProviders(t *testing.T) {
	var _ agenthelper.SMARTProvider = localSMARTProvider{}
	var _ agenthelper.ProxmoxProvider = localProxmoxProvider{}
	registry := agenthelper.NewRegistry(localSMARTProvider{}, localProxmoxProvider{})
	// Registry availability and strict empty request schemas are exercised
	// through the public protocol by the internal server suite.
	if registry == nil {
		t.Fatal("registry is nil")
	}
}

func TestFixedPrivilegedEndpointsAreNotCallerConfigurable(t *testing.T) {
	for _, args := range [][]string{
		{"--docker-socket", "/tmp/attacker.sock"},
		{"--staging-dir", "/tmp/staged"},
		{"--target", "/tmp/pulse-agent"},
	} {
		if _, err := parseFlags(args); err == nil {
			t.Fatalf("caller-selected privileged endpoint accepted: %v", args)
		}
	}
	if updateStagingDir != "/var/lib/pulse-agent-helper/update-staging" || agentBinaryPath != "/usr/local/bin/pulse-agent" {
		t.Fatal("update activation paths are not the fixed installer contract")
	}
}

func TestLocalProxmoxProviderDistinguishesApplicabilityAndCompleteness(t *testing.T) {
	tests := []struct {
		name       string
		collection hostagent.ProxmoxLXCFilesystemCollectionResult
		wantJSON   string
		wantError  bool
	}{
		{
			name:     "not applicable",
			wantJSON: `{"inventory":null}`,
		},
		{
			name: "healthy inventory",
			collection: hostagent.ProxmoxLXCFilesystemCollectionResult{
				Applicable: true,
				Inventory:  &agentshost.ProxmoxLXCInventory{},
			},
			wantJSON: `{"inventory":{"containers":null,"collectedAt":"0001-01-01T00:00:00Z"}}`,
		},
		{
			name: "partial inventory fails closed",
			collection: hostagent.ProxmoxLXCFilesystemCollectionResult{
				Applicable:       true,
				Inventory:        &agentshost.ProxmoxLXCInventory{},
				Degraded:         true,
				FailedContainers: 1,
			},
			wantError: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := localProxmoxProvider{collect: func(context.Context) hostagent.ProxmoxLXCFilesystemCollectionResult {
				return test.collection
			}}
			result, err := provider.LXCFilesystems(t.Context())
			if test.wantError {
				var providerErr *agenthelper.ProviderError
				if !errors.As(err, &providerErr) || providerErr.Code != agenthelper.ErrorProviderUnavailable {
					t.Fatalf("provider error = %v", err)
				}
				if result != nil {
					t.Fatalf("degraded provider result = %q, want nil", result)
				}
				return
			}
			if err != nil {
				t.Fatalf("LXCFilesystems: %v", err)
			}
			if !json.Valid(result) || string(result) != test.wantJSON {
				t.Fatalf("provider JSON = %q, want %q", result, test.wantJSON)
			}
		})
	}
}

func TestRunFailsClosedOutsideLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-Linux fail-closed assertion")
	}
	if err := run(nil); err == nil || !strings.Contains(err.Error(), "only on Linux") {
		t.Fatalf("run error = %v", err)
	}
}

func TestLocalProxmoxProviderV2KeepsPartialRowsAndV1FailsClosed(t *testing.T) {
	inventory := &agentshost.ProxmoxLXCInventory{
		Status:       agentshost.ProxmoxLXCCollectionPartial,
		Containers:   []agentshost.ProxmoxLXCContainer{{VMID: 100, Name: "web", Disks: []agentshost.Disk{{Mountpoint: "/", TotalBytes: 4096}}}},
		OmittedVMIDs: []int{102},
	}
	provider := localProxmoxProvider{collect: func(context.Context) hostagent.ProxmoxLXCFilesystemCollectionResult {
		return hostagent.ProxmoxLXCFilesystemCollectionResult{Applicable: true, Inventory: inventory, Degraded: true, FailedContainers: 1}
	}}
	if data, err := provider.LXCFilesystems(t.Context()); err == nil || data != nil {
		t.Fatal("v1 returned incomplete inventory")
	}
	data, err := provider.LXCFilesystemsV2(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Inventory *agentshost.ProxmoxLXCInventory `json:"inventory"`
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Inventory.Status != agentshost.ProxmoxLXCCollectionPartial || len(got.Inventory.Containers) != 1 || got.Inventory.OmittedVMIDs[0] != 102 {
		t.Fatalf("v2=%s, error=%v", data, err)
	}
	inventory.Status = agentshost.ProxmoxLXCCollectionComplete
	if data, err := provider.LXCFilesystemsV2(t.Context()); err == nil || data != nil {
		t.Fatal("contradictory partial inventory accepted")
	}
}

func TestLocalProxmoxProviderV1RetainsStrictLegacyShape(t *testing.T) {
	inventory := &agentshost.ProxmoxLXCInventory{Status: agentshost.ProxmoxLXCCollectionComplete}
	provider := localProxmoxProvider{collect: func(context.Context) hostagent.ProxmoxLXCFilesystemCollectionResult {
		return hostagent.ProxmoxLXCFilesystemCollectionResult{Applicable: true, Inventory: inventory}
	}}
	data, err := provider.LXCFilesystems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"status"`) || strings.Contains(string(data), `"omittedVmids"`) {
		t.Fatalf("v1 shape changed: %s", data)
	}
}

func TestHelperServerCancellationOwnsUnixListener(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("kernel-authenticated helper transport is Linux-only")
	}
	dir, err := os.MkdirTemp("", "pah-life-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "helper.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server, err := agenthelper.NewServer(agenthelper.ServerConfig{
		AllowedUID: uint32(os.Getuid()), PeerResolver: agenthelper.PlatformPeerResolver{},
		Registry: agenthelper.NewRegistry(nil, nil),
	})
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		if err := server.Serve(ctx, listener); err != nil {
			t.Errorf("Serve: %v", err)
		}
		close(done)
	}()
	t.Cleanup(func() { cancel(); _ = listener.Close(); <-done })
	client, err := agenthelper.NewClient(agenthelper.ClientConfig{SocketPath: socket})
	if err != nil {
		t.Fatal(err)
	}
	var health agenthelper.HealthResult
	if _, err := client.Call(t.Context(), agenthelper.OperationHealth, agenthelper.OperationVersion1, time.Second, nil, &health); err != nil {
		t.Fatalf("kernel-authenticated helper health: %v", err)
	}
	if health.Status != "ok" {
		t.Fatalf("health = %#v", health)
	}
	cancel() // Same service context as run; no separate listener-close watcher.
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("helper server did not own its Unix listener shutdown")
	}
	if conn, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("canceled helper still accepted a new Unix connection")
	}
}

func TestParseFlagsLogLevelDefaultsToInfoAndRespectsEnvAndFlag(t *testing.T) {
	t.Setenv("LOG_LEVEL", "")
	cfg, err := parseFlags(nil)
	if err != nil {
		t.Fatalf("default parseFlags: %v", err)
	}
	if cfg.logLevel != zerolog.InfoLevel {
		t.Fatalf("default logLevel = %v, want info", cfg.logLevel)
	}

	t.Setenv("LOG_LEVEL", "warn")
	cfg, err = parseFlags(nil)
	if err != nil {
		t.Fatalf("env LOG_LEVEL parseFlags: %v", err)
	}
	if cfg.logLevel != zerolog.WarnLevel {
		t.Fatalf("env logLevel = %v, want warn", cfg.logLevel)
	}

	cfg, err = parseFlags([]string{"--log-level", "debug"})
	if err != nil {
		t.Fatalf("flag --log-level parseFlags: %v", err)
	}
	if cfg.logLevel != zerolog.DebugLevel {
		t.Fatalf("flag logLevel = %v, want debug", cfg.logLevel)
	}

	for _, args := range [][]string{
		{"--log-level", "verbose"},
		{"--log-level", "invalid"},
	} {
		if _, err := parseFlags(args); err == nil {
			t.Fatalf("invalid log level accepted: %v", args)
		}
	}

	t.Setenv("LOG_LEVEL", "not-a-level")
	if _, err := parseFlags(nil); err == nil {
		t.Fatal("invalid LOG_LEVEL env var accepted")
	}
}

func TestConfigureLoggingDefaultInfoSuppressesSmartDebugChatter(t *testing.T) {
	previous := zerolog.GlobalLevel()
	t.Cleanup(func() {
		zerolog.SetGlobalLevel(previous)
	})
	zerolog.SetGlobalLevel(zerolog.DebugLevel)

	t.Setenv("LOG_LEVEL", "")
	cfg, err := parseFlags(nil)
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	configureLogging(cfg.logLevel)

	if got := zerolog.GlobalLevel(); got != zerolog.InfoLevel {
		t.Fatalf("zerolog.GlobalLevel() = %v, want info", got)
	}

	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	logger.Debug().
		Str("component", "smartctl_collector").
		Str("action", "skip_virtual_device").
		Str("device", "/dev/zd0").
		Msg("Skipping non-physical device for SMART collection")
	logger.Info().
		Str("operation", "smart.snapshot").
		Bool("success", true).
		Msg("SMART snapshot completed")

	output := buf.String()
	if strings.Contains(output, "skip_virtual_device") || strings.Contains(output, "Skipping non-physical device") {
		t.Fatalf("debug smartctl chatter leaked at default info level: %s", output)
	}
	if !strings.Contains(output, "smart.snapshot") {
		t.Fatalf("info log was suppressed at default info level: %s", output)
	}
}
