package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/agenthelper"
	"github.com/rcourtman/pulse-go-rewrite/internal/agenttarget"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentupdate"
	pulseconfig "github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/dockeragent"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	"github.com/rcourtman/pulse-go-rewrite/internal/kubernetesagent"
	internalSecurityutil "github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rs/zerolog"
)

type networkObservationFixture struct {
	hostagent.DockerContainerLifecycleOperator
}

func (networkObservationFixture) InspectDockerNetwork(_ context.Context, id string) (agentexec.DockerContainerObservationSnapshot, error) {
	return agentexec.DockerContainerObservationSnapshot{ContainerID: id}, nil
}

func TestDockerNetworkObservationBridge(t *testing.T) {
	var bridge lateBoundDockerUpdater
	id := strings.Repeat("a", 64)
	if _, err := bridge.InspectDockerNetwork(t.Context(), id); err == nil {
		t.Fatal("unbound Docker module claimed a group observation")
	}
	bridge.lifecycle = networkObservationFixture{}
	got, err := bridge.InspectDockerNetwork(t.Context(), id)
	if err != nil || got.ContainerID != id {
		t.Fatalf("group observation lost the provider identity: %+v, %v", got, err)
	}
}

func TestLoadConfigURLAdmissionDoesNotReadToken(t *testing.T) {
	t.Cleanup(func() { securityutil.SetOperatorPlaintextHTTPConsent(false) })
	for _, dryRun := range []bool{true, false} {
		reads := 0
		args := []string{"--url", "https://pulse.example.invalid", "--state-dir", t.TempDir()}
		if dryRun {
			args = append(args, "--validate-url")
		}
		cfg, err := loadConfig(args, func(key string) string {
			if key == "PULSE_TOKEN" {
				reads++
				return "synthetic-inherited-token"
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		if dryRun && (reads != 0 || cfg.APIToken != "") {
			t.Fatal("URL-only admission read inherited credentials")
		}
		if !dryRun && (reads != 1 || cfg.APIToken != "synthetic-inherited-token") {
			t.Fatal("ordinary startup lost its inherited-token fallback")
		}
	}
}

func TestValidateURLRejectionDoesNotClassifyOtherCLIErrors(t *testing.T) {
	t.Cleanup(func() { securityutil.SetOperatorPlaintextHTTPConsent(false) })
	for _, tc := range []struct {
		name, mode, option string
		rejected           bool
	}{
		{"validator refused", "--validate-url=true", "--url", true},
		{"ordinary startup refused", "--validate-url=false", "--url", false},
		{"flags did not parse", "--validate-url=true", "--not-a-pulse-flag", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := run(context.Background(), []string{
				"--state-dir", t.TempDir(), tc.mode, tc.option, "ftp://pulse.example.invalid",
			}, func(string) string { return "" })
			if err == nil || errors.Is(err, errValidateURLRejected) != tc.rejected {
				t.Fatalf("run() error = %v; want rejected status: %t", err, tc.rejected)
			}
			if strings.Contains(err.Error(), "pulse.example.invalid") {
				t.Fatal("CLI error exposed the rejected address")
			}
		})
	}
}

func TestEnableCommandsHelpUsesPatrolRemediationCopy(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read pulse-agent main.go: %v", err)
	}
	text := string(source)

	if !strings.Contains(text, "Enable Pulse command execution for Patrol actions and Proxmox LXC Docker inventory (disabled by default)") {
		t.Fatal("expected enable-commands help to describe Patrol actions and Proxmox LXC Docker inventory")
	}
	if strings.Contains(text, "Enable command execution for AI auto-fix") {
		t.Fatal("enable-commands help must not revive AI auto-fix wording")
	}
}

func TestDockerRuntimeHelpUsesDockerPodmanCopy(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read pulse-agent main.go: %v", err)
	}
	text := string(source)

	for _, want := range []string{
		"Enable Docker / Podman Agent module",
		"Docker / Podman runtime: auto, docker, or podman (default: auto)",
		"Force Docker / Podman runtime: docker, podman, or auto",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected pulse-agent CLI copy %q", want)
		}
	}
	for _, stale := range []string{
		"Enable Docker Agent module",
		"Enable Docker / Podman collection module",
		"Container runtime: auto, docker, or podman (default: auto)",
		"Force container runtime: docker, podman, or auto",
	} {
		if strings.Contains(text, stale) {
			t.Fatalf("pulse-agent CLI copy must not expose stale generic runtime label %q", stale)
		}
	}
}

func TestLoadConfigPreservesAgentLogFile(t *testing.T) {
	t.Run("environment", func(t *testing.T) {
		cfg, err := loadConfig(nil, func(key string) string {
			if key == "PULSE_LOG_FILE" {
				return ` C:\ProgramData\Pulse\pulse-agent.log `
			}
			return ""
		})
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.LogFile != `C:\ProgramData\Pulse\pulse-agent.log` {
			t.Fatalf("LogFile = %q", cfg.LogFile)
		}
	})

	t.Run("flag overrides environment", func(t *testing.T) {
		cfg, err := loadConfig([]string{"--log-file", `D:\Pulse\agent.jsonl`}, func(key string) string {
			if key == "PULSE_LOG_FILE" {
				return `C:\ProgramData\Pulse\pulse-agent.log`
			}
			return ""
		})
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.LogFile != `D:\Pulse\agent.jsonl` {
			t.Fatalf("LogFile = %q", cfg.LogFile)
		}
	})
}

func TestAgentFileLoggingUsesCanonicalRotatingSink(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read pulse-agent main.go: %v", err)
	}
	text := string(source)
	for _, want := range []string{
		`pulselogging.NewStandaloneLogger(pulselogging.Config{`,
		`MaxSizeMB:  agentLogMaxSizeMB`,
		`MaxAgeDays: agentLogMaxAgeDays`,
		`Compress:   true`,
		`Write rotating JSON logs to this file`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected canonical rotating agent log contract %q", want)
		}
	}
	if strings.Contains(text, "newLogger := zerolog.New(os.Stdout)") {
		t.Fatal("remote log-level updates must not replace the configured file sink")
	}
}

func TestGatherTags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		env      string
		flags    []string
		expected []string
	}{
		// Empty inputs
		{
			name:     "empty env and flags returns empty slice",
			env:      "",
			flags:    nil,
			expected: []string{},
		},
		{
			name:     "empty env and empty flags returns empty slice",
			env:      "",
			flags:    []string{},
			expected: []string{},
		},

		// Environment only
		{
			name:     "single env tag",
			env:      "prod",
			flags:    nil,
			expected: []string{"prod"},
		},
		{
			name:     "multiple env tags comma separated",
			env:      "prod,us-west",
			flags:    nil,
			expected: []string{"prod", "us-west"},
		},
		{
			name:     "env tags with whitespace trimmed",
			env:      " prod , us-west ",
			flags:    nil,
			expected: []string{"prod", "us-west"},
		},
		{
			name:     "env empty items filtered",
			env:      "prod,,us-west,",
			flags:    nil,
			expected: []string{"prod", "us-west"},
		},
		{
			name:     "env whitespace-only items filtered",
			env:      "prod,   ,us-west",
			flags:    nil,
			expected: []string{"prod", "us-west"},
		},

		// Flags only
		{
			name:     "single flag tag",
			env:      "",
			flags:    []string{"staging"},
			expected: []string{"staging"},
		},
		{
			name:     "multiple flag tags",
			env:      "",
			flags:    []string{"staging", "eu-central"},
			expected: []string{"staging", "eu-central"},
		},
		{
			name:     "flag tags with whitespace trimmed",
			env:      "",
			flags:    []string{" staging ", " eu-central "},
			expected: []string{"staging", "eu-central"},
		},
		{
			name:     "flag empty items filtered",
			env:      "",
			flags:    []string{"staging", "", "eu-central"},
			expected: []string{"staging", "eu-central"},
		},
		{
			name:     "flag whitespace-only items filtered",
			env:      "",
			flags:    []string{"staging", "   ", "eu-central"},
			expected: []string{"staging", "eu-central"},
		},

		// Both env and flags (env first, then flags)
		{
			name:     "env tags come before flags",
			env:      "prod",
			flags:    []string{"app1"},
			expected: []string{"prod", "app1"},
		},
		{
			name:     "multiple env and multiple flags",
			env:      "prod,us-west",
			flags:    []string{"app1", "critical"},
			expected: []string{"prod", "us-west", "app1", "critical"},
		},
		{
			name:     "duplicates preserved (no dedup)",
			env:      "prod,prod",
			flags:    []string{"prod"},
			expected: []string{"prod", "prod", "prod"},
		},

		// Edge cases
		{
			name:     "only commas in env",
			env:      ",,,",
			flags:    nil,
			expected: []string{},
		},
		{
			name:     "single comma",
			env:      ",",
			flags:    nil,
			expected: []string{},
		},
		{
			name:     "env with tabs",
			env:      "\tprod\t,\tstaging\t",
			flags:    nil,
			expected: []string{"prod", "staging"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gatherTags(tt.env, tt.flags)
			if !reflect.DeepEqual(got, tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, got)
			}
		})
	}
}

func TestGatherCSV(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		env      string
		flags    []string
		expected []string
	}{
		{"empty", "", nil, []string{}},
		{"env only", "a,b", nil, []string{"a", "b"}},
		{"env trims", " a , b ", nil, []string{"a", "b"}},
		{"flags only", "", []string{"x", " y "}, []string{"x", "y"}},
		{"both", "a", []string{"b"}, []string{"a", "b"}},
		{"filters empties", "a,,", []string{"", "b", "  "}, []string{"a", "b"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := gatherCSV(tc.env, tc.flags)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

func TestApplyRemoteSettings(t *testing.T) {
	originalLevel := zerolog.GlobalLevel()
	defer zerolog.SetGlobalLevel(originalLevel)

	logger := zerolog.New(io.Discard).Level(zerolog.InfoLevel)
	cfg := &Config{
		Interval: time.Second,
		Logger:   &logger,
	}

	settings := map[string]interface{}{
		"enable_host":                   true,
		"enable_docker":                 true,
		"enable_kubernetes":             true,
		"enable_proxmox":                true,
		"proxmox_type":                  "Auto",
		"docker_runtime":                "PoDmAn",
		"log_level":                     "debug",
		"interval":                      "45s",
		"disable_auto_update":           true,
		"disable_docker_update_checks":  true,
		"kube_include_all_pods":         true,
		"kube_include_all_deployments":  true,
		"report_ip":                     "10.0.0.1",
		"disable_ceph":                  true,
		"unknown_key_should_be_ignored": true,
	}

	applyRemoteSettings(cfg, settings, &logger)

	if !cfg.EnableHost || !cfg.EnableDocker || !cfg.EnableKubernetes || !cfg.EnableProxmox {
		t.Fatalf("expected module flags enabled, got host=%v docker=%v kube=%v proxmox=%v", cfg.EnableHost, cfg.EnableDocker, cfg.EnableKubernetes, cfg.EnableProxmox)
	}
	if !cfg.DockerConfigured {
		t.Fatalf("expected DockerConfigured to be true")
	}
	if cfg.ProxmoxType != "" {
		t.Fatalf("expected proxmox type to normalize to empty for auto, got %q", cfg.ProxmoxType)
	}
	if cfg.DockerRuntime != "podman" {
		t.Fatalf("expected docker runtime to be normalized, got %q", cfg.DockerRuntime)
	}
	if cfg.LogLevel != zerolog.DebugLevel {
		t.Fatalf("expected log level debug, got %v", cfg.LogLevel)
	}
	if cfg.Logger == nil {
		t.Fatalf("expected logger to be updated")
	}
	if cfg.Interval != 45*time.Second {
		t.Fatalf("expected interval 45s, got %v", cfg.Interval)
	}
	if !cfg.DisableAutoUpdate || !cfg.DisableDockerUpdateChecks {
		t.Fatalf("expected auto-update disables to be true")
	}
	if !cfg.KubeIncludeAllPods || !cfg.KubeIncludeAllDeployments {
		t.Fatalf("expected kube include flags to be true")
	}
	if cfg.ReportIP != "10.0.0.1" || !cfg.DisableCeph {
		t.Fatalf("unexpected report ip / disable ceph: %q %v", cfg.ReportIP, cfg.DisableCeph)
	}
}

func TestLoadConfigDisableClusterPeerSensorsFlag(t *testing.T) {
	t.Parallel()
	cfg, err := loadConfig([]string{"--disable-cluster-peer-sensors"}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("loadConfig returned unexpected error: %v", err)
	}
	if !cfg.DisableClusterPeerSensors {
		t.Fatal("expected --disable-cluster-peer-sensors to disable peer sensor collection")
	}
}

func TestApplyRemoteSettingsHonorsLocalDockerOptOut(t *testing.T) {
	t.Parallel()
	logger := zerolog.New(io.Discard)
	cfg := &Config{
		EnableDocker:             false,
		DockerConfigured:         true,
		DockerExplicitlyDisabled: true,
	}

	applyRemoteSettings(cfg, map[string]interface{}{
		"enable_docker": true,
	}, &logger)

	if cfg.EnableDocker {
		t.Fatal("remote config must not enable Docker / Podman after a local explicit disable")
	}
	if !cfg.DockerConfigured {
		t.Fatal("expected DockerConfigured to remain true")
	}
	if !cfg.DockerExplicitlyDisabled {
		t.Fatal("expected DockerExplicitlyDisabled to remain true")
	}
}

func TestApplyRemoteSettingsIntervalFloat(t *testing.T) {
	t.Parallel()
	logger := zerolog.New(io.Discard)
	cfg := &Config{}

	applyRemoteSettings(cfg, map[string]interface{}{
		"interval": float64(12),
	}, &logger)

	if cfg.Interval != 12*time.Second {
		t.Fatalf("expected interval 12s, got %v", cfg.Interval)
	}
}

func TestApplyRemoteSettingsIgnoresInvalidValues(t *testing.T) {
	t.Parallel()
	logger := zerolog.New(io.Discard)
	cfg := &Config{
		Interval:      30 * time.Second,
		DockerRuntime: "docker",
	}

	applyRemoteSettings(cfg, map[string]interface{}{
		"interval":       "invalid",
		"docker_runtime": "not-a-runtime",
	}, &logger)

	if cfg.Interval != 30*time.Second {
		t.Fatalf("expected interval to remain unchanged, got %v", cfg.Interval)
	}
	if cfg.DockerRuntime != "docker" {
		t.Fatalf("expected docker runtime to remain unchanged, got %q", cfg.DockerRuntime)
	}

	applyRemoteSettings(cfg, map[string]interface{}{
		"interval": float64(0),
	}, &logger)

	if cfg.Interval != 30*time.Second {
		t.Fatalf("expected non-positive numeric interval to be ignored, got %v", cfg.Interval)
	}
}

func TestDefaultInt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		value    string
		fallback int
		expected int
	}{
		{"empty uses fallback", "", 5, 5},
		{"whitespace uses fallback", "   ", 5, 5},
		{"valid int", "12", 5, 12},
		{"invalid uses fallback", "nope", 5, 5},
		{"leading whitespace", " 7", 5, 7},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := defaultInt(tc.value, tc.fallback)
			if got != tc.expected {
				t.Fatalf("expected %d, got %d", tc.expected, got)
			}
		})
	}
}

func TestParseLogLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		input     string
		wantLevel zerolog.Level
		wantErr   bool
	}{
		// Valid levels
		{
			name:      "debug level",
			input:     "debug",
			wantLevel: zerolog.DebugLevel,
		},
		{
			name:      "info level",
			input:     "info",
			wantLevel: zerolog.InfoLevel,
		},
		{
			name:      "warn level",
			input:     "warn",
			wantLevel: zerolog.WarnLevel,
		},
		{
			name:      "error level",
			input:     "error",
			wantLevel: zerolog.ErrorLevel,
		},
		{
			name:      "trace level (accepted in unified agent)",
			input:     "trace",
			wantLevel: zerolog.TraceLevel,
		},
		{
			name:      "fatal level (accepted in unified agent)",
			input:     "fatal",
			wantLevel: zerolog.FatalLevel,
		},
		{
			name:      "panic level (accepted in unified agent)",
			input:     "panic",
			wantLevel: zerolog.PanicLevel,
		},

		// Case insensitivity
		{
			name:      "uppercase DEBUG",
			input:     "DEBUG",
			wantLevel: zerolog.DebugLevel,
		},
		{
			name:      "mixed case Info",
			input:     "Info",
			wantLevel: zerolog.InfoLevel,
		},
		{
			name:      "uppercase WARN",
			input:     "WARN",
			wantLevel: zerolog.WarnLevel,
		},
		{
			name:      "uppercase ERROR",
			input:     "ERROR",
			wantLevel: zerolog.ErrorLevel,
		},
		{
			name:      "uppercase TRACE",
			input:     "TRACE",
			wantLevel: zerolog.TraceLevel,
		},

		// Whitespace handling
		{
			name:      "leading whitespace",
			input:     "  debug",
			wantLevel: zerolog.DebugLevel,
		},
		{
			name:      "trailing whitespace",
			input:     "warn  ",
			wantLevel: zerolog.WarnLevel,
		},
		{
			name:      "both whitespace",
			input:     "  error  ",
			wantLevel: zerolog.ErrorLevel,
		},
		{
			name:      "tabs",
			input:     "\tinfo\t",
			wantLevel: zerolog.InfoLevel,
		},

		// Empty string defaults to info
		{
			name:      "empty string defaults to info",
			input:     "",
			wantLevel: zerolog.InfoLevel,
		},
		{
			name:      "whitespace only defaults to info",
			input:     "   ",
			wantLevel: zerolog.InfoLevel,
		},
		{
			name:      "tabs only defaults to info",
			input:     "\t\t",
			wantLevel: zerolog.InfoLevel,
		},

		// Numeric levels (zerolog supports these)
		{
			name:      "numeric -1 maps to trace level",
			input:     "-1",
			wantLevel: zerolog.TraceLevel,
		},
		{
			name:      "numeric 0 maps to debug level",
			input:     "0",
			wantLevel: zerolog.DebugLevel,
		},
		{
			name:      "numeric 1 maps to info level",
			input:     "1",
			wantLevel: zerolog.InfoLevel,
		},
		{
			name:      "numeric 2 maps to warn level",
			input:     "2",
			wantLevel: zerolog.WarnLevel,
		},
		{
			name:      "numeric 3 maps to error level",
			input:     "3",
			wantLevel: zerolog.ErrorLevel,
		},
		{
			name:      "numeric 4 maps to fatal level",
			input:     "4",
			wantLevel: zerolog.FatalLevel,
		},
		{
			name:      "numeric 5 maps to panic level",
			input:     "5",
			wantLevel: zerolog.PanicLevel,
		},

		// Invalid levels
		{
			name:      "invalid level returns error",
			input:     "invalid",
			wantLevel: zerolog.NoLevel, // zerolog.ParseLevel returns NoLevel on error
			wantErr:   true,
		},
		{
			name:      "typo returns error",
			input:     "debuf",
			wantLevel: zerolog.NoLevel,
			wantErr:   true,
		},
		{
			name:      "verbose returns error",
			input:     "verbose",
			wantLevel: zerolog.NoLevel,
			wantErr:   true,
		},
		{
			name:      "numeric out of range accepted (zerolog accepts any int)",
			input:     "99",
			wantLevel: zerolog.Level(99),
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level, err := parseLogLevel(tt.input)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}

			if level != tt.wantLevel {
				t.Fatalf("expected level %v, got %v", tt.wantLevel, level)
			}
		})
	}
}

func TestDefaultLogLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		envValue string
		expected string
	}{
		// Empty returns "info"
		{
			name:     "empty string returns info",
			envValue: "",
			expected: "info",
		},
		{
			name:     "whitespace only returns info",
			envValue: "   ",
			expected: "info",
		},
		{
			name:     "tabs only returns info",
			envValue: "\t\t",
			expected: "info",
		},
		{
			name:     "newline only returns info",
			envValue: "\n",
			expected: "info",
		},

		// Non-empty returns as-is (no validation)
		{
			name:     "debug returns debug",
			envValue: "debug",
			expected: "debug",
		},
		{
			name:     "error returns error",
			envValue: "error",
			expected: "error",
		},
		{
			name:     "trace returns trace",
			envValue: "trace",
			expected: "trace",
		},
		{
			name:     "invalid value passed through",
			envValue: "invalid",
			expected: "invalid",
		},
		{
			name:     "mixed case passed through",
			envValue: "DEBUG",
			expected: "DEBUG",
		},
		{
			name:     "value with surrounding whitespace NOT trimmed",
			envValue: "  debug  ",
			expected: "  debug  ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := defaultLogLevel(tt.envValue)
			if got != tt.expected {
				t.Fatalf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

func TestMultiValue(t *testing.T) {
	t.Parallel()
	t.Run("String joins with comma", func(t *testing.T) {
		mv := multiValue{"a", "b", "c"}
		if got := mv.String(); got != "a,b,c" {
			t.Fatalf("expected %q, got %q", "a,b,c", got)
		}
	})

	t.Run("String empty slice returns empty string", func(t *testing.T) {
		mv := multiValue{}
		if got := mv.String(); got != "" {
			t.Fatalf("expected %q, got %q", "", got)
		}
	})

	t.Run("String single item no comma", func(t *testing.T) {
		mv := multiValue{"single"}
		if got := mv.String(); got != "single" {
			t.Fatalf("expected %q, got %q", "single", got)
		}
	})

	t.Run("Set appends values", func(t *testing.T) {
		mv := multiValue{}
		if err := mv.Set("first"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := mv.Set("second"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := mv.Set("third"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		expected := multiValue{"first", "second", "third"}
		if !reflect.DeepEqual(mv, expected) {
			t.Fatalf("expected %v, got %v", expected, mv)
		}
	})

	t.Run("Set preserves empty strings", func(t *testing.T) {
		mv := multiValue{}
		_ = mv.Set("")
		_ = mv.Set("value")
		_ = mv.Set("")

		if len(mv) != 3 {
			t.Fatalf("expected 3 items, got %d", len(mv))
		}
	})

	t.Run("Set always returns nil error", func(t *testing.T) {
		mv := multiValue{}
		// Set always returns nil, testing various inputs
		inputs := []string{"", "normal", "with spaces", "special!@#$%", "unicode日本語"}
		for _, input := range inputs {
			if err := mv.Set(input); err != nil {
				t.Fatalf("expected nil error for input %q, got %v", input, err)
			}
		}
	})
}

func TestResolveEnableCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		enableFlag  bool
		disableFlag bool
		envEnable   string
		envDisable  string
		expected    bool
	}{
		{"flag enable takes priority", true, false, "false", "false", true},
		{"flag enable takes priority over disable flag", true, true, "false", "false", true},
		{"flag disable (deprecated) returns false", false, true, "true", "false", false},
		{"env enable true returns true", false, false, "true", "false", true},
		{"env enable false returns false", false, false, "false", "false", false},
		{"env disable (deprecated) false returns true", false, false, "", "false", true},
		{"env disable (deprecated) true returns false", false, false, "", "true", false},
		{"default returns false", false, false, "", "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveEnableCommands(tc.enableFlag, tc.disableFlag, tc.envEnable, tc.envDisable)
			if got != tc.expected {
				t.Fatalf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

func TestLoadConfigCommandAuthorityProfiles(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		wantProfile hostagent.CommandAuthorityProfile
		wantEnabled bool
		wantError   bool
	}{
		{name: "unmarked stays legacy", args: []string{"-token", "test"}, wantProfile: hostagent.CommandAuthorityLegacy},
		{name: "fresh monitoring marker", args: []string{"-token", "test", "-command-authority", "monitoring-only"}, wantProfile: hostagent.CommandAuthorityMonitoringOnly},
		{name: "enable implies capable", args: []string{"-token", "test", "-enable-commands"}, wantProfile: hostagent.CommandAuthorityCommandCapable, wantEnabled: true},
		{name: "explicit capable", args: []string{"-token", "test", "-command-authority", "command-capable"}, wantProfile: hostagent.CommandAuthorityCommandCapable},
		{name: "conflicting authority", args: []string{"-token", "test", "-enable-commands", "-command-authority", "monitoring-only"}, wantError: true},
		{name: "invalid authority", args: []string{"-token", "test", "-command-authority", "root"}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig(tc.args, func(string) string { return "" })
			if tc.wantError {
				if err == nil {
					t.Fatalf("loadConfig() accepted invalid authority: %+v", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig(): %v", err)
			}
			if cfg.CommandAuthorityProfile != tc.wantProfile || cfg.EnableCommands != tc.wantEnabled {
				t.Fatalf("authority = (%q, enabled=%v), want (%q, enabled=%v)", cfg.CommandAuthorityProfile, cfg.EnableCommands, tc.wantProfile, tc.wantEnabled)
			}
		})
	}
}

func TestApplyInitialRemoteCommandAuthority(t *testing.T) {
	t.Parallel()
	desired := true
	for _, tc := range []struct {
		name       string
		profile    hostagent.CommandAuthorityProfile
		wantEnable bool
		wantAccept bool
	}{
		{name: "monitoring rejects startup promotion", profile: hostagent.CommandAuthorityMonitoringOnly, wantAccept: false},
		{name: "command capable accepts startup enable", profile: hostagent.CommandAuthorityCommandCapable, wantEnable: true, wantAccept: true},
		{name: "legacy accepts startup enable", profile: hostagent.CommandAuthorityLegacy, wantEnable: true, wantAccept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{CommandAuthorityProfile: tc.profile}
			accepted := applyInitialRemoteCommandAuthority(&cfg, &desired)
			if cfg.EnableCommands != tc.wantEnable || accepted != tc.wantAccept {
				t.Fatalf("startup authority = (enabled=%v, accepted=%v), want (enabled=%v, accepted=%v)", cfg.EnableCommands, accepted, tc.wantEnable, tc.wantAccept)
			}
		})
	}
	if !applyInitialRemoteCommandAuthority(nil, &desired) {
		t.Fatal("nil config should be a no-op")
	}
}

// The Docker module takes commands from its own report response, outside the
// host module's command channel, so it needs the local ceiling handed to it.
func TestRunCarriesCommandAuthorityCeilingIntoDockerModule(t *testing.T) {
	for _, tc := range []struct {
		profile            hostagent.CommandAuthorityProfile
		wantMonitoringOnly bool
	}{
		{profile: hostagent.CommandAuthorityMonitoringOnly, wantMonitoringOnly: true},
		{profile: hostagent.CommandAuthorityCommandCapable},
		{profile: hostagent.CommandAuthorityLegacy},
	} {
		t.Run(string(tc.profile), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/agents/agent/lookup" {
					http.NotFound(w, r)
					return
				}
				// A server asking for commands must not lift the ceiling.
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"config":{"commandsEnabled":true}}`)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			evidence := spyIdentityStartup(t, cancel)
			err := run(ctx, []string{
				"--url", server.URL, "--state-dir", t.TempDir(), "--token", "synthetic-primary-token",
				"--hostname", "synthetic-fixture-host", "--enable-host", "--enable-docker", "--enable-kubernetes",
				"--disable-auto-update", "--health-addr", "", "--command-authority", string(tc.profile),
			}, func(string) string { return "" })
			if err != nil {
				t.Fatalf("startup failed: %v", err)
			}
			if evidence.host.CommandAuthorityProfile != tc.profile {
				t.Fatalf("host module authority = %q, want %q", evidence.host.CommandAuthorityProfile, tc.profile)
			}
			if evidence.docker.MonitoringOnly != tc.wantMonitoringOnly {
				t.Fatalf("docker module MonitoringOnly = %v under %q, want %v", evidence.docker.MonitoringOnly, tc.profile, tc.wantMonitoringOnly)
			}
		})
	}
}

func TestResolveToken(t *testing.T) {
	t.Parallel()
	customStateDir := filepath.Join(string(filepath.Separator), "custom", "pulse-agent")
	fakeReadFile := func(path string) ([]byte, error) {
		if path == defaultTokenFilePath() {
			return []byte("default-token"), nil
		}
		if path == filepath.Join(customStateDir, "token") {
			return []byte("custom-token"), nil
		}
		if path == "valid-file" {
			return []byte("file-token"), nil
		}
		return nil, os.ErrNotExist
	}

	tests := []struct {
		name          string
		tokenFlag     string
		tokenFileFlag string
		envToken      string
		stateDir      string
		expected      string
	}{
		{"flag priority", "flag-token", "valid-file", "env-token", customStateDir, "flag-token"},
		{"file priority", "", "valid-file", "env-token", customStateDir, "file-token"},
		{"env priority", "", "", "env-token", customStateDir, "env-token"},
		{"default file priority", "", "", "", defaultAgentStateDir(), "default-token"},
		{"custom state file priority", "", "", "", customStateDir, "custom-token"},
	}

	// Update the test cases to avoid the default file if we want to test empty
	fakeReadFileNoDefault := func(path string) ([]byte, error) {
		if path == "valid-file" {
			return []byte("file-token"), nil
		}
		return nil, os.ErrNotExist
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveTokenInternal(tc.tokenFlag, tc.tokenFileFlag, tc.envToken, tc.stateDir, fakeReadFile)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.expected {
				t.Fatalf("%s: expected %q, got %q", tc.name, tc.expected, got)
			}
		})
	}

	t.Run("truly empty", func(t *testing.T) {
		got, err := resolveTokenInternal("", "", "", customStateDir, fakeReadFileNoDefault)
		if err != nil {
			t.Fatal(err)
		}
		if got != "" {
			t.Fatalf("expected empty, got %q", got)
		}
	})

	t.Run("custom state never borrows default token", func(t *testing.T) {
		got, err := resolveTokenInternal("", "", "", filepath.Join(string(filepath.Separator), "missing-custom"), fakeReadFile)
		if err != nil {
			t.Fatal(err)
		}
		if got != "" {
			t.Fatalf("custom state unexpectedly borrowed default token %q", got)
		}
	})
}

// Exercise flag parsing as well as the resolver: a resolver-only test cannot
// detect an environment value accidentally installed as the --token default.
func TestLoadConfigTokenSources(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		envToken     string
		fileToken    string
		runtimeToken string
		want         string
		wantError    string
	}{
		{name: "selected file beats environment", args: []string{"--token-file", "FILE"}, envToken: "environment-token", fileToken: "file-token", want: "file-token"},
		{name: "selected file without environment", args: []string{"--token-file=FILE"}, fileToken: "file-token", want: "file-token"},
		{name: "single dash file beats environment", args: []string{"-token-file", "FILE"}, envToken: "environment-token", fileToken: "file-token", want: "file-token"},
		{name: "explicit token beats file and environment", args: []string{"--token-file", "FILE", "--token", "argument-token"}, envToken: "environment-token", fileToken: "file-token", want: "argument-token"},
		{name: "explicit token does not read lower priority file", args: []string{"--token", "argument-token", "--token-file", "MISSING"}, envToken: "environment-token", want: "argument-token"},
		{name: "empty token flag does not mask selected file", args: []string{"--token=", "--token-file", "FILE"}, envToken: "environment-token", fileToken: "file-token", want: "file-token"},
		{name: "environment beats implicit state file", envToken: "environment-token", want: "environment-token"},
		{name: "implicit custom state file", want: "state-token"},
		{name: "outer whitespace remains accepted", args: []string{"--token-file", "FILE"}, fileToken: " \tfile-token\r\n", want: "file-token"},
		{name: "quotes are not part of the file format", args: []string{"--token-file", "FILE"}, fileToken: `"file-token"`, want: `"file-token"`},
		{name: "assignment is not decoded as a credential", args: []string{"--token-file", "FILE"}, fileToken: "PULSE_TOKEN=file-token", want: "PULSE_TOKEN=file-token"},
		{name: "missing selected file refuses environment and state fallback", args: []string{"--token-file", "MISSING"}, envToken: "environment-token", wantError: "cannot read --token-file"},
		{name: "directory selected as a file refuses fallback", args: []string{"--token-file", "DIRECTORY"}, envToken: "environment-token", wantError: "cannot read --token-file"},
		{name: "empty selected file refuses fallback", args: []string{"--token-file", "FILE"}, envToken: "environment-token", wantError: "--token-file is empty"},
		{name: "whitespace selected file refuses fallback", args: []string{"--token-file", "FILE"}, fileToken: " \t\r\n", envToken: "environment-token", wantError: "--token-file is empty"},
		{name: "enrollment restart keeps runtime credential", args: []string{"--enroll", "--token-file", "FILE", "--token", "argument-token"}, envToken: "environment-token", fileToken: "bootstrap-token", runtimeToken: "runtime-token\n", want: "runtime-token"},
		{name: "enrollment restart survives removed bootstrap file", args: []string{"--enroll", "--token-file", "MISSING"}, runtimeToken: "runtime-token", want: "runtime-token"},
		{name: "first enrollment still uses selected bootstrap", args: []string{"--enroll", "--token-file", "FILE"}, envToken: "environment-token", fileToken: "bootstrap-token", want: "bootstrap-token"},
		{name: "empty runtime credential does not mask file failure", args: []string{"--enroll", "--token-file", "MISSING"}, runtimeToken: " \n", wantError: "cannot read --token-file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateDir := t.TempDir()
			file := filepath.Join(stateDir, "selected-token")
			for name, content := range map[string]string{"token": "state-token", "selected-token": tc.fileToken} {
				if err := os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.runtimeToken != "" {
				if err := os.WriteFile(filepath.Join(stateDir, "runtime.token"), []byte(tc.runtimeToken), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"--url", "https://pulse.example.test", "--state-dir", stateDir, "--agent-id", "retained-agent-id", "--command-authority", "monitoring-only"}
			for _, arg := range tc.args {
				arg = strings.ReplaceAll(arg, "FILE", file)
				arg = strings.ReplaceAll(arg, "MISSING", filepath.Join(stateDir, "missing-token"))
				arg = strings.ReplaceAll(arg, "DIRECTORY", stateDir)
				args = append(args, arg)
			}
			cfg, err := loadConfig(args, func(key string) string {
				if key == "PULSE_TOKEN" {
					return tc.envToken
				}
				return ""
			})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected actionable selected-file error, got %v", err)
				}
				for _, private := range []string{stateDir, "environment-token", "state-token", tc.fileToken} {
					if private != "" && strings.Contains(err.Error(), private) {
						t.Fatal("selected-file error disclosed private configuration")
					}
				}
				if cfg.APIToken != "" {
					t.Fatal("failed configuration retained a fallback credential")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.APIToken != tc.want {
				t.Fatal("wrong credential source selected")
			}
			if cfg.EnableCommands || cfg.InsecureSkipVerify || !cfg.EnableHost || cfg.AgentID != "retained-agent-id" || cfg.StateDir != stateDir || cfg.CommandAuthorityProfile != hostagent.CommandAuthorityMonitoringOnly {
				t.Fatal("credential selection changed identity, trust or monitoring-only authority")
			}
		})
	}
}

func TestResolveTokenSelectedFileReadErrorIsPrivate(t *testing.T) {
	t.Parallel()
	calls := 0
	readFile := func(path string) ([]byte, error) {
		calls++
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
	}
	got, err := resolveTokenInternal("", "private-path-with-token-value", "environment-token", "/implicit-state", readFile)
	if err == nil || got != "" || calls != 1 {
		t.Fatal("selected-file failure fell through to another credential source")
	}
	if strings.Contains(err.Error(), "private-path") || strings.Contains(err.Error(), "token-value") {
		t.Fatal("selected-file error disclosed the configured path")
	}
}

func TestCleanupDockerAgent(t *testing.T) {
	t.Parallel()
	t.Run("nil agent does nothing", func(t *testing.T) {
		cleanupDockerAgent(nil, &zerolog.Logger{})
	})

	// Testing with a real agent might be hard without a docker daemon.
	// But we can at least test the nil case.
}

func TestHealthHandler(t *testing.T) {
	t.Parallel()
	var ready atomic.Bool
	handler := healthHandler(&ready)
	ts := httptest.NewServer(handler)
	defer ts.Close()

	// Test /healthz
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	// Test /readyz (not ready)
	resp, err = http.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", resp.StatusCode)
	}

	// Test /readyz (ready)
	ready.Store(true)
	resp, err = http.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	// Test /metrics
	resp, err = http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

func TestStartHealthServer(t *testing.T) {
	var ready atomic.Bool
	logger := zerolog.New(os.Stdout)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use port 0 to get a random available port
	startHealthServer(ctx, "127.0.0.1:0", &ready, &logger)

	// Since startHealthServer runs in background and doesn't return the listener,
	// it's a bit hard to know the port. But we can at least exercise the code.
	// For better testing, startHealthServer should probably return something or take a listener.
}

func TestLoadConfig(t *testing.T) {
	t.Parallel()
	t.Run("defaults", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-token", "test-token"}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.PulseURL != "http://localhost:7655" {
			t.Errorf("expected default URL, got %s", cfg.PulseURL)
		}
		if cfg.EnableHost != true {
			t.Errorf("expected host enabled by default")
		}
		if cfg.StateDir != defaultAgentStateDir() {
			t.Errorf("expected platform state directory %q, got %q", defaultAgentStateDir(), cfg.StateDir)
		}
		if cfg.AgentIDFile != filepath.Join(defaultAgentStateDir(), "agent-id") {
			t.Errorf("expected default agent ID file under state directory, got %q", cfg.AgentIDFile)
		}
	})

	t.Run("env overrides", func(t *testing.T) {
		env := map[string]string{
			"PULSE_URL":                 "http://pulse.example.com",
			"PULSE_TOKEN":               "my-token",
			"PULSE_ENABLE_HOST":         "false",
			"PULSE_ENABLE_DOCKER":       "true",
			"PULSE_CACERT":              "/etc/pulse/ca.pem",
			"PULSE_SERVER_FINGERPRINT":  "aabbccdd",
			"PULSE_DEPLOY_SSH_USER":     "pulse-deploy",
			"PULSE_CUSTOM_SENSORS_FILE": "/etc/pulse/custom-sensors.yaml",
		}
		cfg, err := loadConfig([]string{}, func(s string) string { return env[s] })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.PulseURL != "http://pulse.example.com" {
			t.Errorf("expected env URL, got %s", cfg.PulseURL)
		}
		if cfg.APIToken != "my-token" {
			t.Errorf("expected env token, got %s", cfg.APIToken)
		}
		if cfg.EnableHost != false {
			t.Errorf("expected host disabled by env")
		}
		if cfg.EnableDocker != true {
			t.Errorf("expected docker enabled by env")
		}
		if cfg.CACertPath != "/etc/pulse/ca.pem" {
			t.Errorf("expected CA cert path from env, got %s", cfg.CACertPath)
		}
		if cfg.ServerFingerprint != "aabbccdd" {
			t.Errorf("expected server fingerprint from env, got %s", cfg.ServerFingerprint)
		}
		if cfg.DeploySSHUser != "pulse-deploy" {
			t.Errorf("expected deploy SSH user from env, got %s", cfg.DeploySSHUser)
		}
		if cfg.CustomSensorsFile != "/etc/pulse/custom-sensors.yaml" {
			t.Errorf("expected command/REST custom metrics file from env, got %s", cfg.CustomSensorsFile)
		}
	})

	t.Run("flag overrides", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-url", "http://flag.example.com", "-token", "flag-token", "-enable-host=false", "-cacert", "/tmp/custom-ca.pem", "-server-fingerprint", "1122", "-deploy-ssh-user", "pulse-deploy", "-custom-sensors-file", "/tmp/custom-sensors.yaml"}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.PulseURL != "http://flag.example.com" {
			t.Errorf("expected flag URL, got %s", cfg.PulseURL)
		}
		if cfg.APIToken != "flag-token" {
			t.Errorf("expected flag token, got %s", cfg.APIToken)
		}
		if cfg.EnableHost != false {
			t.Errorf("expected host disabled by flag")
		}
		if cfg.CACertPath != "/tmp/custom-ca.pem" {
			t.Errorf("expected CA cert path from flag, got %s", cfg.CACertPath)
		}
		if cfg.ServerFingerprint != "1122" {
			t.Errorf("expected server fingerprint from flag, got %s", cfg.ServerFingerprint)
		}
		if cfg.DeploySSHUser != "pulse-deploy" {
			t.Errorf("expected deploy SSH user from flag, got %s", cfg.DeploySSHUser)
		}
		if cfg.CustomSensorsFile != "/tmp/custom-sensors.yaml" {
			t.Errorf("expected command/REST custom metrics file from flag, got %s", cfg.CustomSensorsFile)
		}
	})

	t.Run("state directory flag overrides platform default", func(t *testing.T) {
		stateDir := filepath.FromSlash("/custom/pulse-state")
		cfg, err := loadConfig([]string{"-token", "test-token", "-state-dir", stateDir}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StateDir != stateDir {
			t.Errorf("expected explicit state directory, got %q", cfg.StateDir)
		}
		if cfg.AgentIDFile != filepath.Join(stateDir, "agent-id") {
			t.Errorf("expected agent ID file under explicit state directory, got %q", cfg.AgentIDFile)
		}
	})

	t.Run("custom state directory supplies implicit token", func(t *testing.T) {
		stateDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(stateDir, "token"), []byte("custom-state-token\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig([]string{
			"-url", "http://pulse.example.com",
			"-state-dir", stateDir,
		}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.APIToken != "custom-state-token" {
			t.Fatalf("expected implicit custom-state token, got %q", cfg.APIToken)
		}
	})

	t.Run("custom enrollment restart prefers persisted runtime token", func(t *testing.T) {
		stateDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(stateDir, "token"), []byte("bootstrap-token"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "runtime.token"), []byte("runtime-token"), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig([]string{
			"-url", "http://pulse.example.com",
			"-state-dir", stateDir,
			"-enroll",
		}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.APIToken != "runtime-token" {
			t.Fatalf("expected persisted runtime token after restart, got %q", cfg.APIToken)
		}
	})

	t.Run("explicit agent ID file overrides state-derived path", func(t *testing.T) {
		cfg, err := loadConfig([]string{
			"-token", "test-token",
			"-state-dir", "/custom/pulse-state",
			"-agent-id-file", "/identity/agent-id",
		}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.AgentIDFile != "/identity/agent-id" {
			t.Errorf("expected explicit agent ID file, got %q", cfg.AgentIDFile)
		}
	})

	t.Run("token optional when enrollment disabled", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-url", "http://token-optional.example.com", "-enable-host"}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.APIToken != "" {
			t.Fatalf("expected empty token for token-optional config, got %q", cfg.APIToken)
		}
		if cfg.Enroll {
			t.Fatal("expected enrollment to be disabled")
		}
	})

	t.Run("enrollment requires token", func(t *testing.T) {
		_, err := loadConfig([]string{"-url", "http://token-required.example.com", "-enroll"}, func(s string) string { return "" })
		if err == nil || !strings.Contains(err.Error(), "required for enrollment") {
			t.Fatalf("expected enrollment token requirement, got %v", err)
		}
	})

	t.Run("invalid interval flag", func(t *testing.T) {
		_, err := loadConfig([]string{"-interval", "invalid"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for invalid interval")
		}
	})

	t.Run("non-positive interval returns error", func(t *testing.T) {
		_, err := loadConfig([]string{"-token", "test-token", "-interval", "0s"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for non-positive interval")
		}
	})

	t.Run("invalid kube max pods returns error", func(t *testing.T) {
		_, err := loadConfig([]string{"-token", "test-token", "-kube-max-pods", "0"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for non-positive kube-max-pods")
		}
	})

	t.Run("invalid docker runtime returns error", func(t *testing.T) {
		_, err := loadConfig([]string{"-token", "test-token", "-docker-runtime", "containerd"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for invalid docker runtime")
		}
	})

	t.Run("invalid log level returns error", func(t *testing.T) {
		_, err := loadConfig([]string{"-token", "test-token", "-log-level", "invalid"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for invalid log level")
		}
	})

	t.Run("invalid deploy ssh user returns error", func(t *testing.T) {
		_, err := loadConfig([]string{"-token", "test-token", "-deploy-ssh-user", "bad user"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for invalid deploy SSH user")
		}
	})

	t.Run("show version", func(t *testing.T) {
		_, err := loadConfig([]string{"-version"}, func(s string) string { return "" })
		if err != flag.ErrHelp {
			t.Errorf("expected flag.ErrHelp for -version, got %v", err)
		}
	})

	t.Run("self test", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-self-test"}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.SelfTest {
			t.Errorf("expected SelfTest to be true")
		}
	})

	t.Run("tags and repeated disk filters", func(t *testing.T) {
		cfg, err := loadConfig([]string{
			"-token", "T",
			"-tag", "t1",
			"-tag", "t2",
			"-disk-exclude", "sdb",
			"-disk-exclude", "/mnt/pve/local-backup",
			"-disk-include", "/var/log",
		}, func(s string) string {
			switch s {
			case "PULSE_TAGS":
				return "e1,e2"
			case "PULSE_DISK_EXCLUDE":
				return "/dev/sda,/var/run/samba/fd"
			case "PULSE_DISK_INCLUDE":
				return "log2ram"
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		expectedTags := []string{"e1", "e2", "t1", "t2"}
		if !reflect.DeepEqual(cfg.Tags, expectedTags) {
			t.Errorf("expected tags %v, got %v", expectedTags, cfg.Tags)
		}
		expectedDisk := []string{"/dev/sda", "/var/run/samba/fd", "sdb", "/mnt/pve/local-backup"}
		if !reflect.DeepEqual(cfg.DiskExclude, expectedDisk) {
			t.Errorf("expected disk exclude %v, got %v", expectedDisk, cfg.DiskExclude)
		}
		expectedIncludedDisk := []string{"log2ram", "/var/log"}
		if !reflect.DeepEqual(cfg.DiskInclude, expectedIncludedDisk) {
			t.Errorf("expected disk include %v, got %v", expectedIncludedDisk, cfg.DiskInclude)
		}
	})
}

func TestInitDockerWithRetry_Cancel(t *testing.T) {
	orig := newDockerAgent
	defer func() { newDockerAgent = orig }()
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return nil, errors.New("not available")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	logger := zerolog.New(os.Stdout)
	cfg := dockeragent.Config{}

	agent := initDockerWithRetry(ctx, cfg, &logger)
	if agent != nil {
		t.Errorf("expected nil agent when cancelled")
	}
}

// Wait for the first retry to block before cancelling. A wall-clock sleep
// could cancel before the goroutine ever tried to connect on a busy runner.
func assertCancellationDuringBackoff[T comparable](t *testing.T, retry func(context.Context) T, attempts *int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		returned := make(chan T, 1)
		go func() { returned <- retry(ctx) }()
		synctest.Wait()
		if *attempts != 1 {
			t.Fatalf("connect attempts before cancellation = %d, want 1", *attempts)
		}
		select {
		case <-returned:
			t.Fatal("retry returned before cancellation")
		default:
		}

		cancel()
		var zero T
		if got := <-returned; got != zero {
			t.Errorf("retry connected after cancellation: %v", got)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Errorf("cancellation waited %v for the backoff timer", elapsed)
		}
		if *attempts != 1 {
			t.Errorf("connect attempts after cancellation = %d, want 1", *attempts)
		}
	})
}

func TestInitDockerWithRetry_CancelDuringBackoff(t *testing.T) {
	origAgent := newDockerAgent
	origInitial := retryInitialDelay
	origMax := retryMaxDelay
	defer func() {
		newDockerAgent = origAgent
		retryInitialDelay = origInitial
		retryMaxDelay = origMax
	}()

	attempts := 0
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		attempts++
		return nil, errors.New("not available")
	}
	retryInitialDelay = 5 * time.Second
	retryMaxDelay = 5 * time.Second

	logger := zerolog.Nop()
	assertCancellationDuringBackoff(t, func(ctx context.Context) RunnableCloser {
		return initDockerWithRetry(ctx, dockeragent.Config{}, &logger)
	}, &attempts)
}

func TestInitDockerWithRetry_Success(t *testing.T) {
	orig := newDockerAgent
	defer func() { newDockerAgent = orig }()

	// First call fails, second succeeds
	calls := 0
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("not yet")
		}
		return &dockeragent.Agent{}, nil
	}

	// Mock time.After to be fast if possible? No, we can it in the function but we can't easily mock time.After.
	// However, we can use a very small delay if we refactored it to take intervals.
	// For now, let's just test success on first try or skip the retry delay.

	t.Run("success on first try", func(t *testing.T) {
		calls = 1 // will succeed on next call (which is first in this run)
		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			return &dockeragent.Agent{}, nil
		}
		ctx := context.Background()
		logger := zerolog.New(os.Stdout)
		agent := initDockerWithRetry(ctx, dockeragent.Config{}, &logger)
		if agent == nil {
			t.Fatal("expected agent, got nil")
		}
	})
}

func TestInitKubernetesWithRetry_Cancel(t *testing.T) {
	orig := newKubeAgent
	defer func() { newKubeAgent = orig }()
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		return nil, errors.New("not available")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	logger := zerolog.New(os.Stdout)
	cfg := kubernetesagent.Config{}

	agent := initKubernetesWithRetry(ctx, cfg, &logger)
	if agent != nil {
		t.Errorf("expected nil agent when cancelled")
	}
}

func TestInitKubernetesWithRetry_CancelDuringBackoff(t *testing.T) {
	origAgent := newKubeAgent
	origInitial := retryInitialDelay
	origMax := retryMaxDelay
	defer func() {
		newKubeAgent = origAgent
		retryInitialDelay = origInitial
		retryMaxDelay = origMax
	}()

	attempts := 0
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		attempts++
		return nil, errors.New("not available")
	}
	retryInitialDelay = 5 * time.Second
	retryMaxDelay = 5 * time.Second

	logger := zerolog.Nop()
	assertCancellationDuringBackoff(t, func(ctx context.Context) Runnable {
		return initKubernetesWithRetry(ctx, kubernetesagent.Config{}, &logger)
	}, &attempts)
}

func TestInitKubernetesWithRetry_Success(t *testing.T) {
	orig := newKubeAgent
	defer func() { newKubeAgent = orig }()

	t.Run("success on first try", func(t *testing.T) {
		newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
			return &kubernetesagent.Agent{}, nil
		}
		ctx := context.Background()
		logger := zerolog.New(os.Stdout)
		agent := initKubernetesWithRetry(ctx, kubernetesagent.Config{}, &logger)
		if agent == nil {
			t.Fatal("expected agent, got nil")
		}
	})
}

func TestRun(t *testing.T) {
	// Mock agents to avoid actual initialization
	origDocker := newDockerAgent
	origKube := newKubeAgent
	defer func() {
		newDockerAgent = origDocker
		newKubeAgent = origKube
	}()

	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return &dockeragent.Agent{}, nil
	}
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		return &kubernetesagent.Agent{}, nil
	}

	t.Run("self-test", func(t *testing.T) {
		ctx := context.Background()
		err := run(ctx, []string{"-state-dir", t.TempDir(), "-self-test"}, func(s string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("invalid config", func(t *testing.T) {
		ctx := context.Background()
		err := run(ctx, []string{"-state-dir", t.TempDir(), "-interval", "invalid"}, func(s string) string { return "" })
		if err == nil {
			t.Fatal("expected error for invalid config")
		}
	})

	t.Run("version exits cleanly", func(t *testing.T) {
		ctx := context.Background()
		err := run(ctx, []string{"-state-dir", t.TempDir(), "-version"}, func(s string) string { return "" })
		if err != flag.ErrHelp {
			t.Fatalf("expected flag.ErrHelp for -version, got %v", err)
		}
	})

	t.Run("basic run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		// Cancel after a short time
		go func() {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()

		// Use minimal config, no agents
		err := run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T", "-enable-host=false", "-enable-docker=false", "-enable-kubernetes=false", "-health-addr", "127.0.0.1:0"}, func(s string) string { return "" })
		if err != nil && err != context.Canceled {
			t.Errorf("expected nil or context.Canceled, got %v", err)
		}
	})

	t.Run("full run with mocks", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		origHost := newHostAgent
		t.Cleanup(func() { newHostAgent = origHost })

		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			return nil, errors.New("disabled for test")
		}
		newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
			return nil, errors.New("disabled for test")
		}
		// hostagent.New will still fail because of token scope or some other thing if not careful
		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			return nil, errors.New("disabled for test")
		}

		go func() {
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()

		// Enable everything, but they will fail to init and log warnings, which is fine for coverage of run's branches
		err := run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T", "-enable-host", "-enable-docker", "-enable-kubernetes", "-health-addr", "127.0.0.1:0"}, func(s string) string { return "" })
		if err != nil && err != context.Canceled && !strings.Contains(err.Error(), "disabled for test") {
			t.Errorf("expected nil or context.Canceled or disabled for test, got %v", err)
		}
	})

	t.Run("auto-detect docker", func(t *testing.T) {
		origLook := lookPath
		defer func() { lookPath = origLook }()
		lookPath = func(path string) (string, error) {
			if path == "docker" {
				return "/usr/bin/docker", nil
			}
			return "", os.ErrNotExist
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T", "-enable-host=false"}, func(s string) string { return "" })
	})

	t.Run("auto-detect podman", func(t *testing.T) {
		origLook := lookPath
		defer func() { lookPath = origLook }()
		lookPath = func(path string) (string, error) {
			if path == "podman" {
				return "/usr/bin/podman", nil
			}
			return "", os.ErrNotExist
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T", "-enable-host=false"}, func(s string) string { return "" })
	})

	t.Run("goroutine error", func(t *testing.T) {
		origHost := newHostAgent
		defer func() { newHostAgent = origHost }()

		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			// We need a non-nil agent that returns an error from Run
			// This is hard without a real mock, but we can try to return an agent and have it fail.
			// Actually, if we return a "real" agent with a bad URL, it might fail.
			return &hostagent.Agent{}, nil
		}

		// Wait, if I use a real hostagent, it might panic if uninitialized.
		// Let's skip the goroutine error for now or find a better way.
	})
}

func TestDockerAutoDetectHonorsExplicitDisable(t *testing.T) {
	origDocker := newDockerAgent
	origLook := lookPath
	defer func() {
		newDockerAgent = origDocker
		lookPath = origLook
	}()

	var dockerAgentCalls int32
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		atomic.AddInt32(&dockerAgentCalls, 1)
		return &mockRunnableCloser{}, nil
	}
	lookPath = func(path string) (string, error) {
		if path == "docker" {
			return "/usr/bin/docker", nil
		}
		return "", os.ErrNotExist
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := run(ctx, []string{"-state-dir", t.TempDir(), "-enable-host=false", "-enable-docker=false", "-enable-kubernetes=false", "-health-addr", ""}, func(s string) string { return "" })
	if err != nil && err != context.Canceled && err != context.DeadlineExceeded {
		t.Fatalf("run returned unexpected error: %v", err)
	}
	if got := atomic.LoadInt32(&dockerAgentCalls); got != 0 {
		t.Fatalf("Docker / Podman module initialized despite explicit disable, calls=%d", got)
	}
}

func TestCleanupDockerAgent_Nil(t *testing.T) {
	t.Parallel()
	cleanupDockerAgent(nil, nil)
}

type mockCloser struct {
	err error
}

func (m *mockCloser) Close() error {
	return m.err
}

func (m *mockCloser) Run(ctx context.Context) error {
	return nil
}

func TestCleanupDockerAgent_Error(t *testing.T) {
	logger := zerolog.New(os.Stdout)
	mock := &mockCloser{err: errors.New("close error")}
	// Should log warning but not panic
	cleanupDockerAgent(mock, &logger)
}

func TestInitDockerWithRetry_Failure(t *testing.T) {
	orig := newDockerAgent
	defer func() { newDockerAgent = orig }()

	// Always fail
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return nil, errors.New("fail")
	}

	// Override delays to be super fast
	origInitial := retryInitialDelay
	origMax := retryMaxDelay
	retryInitialDelay = 1 * time.Millisecond
	retryMaxDelay = 2 * time.Millisecond
	defer func() {
		retryInitialDelay = origInitial
		retryMaxDelay = origMax
	}()

	ctx, cancel := context.WithCancel(context.Background())
	// Let it run for a bit then cancel
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	logger := zerolog.New(os.Stdout)
	agent := initDockerWithRetry(ctx, dockeragent.Config{}, &logger)
	if agent != nil {
		t.Errorf("expected nil agent")
	}
}

// Mock agents for TestRun
type mockRunnable struct {
	started chan struct{}
	err     error
}

func (m *mockRunnable) Run(ctx context.Context) error {
	if m.started != nil {
		close(m.started)
	}
	if m.err != nil {
		return m.err
	}
	<-ctx.Done()
	return nil
}

type mockRunnableCloser struct {
	mockRunnable
}

func (m *mockRunnableCloser) Close() error {
	return nil
}

func TestRun_Success(t *testing.T) {
	origDocker := newDockerAgent
	origKube := newKubeAgent
	origHost := newHostAgent
	defer func() {
		newDockerAgent = origDocker
		newKubeAgent = origKube
		newHostAgent = origHost
	}()

	// Setup mocks that signal startup and wait for context
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return &mockRunnableCloser{mockRunnable: mockRunnable{started: make(chan struct{})}}, nil
	}
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		return &mockRunnable{started: make(chan struct{})}, nil
	}
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		return &mockRunnable{started: make(chan struct{})}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Run in a separate goroutine so we can wait for it
	stateDir := t.TempDir()
	errCh := make(chan error)
	go func() {
		// Enable all agents
		errCh <- run(ctx, []string{
			"-state-dir", stateDir,
			"-token", "T",
			"-enable-host=true",
			"-enable-docker=true",
			"-enable-kubernetes=true",
			"-health-addr", ":0", // Random port
		}, func(s string) string { return "" })
	}()

	// Wait for run to finish (which should happen on context cancel)
	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("expected nil error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for run to finish")
	}
}

func TestRun_PassesStateDirToUpdaterAndHostAgent(t *testing.T) {
	origUpdater := newUpdater
	origHost := newHostAgent
	defer func() {
		newUpdater = origUpdater
		newHostAgent = origHost
	}()

	var updaterCfg agentupdate.Config
	var hostCfg hostagent.Config

	newUpdater = func(cfg agentupdate.Config) *agentupdate.Updater {
		updaterCfg = cfg
		return agentupdate.New(agentupdate.Config{
			PulseURL:       "https://pulse.example.com",
			AgentName:      cfg.AgentName,
			CurrentVersion: "1.0.0",
			StateDir:       cfg.StateDir,
			Disabled:       true,
		})
	}
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		hostCfg = cfg
		return &mockRunnable{}, nil
	}

	stateDir := filepath.Join(t.TempDir(), "share", "CACHEDEV1_DATA", ".pulse-agent")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := run(ctx, []string{
		"-token", "deadbeef",
		"-enable-docker=false",
		"-enable-kubernetes=false",
		"-state-dir", stateDir,
	}, func(string) string { return "" })
	if err != nil && err != context.Canceled && err != context.DeadlineExceeded {
		t.Fatalf("run returned error: %v", err)
	}

	if updaterCfg.StateDir != stateDir {
		t.Fatalf("updater state dir = %q, want %q", updaterCfg.StateDir, stateDir)
	}
	if hostCfg.StateDir != stateDir {
		t.Fatalf("host agent state dir = %q, want %q", hostCfg.StateDir, stateDir)
	}
}

// A deployed agent's first run must exchange its bootstrap token before it
// builds anything that authenticates. The server revokes the bootstrap token
// on exchange, so a module started with it keeps failing until a restart; the
// remote config refresh did exactly that every minute on a freshly deployed
// cluster node.
func TestRunEnrollsBeforeBuildingAuthenticatedModules(t *testing.T) {
	origEnroll, origUpdater, origHost := enrollAgent, newUpdater, newHostAgent
	origDocker, origKube, origLook := newDockerAgent, newKubeAgent, lookPath
	origGate := enrollBeforeModuleStartup
	defer func() {
		enrollAgent, newUpdater, newHostAgent = origEnroll, origUpdater, origHost
		newDockerAgent, newKubeAgent, lookPath = origDocker, origKube, origLook
		enrollBeforeModuleStartup = origGate
	}()
	enrollBeforeModuleStartup = true

	var mu sync.Mutex
	var events []string
	record := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r.URL.Path + " token=" + r.Header.Get("X-API-Token"))
		if r.URL.Path == "/api/agents/agent/canonical-agent/config" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":true,"agentId":"canonical-agent","config":{}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	stateDir := t.TempDir()
	var enrollCfg hostagent.EnrollmentConfig
	enrollAgent = func(_ context.Context, cfg hostagent.EnrollmentConfig) (hostagent.EnrollmentResult, error) {
		record("enroll")
		enrollCfg = cfg
		return hostagent.EnrollmentResult{APIToken: "runtime-tok", AgentID: "canonical-agent"}, nil
	}
	var updaterCfg agentupdate.Config
	newUpdater = func(cfg agentupdate.Config) *agentupdate.Updater {
		updaterCfg = cfg
		return agentupdate.New(agentupdate.Config{
			PulseURL:       "https://pulse.example.com",
			AgentName:      cfg.AgentName,
			CurrentVersion: "1.0.0",
			StateDir:       cfg.StateDir,
			Disabled:       true,
		})
	}
	var hostCfg hostagent.Config
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		hostCfg = cfg
		return &mockRunnable{}, nil
	}
	var dockerCfg dockeragent.Config
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		dockerCfg = cfg
		return &mockRunnableCloser{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var kubeCfg kubernetesagent.Config
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		kubeCfg = cfg
		cancel() // the last module is built; nothing else needs to run
		return &mockRunnable{}, nil
	}
	lookPath = func(string) (string, error) { return "", os.ErrNotExist }

	err := run(ctx, []string{
		"-url", server.URL,
		"-token", "bootstrap-tok",
		"-enroll",
		"-hostname", "delly2",
		"-state-dir", stateDir,
		"-enable-host", "-enable-docker", "-enable-kubernetes",
		"-health-addr", "",
	}, func(string) string { return "" })
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("run() error = %v", err)
	}

	if enrollCfg.APIToken != "bootstrap-tok" || enrollCfg.HostnameOverride != "delly2" || enrollCfg.StateDir != stateDir {
		t.Fatalf("enrollment config = %+v, want the bootstrap token, hostname override, and state dir", enrollCfg)
	}
	mu.Lock()
	seen := append([]string(nil), events...)
	mu.Unlock()
	if len(seen) == 0 || seen[0] != "enroll" {
		t.Fatalf("events = %q, want enrollment before any request to Pulse", seen)
	}
	fetchedConfig := false
	for _, event := range seen[1:] {
		if !strings.HasSuffix(event, "token=runtime-tok") {
			t.Fatalf("request %q did not use the runtime token", event)
		}
		if strings.HasPrefix(event, "/api/agents/agent/canonical-agent/config ") {
			fetchedConfig = true
		}
	}
	if !fetchedConfig {
		t.Fatalf("events = %q, want a remote config fetch for the canonical agent ID", seen)
	}

	if updaterCfg.APIToken != "runtime-tok" {
		t.Fatalf("updater token = %q, want the runtime token", updaterCfg.APIToken)
	}
	if hostCfg.APIToken != "runtime-tok" || hostCfg.AgentID != "canonical-agent" || hostCfg.Enroll {
		t.Fatalf("host config token=%q agentID=%q enroll=%v, want the enrolled credentials and no second exchange", hostCfg.APIToken, hostCfg.AgentID, hostCfg.Enroll)
	}
	if dockerCfg.APIToken != "runtime-tok" || dockerCfg.AgentID != "canonical-agent" || len(dockerCfg.Targets) == 0 || dockerCfg.Targets[0].Token != "runtime-tok" {
		t.Fatalf("docker config token=%q agentID=%q targets=%+v, want the enrolled credentials", dockerCfg.APIToken, dockerCfg.AgentID, dockerCfg.Targets)
	}
	if kubeCfg.APIToken != "runtime-tok" || kubeCfg.AgentID != "canonical-agent" || len(kubeCfg.Targets) == 0 || kubeCfg.Targets[0].Token != "runtime-tok" {
		t.Fatalf("kubernetes config token=%q agentID=%q targets=%+v, want the enrolled credentials", kubeCfg.APIToken, kubeCfg.AgentID, kubeCfg.Targets)
	}
	if data, err := os.ReadFile(filepath.Join(stateDir, "agent-id")); err != nil || strings.TrimSpace(string(data)) != "canonical-agent" {
		t.Fatalf("agent-id file = %q (err %v), want the canonical agent ID for the next start", data, err)
	}
}

// A rejected bootstrap token must stop startup before any module is built
// with a credential the server will never accept.
func TestRunStopsBeforeModulesWhenEnrollmentIsRejected(t *testing.T) {
	origEnroll, origUpdater, origHost := enrollAgent, newUpdater, newHostAgent
	origGate := enrollBeforeModuleStartup
	defer func() {
		enrollAgent, newUpdater, newHostAgent = origEnroll, origUpdater, origHost
		enrollBeforeModuleStartup = origGate
	}()
	enrollBeforeModuleStartup = true

	enrollAgent = func(context.Context, hostagent.EnrollmentConfig) (hostagent.EnrollmentResult, error) {
		return hostagent.EnrollmentResult{}, errors.New("bootstrap token already consumed (409 Conflict)")
	}
	newUpdater = func(agentupdate.Config) *agentupdate.Updater {
		t.Fatal("updater built after a rejected enrollment")
		return nil
	}
	newHostAgent = func(hostagent.Config) (Runnable, error) {
		t.Fatal("host module built after a rejected enrollment")
		return nil, nil
	}

	err := run(context.Background(), []string{
		"-url", "http://127.0.0.1:1",
		"-token", "spent-bootstrap-tok",
		"-enroll",
		"-state-dir", t.TempDir(),
		"-enable-docker=false", "-enable-kubernetes=false",
		"-health-addr", "",
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "enrollment failed") {
		t.Fatalf("run() error = %v, want the enrollment failure", err)
	}
}

// Windows startup runs before the service control dispatcher, so an
// enrollment retry there could outlast the dispatcher's deadline. With the
// gate off, the host module still receives --enroll and enrolls for itself.
func TestRunLeavesEnrollmentToTheHostModuleWhenGatedOff(t *testing.T) {
	origEnroll, origHost, origGate := enrollAgent, newHostAgent, enrollBeforeModuleStartup
	defer func() { enrollAgent, newHostAgent, enrollBeforeModuleStartup = origEnroll, origHost, origGate }()
	enrollBeforeModuleStartup = false

	enrollAgent = func(context.Context, hostagent.EnrollmentConfig) (hostagent.EnrollmentResult, error) {
		t.Fatal("enrollment ran before module startup with the gate off")
		return hostagent.EnrollmentResult{}, nil
	}
	var hostCfg hostagent.Config
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		hostCfg = cfg
		return &mockRunnable{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := run(ctx, []string{
		"-token", "bootstrap-tok",
		"-enroll",
		"-state-dir", t.TempDir(),
		"-enable-docker=false", "-enable-kubernetes=false",
		"-disable-auto-update",
		"-health-addr", "",
	}, func(string) string { return "" })
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run() error = %v", err)
	}
	if !hostCfg.Enroll || hostCfg.APIToken != "bootstrap-tok" {
		t.Fatalf("host config enroll=%v token=%q, want the host module to enroll with the bootstrap token", hostCfg.Enroll, hostCfg.APIToken)
	}
}

func TestRunWithoutEnrollDoesNotExchangeTokens(t *testing.T) {
	origEnroll, origHost := enrollAgent, newHostAgent
	defer func() { enrollAgent, newHostAgent = origEnroll, origHost }()

	enrollAgent = func(context.Context, hostagent.EnrollmentConfig) (hostagent.EnrollmentResult, error) {
		t.Fatal("enrollment ran without --enroll")
		return hostagent.EnrollmentResult{}, nil
	}
	var hostCfg hostagent.Config
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		hostCfg = cfg
		return &mockRunnable{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := run(ctx, []string{
		"-token", "manual-tok",
		"-state-dir", t.TempDir(),
		"-enable-docker=false", "-enable-kubernetes=false",
		"-disable-auto-update",
		"-health-addr", "",
	}, func(string) string { return "" })
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run() error = %v", err)
	}
	if hostCfg.APIToken != "manual-tok" {
		t.Fatalf("host token = %q, want the configured token unchanged", hostCfg.APIToken)
	}
}

func TestRunConfiguresTypedPrivilegeHelperFromInstallerEnvironment(t *testing.T) {
	originalHelper := newPrivilegeHelperTelemetry
	originalUpdate := newPrivilegeHelperUpdate
	originalUpdater := newUpdater
	originalHost := newHostAgent
	defer func() {
		newPrivilegeHelperTelemetry = originalHelper
		newPrivilegeHelperUpdate = originalUpdate
		newUpdater = originalUpdater
		newHostAgent = originalHost
	}()

	socketPath := filepath.Join(t.TempDir(), "helper.sock")
	t.Setenv("PULSE_AGENT_HELPER_SOCKET", socketPath)
	configuredPath := ""
	configuredUpdatePath := ""
	helper := &helperHealthStub{}
	newPrivilegeHelperTelemetry = func(path string) (hostagent.PrivilegedTelemetry, error) {
		configuredPath = path
		return helper, nil
	}
	newPrivilegeHelperUpdate = func(path string) (agentupdate.PrivilegedUpdate, error) {
		configuredUpdatePath = path
		return nil, nil
	}
	newUpdater = func(agentupdate.Config) *agentupdate.Updater {
		return agentupdate.New(agentupdate.Config{Disabled: true})
	}
	newHostAgent = func(hostagent.Config) (Runnable, error) {
		return &mockRunnable{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := run(ctx, []string{
		"-token", "deadbeef",
		"-enable-docker=false",
		"-enable-kubernetes=false",
		"-health-addr", "",
		"-state-dir", t.TempDir(),
	}, func(string) string { return "" })
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run returned error: %v", err)
	}
	if configuredPath != socketPath {
		t.Fatalf("helper socket path = %q, want %q", configuredPath, socketPath)
	}
	if configuredUpdatePath != socketPath {
		t.Fatalf("helper update socket path = %q, want %q", configuredUpdatePath, socketPath)
	}
	if helper.healthCalls != 1 {
		t.Fatalf("helper health calls = %d, want 1", helper.healthCalls)
	}
}

type helperHealthStub struct {
	hostagent.PrivilegedTelemetry
	healthErr   error
	healthCalls int
}

func (h *helperHealthStub) Health(context.Context) error {
	h.healthCalls++
	return h.healthErr
}

func TestRunRejectsUnhealthyTypedPrivilegeHelper(t *testing.T) {
	originalHelper := newPrivilegeHelperTelemetry
	originalUpdate := newPrivilegeHelperUpdate
	originalUpdater := newUpdater
	originalHost := newHostAgent
	defer func() {
		newPrivilegeHelperTelemetry = originalHelper
		newPrivilegeHelperUpdate = originalUpdate
		newUpdater = originalUpdater
		newHostAgent = originalHost
	}()

	t.Setenv("PULSE_AGENT_HELPER_SOCKET", filepath.Join(t.TempDir(), "helper.sock"))
	helper := &helperHealthStub{healthErr: errors.New("incompatible helper")}
	newPrivilegeHelperTelemetry = func(string) (hostagent.PrivilegedTelemetry, error) {
		return helper, nil
	}
	newPrivilegeHelperUpdate = func(string) (agentupdate.PrivilegedUpdate, error) {
		return nil, nil
	}
	newUpdater = func(agentupdate.Config) *agentupdate.Updater {
		return agentupdate.New(agentupdate.Config{Disabled: true})
	}
	hostCreated := false
	newHostAgent = func(hostagent.Config) (Runnable, error) {
		hostCreated = true
		return &mockRunnable{}, nil
	}

	err := run(context.Background(), []string{
		"-token", "deadbeef",
		"-enable-docker=false",
		"-enable-kubernetes=false",
		"-health-addr", "",
		"-state-dir", t.TempDir(),
	}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "verify typed privilege helper protocol") {
		t.Fatalf("run error = %v", err)
	}
	if helper.healthCalls != 1 {
		t.Fatalf("helper health calls = %d, want 1", helper.healthCalls)
	}
	if hostCreated {
		t.Fatal("host agent was created after helper health failed")
	}
}

type pendingUpdateSupervisorStub struct {
	commitResult   agenthelper.UpdateResult
	rollbackResult agenthelper.UpdateResult
	commitErr      error
	rollbackErr    error
	commitCalls    chan agenthelper.UpdateResult
	rollbackCalls  chan agenthelper.UpdateResult
}

func (s *pendingUpdateSupervisorStub) CreateQuarantinedArtifact() (string, *os.File, func() error, error) {
	return "", nil, func() error { return nil }, errors.New("not implemented")
}

func (s *pendingUpdateSupervisorStub) WriteQuarantinedSignature(string, string) error {
	return errors.New("not implemented")
}

func (s *pendingUpdateSupervisorStub) Stage(context.Context, string, string, string) (agenthelper.UpdateStageResult, error) {
	return agenthelper.UpdateStageResult{}, errors.New("not implemented")
}

func (s *pendingUpdateSupervisorStub) Activate(context.Context, string, string, string) (agenthelper.UpdateResult, error) {
	return agenthelper.UpdateResult{}, errors.New("not implemented")
}

func (s *pendingUpdateSupervisorStub) Commit(_ context.Context, activation agenthelper.UpdateResult) (agenthelper.UpdateResult, error) {
	s.commitCalls <- activation
	return s.commitResult, s.commitErr
}

func (s *pendingUpdateSupervisorStub) Rollback(_ context.Context, activation agenthelper.UpdateResult) (agenthelper.UpdateResult, error) {
	s.rollbackCalls <- activation
	return s.rollbackResult, s.rollbackErr
}

func testPendingUpdate(t *testing.T, stateDir string) *agentupdate.PendingPrivilegedUpdate {
	t.Helper()
	activation := agenthelper.UpdateResult{
		Action:         "pending",
		ActivationID:   "pulse-agent-0123456789abcdef0123456789abcdef:0123456789abcdef",
		ActiveSHA256:   strings.Repeat("a", 64),
		RollbackSHA256: strings.Repeat("b", 64),
		// Leave enough time for the race-instrumented supervisor to be scheduled.
		// The test below checks the health gates, not the expiry path.
		RollbackDeadline: time.Now().Add(30 * time.Second).UTC(),
	}
	if err := agentupdate.PersistPendingPrivilegedUpdate(stateDir, "1.0.0", activation); err != nil {
		t.Fatal(err)
	}
	return &agentupdate.PendingPrivilegedUpdate{Activation: activation, PreviousVersion: "1.0.0"}
}

func TestPendingPrivilegedUpdateCommitsOnlyAfterReadinessAndAcceptedReport(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		commitResult: agenthelper.UpdateResult{
			Action:         "committed",
			ActivationID:   pending.Activation.ActivationID,
			ActiveSHA256:   pending.Activation.ActiveSHA256,
			RollbackSHA256: pending.Activation.RollbackSHA256,
		},
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	reportAccepted := make(chan struct{})
	close(reportAccepted)
	var ready atomic.Bool
	notReadyChecks := make(chan struct{}, 2)
	locallyReady := func() bool {
		if ready.Load() {
			return true
		}
		select {
		case notReadyChecks <- struct{}{}:
		default:
		}
		return false
	}
	result := make(chan error, 1)
	go func() {
		result <- supervisePendingPrivilegedUpdate(context.Background(), stub, pending, stateDir, pending.Activation.ActiveSHA256, locallyReady, reportAccepted, time.Millisecond, nil)
	}()
	// Observe the supervisor checking the false readiness state on two passes.
	// A sleep cannot prove it started before we flip readiness under -race.
	for range 2 {
		select {
		case <-notReadyChecks:
		case <-stub.commitCalls:
			t.Fatal("pending update committed before local readiness")
		case err := <-result:
			t.Fatalf("pending update supervisor stopped before local readiness: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("pending update supervisor did not check local readiness")
		}
	}
	select {
	case <-stub.commitCalls:
		t.Fatal("pending update committed before local readiness")
	default:
	}
	ready.Store(true)
	var activation agenthelper.UpdateResult
	finished := false
	select {
	case activation = <-stub.commitCalls:
	case err := <-result:
		if err != nil {
			t.Fatalf("pending update supervisor stopped before committing: %v", err)
		}
		finished = true
		// Commit sends its recorded call before the supervisor can return. If
		// both channels are ready, selecting result first is still success.
		select {
		case activation = <-stub.commitCalls:
		default:
			t.Fatal("pending update supervisor returned without committing")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pending update was not committed after both health signals")
	}
	if activation != pending.Activation {
		t.Fatalf("commit activation = %#v", activation)
	}
	if !finished {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("pending update supervisor did not finish after commit")
		}
	}
	if loaded, err := agentupdate.LoadPendingPrivilegedUpdate(stateDir); err != nil || loaded != nil {
		t.Fatalf("committed handoff = %#v, %v", loaded, err)
	}
	select {
	case <-stub.rollbackCalls:
		t.Fatal("healthy pending update rolled back")
	default:
	}
}

func TestPendingPrivilegedUpdateRecognizesDurableHelperRollbackAndClearsHandoff(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		rollbackResult: agenthelper.UpdateResult{
			Action:         "rolled_back",
			ActivationID:   pending.Activation.ActivationID,
			ActiveSHA256:   pending.Activation.RollbackSHA256,
			RollbackSHA256: pending.Activation.ActiveSHA256,
		},
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	err := supervisePendingPrivilegedUpdate(
		context.Background(), stub, pending, stateDir, pending.Activation.RollbackSHA256,
		func() bool { return false }, make(chan struct{}), time.Millisecond, nil,
	)
	if err != nil {
		t.Fatalf("recovered rollback supervisor error = %v", err)
	}
	select {
	case activation := <-stub.rollbackCalls:
		if activation != pending.Activation {
			t.Fatalf("rollback activation = %#v", activation)
		}
	default:
		t.Fatal("recovered rollback was not acknowledged through the helper")
	}
	select {
	case <-stub.commitCalls:
		t.Fatal("recovered rollback attempted to commit the superseded candidate")
	default:
	}
	if loaded, loadErr := agentupdate.LoadPendingPrivilegedUpdate(stateDir); loadErr != nil || loaded != nil {
		t.Fatalf("recovered rollback handoff = %#v, %v", loaded, loadErr)
	}
	// Without this record the restored agent installs the same version again
	// seconds later, and a crashing one keeps the machine unmonitored.
	if !failedUpdateRecorded(t, stateDir) {
		t.Fatal("rolled-back version was not held back")
	}
}

func failedUpdateRecorded(t *testing.T, stateDir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(stateDir, ".pulse-update-failed.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestPendingPrivilegedUpdateHoldsBackFailedVersions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		cause   error
		report  bool
		expired bool
		held    bool
	}{
		{name: "module failed", cause: errors.New("host module stopped"), held: true},
		{name: "never reported before the deadline", held: true},
		{name: "reported but could not be committed", report: true, held: true},
		{name: "service stopped", cause: context.Canceled},
		{name: "expired before startup", expired: true, held: true},
		{name: "module failed before startup", expired: true, cause: errors.New("module failed"), held: true},
		{name: "service stopped before startup", expired: true, cause: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stateDir := t.TempDir()
				if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
					t.Fatal(err)
				}
				pending := testPendingUpdate(t, stateDir)
				pending.Activation.RollbackDeadline = time.Now().Add(200 * time.Millisecond)
				if tc.expired {
					pending.Activation.RollbackDeadline = time.Now().Add(-time.Second)
				}
				stub := &pendingUpdateSupervisorStub{
					rollbackResult: agenthelper.UpdateResult{
						Action:         "rolled_back",
						ActivationID:   pending.Activation.ActivationID,
						ActiveSHA256:   pending.Activation.RollbackSHA256,
						RollbackSHA256: pending.Activation.ActiveSHA256,
					},
					commitCalls:   make(chan agenthelper.UpdateResult, 1000),
					rollbackCalls: make(chan agenthelper.UpdateResult, 1),
				}
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				if tc.cause != nil {
					cancel(tc.cause)
				}
				accepted := make(chan struct{})
				if tc.report {
					close(accepted)
				}
				err := supervisePendingPrivilegedUpdate(ctx, stub, pending, stateDir, pending.Activation.ActiveSHA256, func() bool { return true }, accepted, 10*time.Millisecond, nil)
				if err == nil || !strings.Contains(err.Error(), "pending update rolled back") {
					t.Fatalf("supervisor error = %v", err)
				}
				if held := failedUpdateRecorded(t, stateDir); held != tc.held {
					t.Fatalf("held back = %v, want %v", held, tc.held)
				}
				if loaded, err := agentupdate.LoadPendingPrivilegedUpdate(stateDir); err != nil || loaded != nil {
					t.Fatalf("pending after rollback: %v, %v", loaded, err)
				}
				if tc.held {
					data, err := os.ReadFile(filepath.Join(stateDir, ".pulse-update-failed.json"))
					if err != nil {
						t.Fatal(err)
					}
					var record struct {
						SHA256   string
						Failures int
						RetryAt  time.Time
					}
					if err := json.Unmarshal(data, &record); err != nil {
						t.Fatal(err)
					}
					if record.SHA256 != pending.Activation.ActiveSHA256 || record.Failures != 1 || time.Until(record.RetryAt) != time.Hour {
						t.Fatalf("wrong holdback: %+v", record)
					}
				}
			})
		})
	}
}

func TestPendingPrivilegedUpdateRejectsUnrelatedRunningExecutable(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	err := supervisePendingPrivilegedUpdate(
		context.Background(), stub, pending, stateDir, strings.Repeat("c", 64),
		func() bool { return true }, make(chan struct{}), time.Millisecond, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "does not match the pending update or its rollback identity") {
		t.Fatalf("unrelated executable supervisor error = %v", err)
	}
	select {
	case <-stub.commitCalls:
		t.Fatal("unrelated executable attempted a commit")
	case <-stub.rollbackCalls:
		t.Fatal("unrelated executable attempted a rollback")
	default:
	}
	if loaded, loadErr := agentupdate.LoadPendingPrivilegedUpdate(stateDir); loadErr != nil || loaded == nil || loaded.Activation != pending.Activation {
		t.Fatalf("unrelated executable handoff = %#v, %v", loaded, loadErr)
	}
}

func TestPendingPrivilegedUpdateCancellationRollsBackAndClearsHandoff(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		rollbackResult: agenthelper.UpdateResult{
			Action:         "rolled_back",
			ActivationID:   pending.Activation.ActivationID,
			ActiveSHA256:   pending.Activation.RollbackSHA256,
			RollbackSHA256: pending.Activation.ActiveSHA256,
		},
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := supervisePendingPrivilegedUpdate(ctx, stub, pending, stateDir, pending.Activation.ActiveSHA256, func() bool { return false }, make(chan struct{}), time.Millisecond, nil)
	if err == nil || !strings.Contains(err.Error(), "pending update rolled back") {
		t.Fatalf("supervisor error = %v", err)
	}
	select {
	case activation := <-stub.rollbackCalls:
		if activation != pending.Activation {
			t.Fatalf("rollback activation = %#v", activation)
		}
	default:
		t.Fatal("pending update was not rolled back")
	}
	if loaded, loadErr := agentupdate.LoadPendingPrivilegedUpdate(stateDir); loadErr != nil || loaded != nil {
		t.Fatalf("rolled-back handoff = %#v, %v", loaded, loadErr)
	}
}

func TestPendingPrivilegedUpdateRollbackFailurePreservesHandoff(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		rollbackErr:   errors.New("helper unavailable"),
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := supervisePendingPrivilegedUpdate(ctx, stub, pending, stateDir, pending.Activation.ActiveSHA256, func() bool { return false }, make(chan struct{}), time.Millisecond, nil)
	if err == nil || !strings.Contains(err.Error(), "typed helper rollback failed") {
		t.Fatalf("supervisor error = %v", err)
	}
	loaded, loadErr := agentupdate.LoadPendingPrivilegedUpdate(stateDir)
	if loadErr != nil || loaded == nil || loaded.Activation != pending.Activation {
		t.Fatalf("failed-rollback handoff = %#v, %v", loaded, loadErr)
	}
}

func TestRun_AgentFailure(t *testing.T) {
	origDocker := newDockerAgent
	defer func() {
		newDockerAgent = origDocker
	}()

	// Docker / Podman module fails immediately after start
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return &mockRunnableCloser{mockRunnable: mockRunnable{
			started: make(chan struct{}),
			err:     errors.New("simulated failure"),
		}}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T", "-enable-docker=true", "-enable-host=false"}, func(s string) string { return "" })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "simulated failure") {
		t.Errorf("expected 'simulated failure', got %v", err)
	}
}

func TestRun_PropagatesDisableCephToHostAgent(t *testing.T) {
	origDocker := newDockerAgent
	origKube := newKubeAgent
	origHost := newHostAgent
	defer func() {
		newDockerAgent = origDocker
		newKubeAgent = origKube
		newHostAgent = origHost
	}()

	hostCfgCh := make(chan hostagent.Config, 1)
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		hostCfgCh <- cfg
		return &mockRunnable{}, nil
	}
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		return &mockRunnableCloser{}, nil
	}
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		return &mockRunnable{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := run(ctx, []string{
		"-state-dir", t.TempDir(),
		"-token", "T",
		"-enable-host=true",
		"-enable-docker=false",
		"-enable-kubernetes=false",
		"-disable-ceph=true",
		"-health-addr", "127.0.0.1:0",
	}, func(string) string { return "" })
	if err != nil && err != context.Canceled {
		t.Fatalf("run returned unexpected error: %v", err)
	}

	select {
	case hostCfg := <-hostCfgCh:
		if !hostCfg.DisableCeph {
			t.Fatalf("expected DisableCeph=true on host agent config")
		}
	default:
		t.Fatalf("host agent was not initialized")
	}
}

func TestLoadConfig_Comprehensive(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		env      map[string]string
		validate func(t *testing.T, cfg Config)
	}{
		{
			name: "all flags",
			args: []string{
				"-token", "F",
				"-enable-host=false",
				"-enable-docker=true",
				"-enable-kubernetes=true",
				"-enable-proxmox=true",
				"-proxmox-type", "pbs",
				"-disable-auto-update=true",
				"-disable-docker-update-checks=true",
				"-docker-runtime", "podman",
				"-enable-commands=true",
				"-kubeconfig", "/tmp/kube",
				"-kube-context", "ctx",
				"-kube-max-pods", "50",
				"-kube-include-all-pods=true",
				"-kube-include-all-deployments=true",
				"-report-ip", "1.2.3.4",
			},
			validate: func(t *testing.T, cfg Config) {
				if cfg.EnableHost {
					t.Error("EnableHost should be false")
				}
				if !cfg.EnableDocker {
					t.Error("EnableDocker should be true")
				}
				if !cfg.EnableKubernetes {
					t.Error("EnableKubernetes should be true")
				}
				if !cfg.EnableProxmox {
					t.Error("EnableProxmox should be true")
				}
				if cfg.ProxmoxType != "pbs" {
					t.Errorf("ProxmoxType: got %s, want pbs", cfg.ProxmoxType)
				}
				if !cfg.DisableAutoUpdate {
					t.Error("DisableAutoUpdate should be true")
				}
				if !cfg.DisableDockerUpdateChecks {
					t.Error("DisableDockerUpdateChecks should be true")
				}
				if cfg.DockerRuntime != "podman" {
					t.Errorf("DockerRuntime: got %s, want podman", cfg.DockerRuntime)
				}
				if !cfg.EnableCommands {
					t.Error("EnableCommands should be true")
				}
				if cfg.KubeconfigPath != "/tmp/kube" {
					t.Errorf("KubeconfigPath: got %s, want /tmp/kube", cfg.KubeconfigPath)
				}
				if cfg.KubeContext != "ctx" {
					t.Errorf("KubeContext: got %s, want ctx", cfg.KubeContext)
				}
				if cfg.KubeMaxPods != 50 {
					t.Errorf("KubeMaxPods: got %d, want 50", cfg.KubeMaxPods)
				}
				if !cfg.KubeIncludeAllPods {
					t.Error("KubeIncludeAllPods should be true")
				}
				if !cfg.KubeIncludeAllDeployments {
					t.Error("KubeIncludeAllDeployments should be true")
				}
				if cfg.ReportIP != "1.2.3.4" {
					t.Errorf("ReportIP: got %s, want 1.2.3.4", cfg.ReportIP)
				}
				if !cfg.DockerConfigured {
					t.Error("DockerConfigured should be true when flag is set")
				}
				if cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be false when flag enables Docker")
				}
			},
		},
		{
			name: "env vars",
			env: map[string]string{
				"PULSE_TOKEN":                        "E",
				"PULSE_ENABLE_HOST":                  "false",
				"PULSE_ENABLE_DOCKER":                "true",
				"PULSE_ENABLE_KUBERNETES":            "true",
				"PULSE_ENABLE_PROXMOX":               "true",
				"PULSE_PROXMOX_TYPE":                 "pve",
				"PULSE_DISABLE_AUTO_UPDATE":          "true",
				"PULSE_DISABLE_DOCKER_UPDATE_CHECKS": "true",
				"PULSE_DOCKER_RUNTIME":               "docker",
				"PULSE_ENABLE_COMMANDS":              "true",
				"PULSE_KUBECONFIG":                   "/env/kube",
				"PULSE_KUBE_CONTEXT":                 "env-ctx",
				"PULSE_KUBE_MAX_PODS":                "100",
				"PULSE_KUBE_INCLUDE_ALL_POD_FILES":   "true", // Note: var name matches loadConfig implementation
				"PULSE_KUBE_INCLUDE_ALL_DEPLOYMENTS": "true",
				"PULSE_REPORT_IP":                    "5.6.7.8",
			},
			validate: func(t *testing.T, cfg Config) {
				if cfg.EnableHost {
					t.Error("EnableHost should be false")
				}
				if !cfg.EnableDocker {
					t.Error("EnableDocker should be true")
				}
				if cfg.ProxmoxType != "pve" {
					t.Errorf("ProxmoxType: got %s, want pve", cfg.ProxmoxType)
				}
				if cfg.ReportIP != "5.6.7.8" {
					t.Errorf("ReportIP: got %s, want 5.6.7.8", cfg.ReportIP)
				}
				if !cfg.DockerConfigured {
					t.Error("DockerConfigured should be true when env is set")
				}
				if cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be false when env enables Docker")
				}
			},
		},
		{
			name: "docker explicitly disabled by flag",
			args: []string{"-token", "T", "-enable-docker=false"},
			validate: func(t *testing.T, cfg Config) {
				if !cfg.DockerConfigured {
					t.Error("DockerConfigured should be true when Docker flag is set")
				}
				if !cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be true when flag disables Docker")
				}
				if cfg.EnableDocker {
					t.Error("EnableDocker should be false when flag disables Docker")
				}
			},
		},
		{
			name: "docker explicitly disabled by env",
			args: []string{"-token", "T"},
			env: map[string]string{
				"PULSE_ENABLE_DOCKER": "false",
			},
			validate: func(t *testing.T, cfg Config) {
				if !cfg.DockerConfigured {
					t.Error("DockerConfigured should be true when Docker env is set")
				}
				if !cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be true when env disables Docker")
				}
				if cfg.EnableDocker {
					t.Error("EnableDocker should be false when env disables Docker")
				}
			},
		},
		{
			name: "docker env disable overridden by enabling flag",
			args: []string{"-token", "T", "-enable-docker=true"},
			env: map[string]string{
				"PULSE_ENABLE_DOCKER": "false",
			},
			validate: func(t *testing.T, cfg Config) {
				if !cfg.DockerConfigured {
					t.Error("DockerConfigured should be true when Docker env or flag is set")
				}
				if cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be false when explicit flag enables Docker")
				}
				if !cfg.EnableDocker {
					t.Error("EnableDocker should be true when flag enables Docker")
				}
			},
		},
		{
			name: "docker not configured",
			args: []string{"-token", "T"},
			validate: func(t *testing.T, cfg Config) {
				if cfg.DockerConfigured {
					t.Error("DockerConfigured should be false when not set")
				}
				if cfg.EnableDocker {
					t.Error("EnableDocker should be false by default")
				}
				if cfg.DockerExplicitlyDisabled {
					t.Error("DockerExplicitlyDisabled should be false when Docker is unconfigured")
				}
				if cfg.HealthAddr != "127.0.0.1:9191" {
					t.Errorf("HealthAddr: got %q, want loopback default", cfg.HealthAddr)
				}
			},
		},
		{
			name: "health addr can be opened explicitly",
			args: []string{"-token", "T", "-health-addr", ":9191"},
			validate: func(t *testing.T, cfg Config) {
				if cfg.HealthAddr != ":9191" {
					t.Errorf("HealthAddr: got %q, want :9191", cfg.HealthAddr)
				}
			},
		},
		{
			name: "health addr can be disabled by env",
			args: []string{"-token", "T"},
			env: map[string]string{
				"PULSE_HEALTH_ADDR": "off",
			},
			validate: func(t *testing.T, cfg Config) {
				if cfg.HealthAddr != "" {
					t.Errorf("HealthAddr: got %q, want disabled", cfg.HealthAddr)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string {
				if tc.env == nil {
					return ""
				}
				return tc.env[key]
			}
			cfg, err := loadConfig(tc.args, getenv)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tc.validate(t, cfg)
		})
	}
}

func TestStartHealthServer_Error(t *testing.T) {
	var ready atomic.Bool
	logger := zerolog.New(os.Stdout)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use invalid port to force error (logs warning, doesn't panic)
	// We just want to exercise the code path
	startHealthServer(ctx, "invalid-address", &ready, &logger)

	// Give it a moment to try starting
	time.Sleep(50 * time.Millisecond)
}

func TestInitKubernetesWithRetry_Failure(t *testing.T) {
	orig := newKubeAgent
	defer func() { newKubeAgent = orig }()

	// Always fail
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		return nil, errors.New("fail")
	}

	// Override delays to be super fast
	origInitial := retryInitialDelay
	origMax := retryMaxDelay
	retryInitialDelay = 1 * time.Millisecond
	retryMaxDelay = 2 * time.Millisecond
	defer func() {
		retryInitialDelay = origInitial
		retryMaxDelay = origMax
	}()

	ctx, cancel := context.WithCancel(context.Background())
	// Let it run for a bit then cancel
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	logger := zerolog.New(os.Stdout)
	agent := initKubernetesWithRetry(ctx, kubernetesagent.Config{}, &logger)
	if agent != nil {
		t.Errorf("expected nil agent")
	}
}

func TestRun_WindowsServiceError(t *testing.T) {
	orig := runAsWindowsServiceFunc
	defer func() { runAsWindowsServiceFunc = orig }()

	runAsWindowsServiceFunc = func(cfg Config, logger zerolog.Logger) (bool, error) {
		return false, errors.New("service error")
	}

	ctx := context.Background()
	err := run(ctx, []string{"-state-dir", t.TempDir(), "-token", "T"}, func(s string) string { return "" })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "service error") {
		t.Errorf("expected 'service error', got %v", err)
	}
}

func TestRun_DockerRetry(t *testing.T) {
	origDocker := newDockerAgent
	defer func() { newDockerAgent = origDocker }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	retrySucceeded := make(chan struct{})

	// First call fails, second succeeds
	var calls atomic.Int32
	newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("not available yet")
		}
		close(retrySucceeded)
		return &mockRunnableCloser{mockRunnable: mockRunnable{started: make(chan struct{})}}, nil
	}

	// Speed up retry
	origInitial := retryInitialDelay
	retryInitialDelay = 1 * time.Millisecond
	defer func() { retryInitialDelay = origInitial }()

	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	stateDir := t.TempDir()
	errCh := make(chan error)
	go func() {
		errCh <- run(ctx, []string{"-state-dir", stateDir, "-token", "T", "-url", server.URL, "-enable-docker=true", "-enable-host=false"}, func(s string) string { return "" })
	}()

	select {
	case <-retrySucceeded:
		cancel()
	case err := <-errCh:
		t.Fatalf("run returned before Docker retry succeeded: %v", err)
	case <-ctx.Done():
		t.Fatalf("Docker retry did not succeed: %v", ctx.Err())
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("expected nil error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for run to stop")
	}

	if got := calls.Load(); got != 2 {
		t.Errorf("newDockerAgent calls = %d, want 2", got)
	}
}

func TestRunAsWindowsServiceStub(t *testing.T) {
	res, err := runAsWindowsService(Config{}, zerolog.New(os.Stdout))
	if err != nil {
		t.Errorf("expected nil error, got %v", err)
	}
	if res != false {
		t.Error("expected false")
	}
}

func TestWindowsServiceRuntimeStartsHealthServer(t *testing.T) {
	source, err := os.ReadFile("service_windows.go")
	if err != nil {
		t.Fatalf("read pulse-agent service_windows.go: %v", err)
	}
	text := string(source)

	required := []string{
		`var ready atomic.Bool`,
		`runtimeStatus := newRuntimeHealth(&ready`,
		`startHealthServer(ctx, ws.cfg.HealthAddr, &ready, &ws.logger, runtimeStatus)`,
		`runtimeStatus.setState("host", moduleStateRunning, nil)`,
		`agentUp.Set(1)`,
		`defer agentUp.Set(0)`,
	}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Fatalf("expected Windows service runtime to include %q", want)
		}
	}

	// The modules must get their config from the builders the foreground
	// runtime uses. A config built here would drop settings, and a dropped
	// command authority profile is read as legacy, which lets server
	// configuration enable commands on a monitoring-only service.
	for _, want := range []string{
		`hostModuleConfig(ws.cfg, moduleDeps)`,
		`dockerModuleConfig(ws.cfg, moduleDeps)`,
		`kubernetesModuleConfig(ws.cfg, moduleDeps)`,
		`bindDockerActionBridge(dockerActions, agent)`,
		`bindDockerActionBridge(dockerActions, retried)`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected Windows service runtime to include %q", want)
		}
	}
	for _, forbidden := range []string{`hostagent.Config{`, `dockeragent.Config{`, `kubernetesagent.Config{`} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("Windows service runtime must not build its own %q", forbidden)
		}
	}
}

// fillConfigField gives one Config field a value that differs from its zero value.
func fillConfigField(t *testing.T, field reflect.Value, name string) {
	t.Helper()
	switch value := field.Addr().Interface().(type) {
	case *hostagent.CommandAuthorityProfile:
		*value = hostagent.CommandAuthorityMonitoringOnly
	case *[]string:
		*value = []string{name}
	case *[]agenttarget.Observer:
		*value = []agenttarget.Observer{{Name: name}}
	case *[]pulseconfig.AvailabilityTarget:
		*value = []pulseconfig.AvailabilityTarget{{ID: name}}
	case **zerolog.Logger:
		logger := zerolog.Nop()
		*value = &logger
	case **agentshost.ConfigFingerprint:
		*value = &agentshost.ConfigFingerprint{Hash: name}
	default:
		switch field.Kind() {
		case reflect.Bool:
			field.SetBool(true)
		case reflect.String:
			field.SetString(name)
		case reflect.Int, reflect.Int8, reflect.Int64:
			field.SetInt(3)
		default:
			t.Fatalf("give Config.%s a test value", name)
		}
	}
}

func TestWindowsServiceModulesGetEveryAgentSetting(t *testing.T) {
	build := func(cfg Config, windowsService bool) []any {
		deps := moduleConfigDeps{windowsService: windowsService}
		return []any{hostModuleConfig(cfg, deps), dockerModuleConfig(cfg, deps), kubernetesModuleConfig(cfg, deps)}
	}

	// These settings are used by the runtime itself, not by a module. A new
	// Config field must reach a module or be listed here with the reason.
	notModuleSettings := map[string]string{
		"AgentIDFile":              "read and written before the modules start",
		"ObserversFile":            "already loaded into Observers",
		"LogFile":                  "opened by the shared logger",
		"Logger":                   "passed to the modules separately",
		"EnableHost":               "decides if the module starts",
		"EnableDocker":             "decides if the module starts",
		"EnableKubernetes":         "decides if the module starts",
		"DockerConfigured":         "decides if Docker is detected",
		"DockerExplicitlyDisabled": "decides if remote settings may start Docker",
		"HealthAddr":               "used by the health server",
		"SelfTest":                 "exits before the modules start",
		"ValidateURLOnly":          "exits before the modules start",
		"EnableProxmox":            "left out on Windows",
		"Enroll":                   "left out of the Windows service",
	}
	var full Config
	configType := reflect.TypeOf(full)
	for i := range configType.NumField() {
		name := configType.Field(i).Name
		var cfg Config
		fillConfigField(t, reflect.ValueOf(&cfg).Elem().Field(i), name)
		fillConfigField(t, reflect.ValueOf(&full).Elem().Field(i), name)
		reached := !reflect.DeepEqual(build(cfg, true), build(Config{}, true))
		if _, listed := notModuleSettings[name]; reached == listed {
			t.Errorf("Config.%s reaches a Windows service module = %t, want %t", name, reached, !listed)
		}
	}

	// Apart from these, the service must match the foreground runtime.
	wantDifferent := map[string]bool{
		"hostagent.Config.EnableProxmox":        true,
		"hostagent.Config.Enroll":               true,
		"dockeragent.Config.CollectDiskMetrics": true,
	}
	service, foreground := build(full, true), build(full, false)
	for i := range service {
		got, want := reflect.ValueOf(service[i]), reflect.ValueOf(foreground[i])
		for f := range got.NumField() {
			if !got.Type().Field(f).IsExported() {
				continue
			}
			name := got.Type().String() + "." + got.Type().Field(f).Name
			different := !reflect.DeepEqual(got.Field(f).Interface(), want.Field(f).Interface())
			if different != wantDifferent[name] {
				t.Errorf("%s differs from the foreground runtime = %t, want %t", name, different, wantDifferent[name])
			}
		}
	}
}

func TestWindowsServiceKeepsLocalCommandChoice(t *testing.T) {
	deps := moduleConfigDeps{windowsService: true}
	if hostModuleConfig(Config{}, deps).EnableCommands {
		t.Fatal("commands must stay off unless they were enabled")
	}
	allowed := Config{EnableCommands: true, CommandAuthorityProfile: hostagent.CommandAuthorityCommandCapable}
	if !hostModuleConfig(allowed, deps).EnableCommands {
		t.Fatal("commands enabled locally must reach the host module")
	}
	monitoringOnly := Config{CommandAuthorityProfile: hostagent.CommandAuthorityMonitoringOnly}
	enable := true
	if applyInitialRemoteCommandAuthority(&monitoringOnly, &enable) {
		t.Fatal("a monitoring-only agent must refuse commands from the server")
	}
	hostCfg := hostModuleConfig(monitoringOnly, deps)
	if hostCfg.EnableCommands || hostCfg.CommandAuthorityProfile != hostagent.CommandAuthorityMonitoringOnly {
		t.Fatalf("monitoring-only host config = %t, %q", hostCfg.EnableCommands, hostCfg.CommandAuthorityProfile)
	}
	if !dockerModuleConfig(monitoringOnly, deps).MonitoringOnly {
		t.Fatal("a monitoring-only agent must keep its Docker module monitoring-only")
	}
}

// Windows restarts the service only when its final status carries an exit code.
// Execute's own Stopped status cannot, so a failing exit must not send one.
func TestWindowsServiceFailuresAreNotReportedAsCleanStops(t *testing.T) {
	source, err := os.ReadFile("service_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	normalized := strings.Join(strings.Fields(string(source)), " ")
	if !strings.Contains(normalized, "return true, 1") {
		t.Fatal("no failing exit found")
	}
	if strings.Contains(normalized, "changes <- svc.Status{State: svc.Stopped} return true, 1") {
		t.Fatal("a failed Windows service reports a clean stop first, so Windows does not restart it")
	}
}

func TestRunSharesPrivilegeHelperStatusAcrossHostAndDocker(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read pulse-agent main.go: %v", err)
	}
	text := string(source)
	required := []string{
		`privilegeHelperStatus = hostagent.NewPrivilegeHelperStatus()`,
		`PrivilegeHelperStatus:`,
		`HelperOperationStatus:`,
	}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Fatalf("expected unified runtime to include shared helper status wiring %q", want)
		}
	}
}

func TestRun_KubeRetry(t *testing.T) {
	origKube := newKubeAgent
	defer func() { newKubeAgent = origKube }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	retrySucceeded := make(chan struct{})

	// First call fails, second succeeds
	var calls atomic.Int32
	newKubeAgent = func(cfg kubernetesagent.Config) (Runnable, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("not available yet")
		}
		close(retrySucceeded)
		return &mockRunnable{started: make(chan struct{})}, nil
	}

	// Speed up retry
	origInitial := retryInitialDelay
	retryInitialDelay = 1 * time.Millisecond
	defer func() { retryInitialDelay = origInitial }()

	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	stateDir := t.TempDir()
	errCh := make(chan error)
	go func() {
		// Only enable kubernetes
		errCh <- run(ctx, []string{"-state-dir", stateDir, "-token", "T", "-url", server.URL, "-enable-kubernetes=true", "-enable-host=false", "-enable-docker=false"}, func(s string) string { return "" })
	}()

	select {
	case <-retrySucceeded:
		cancel()
	case err := <-errCh:
		t.Fatalf("run returned before Kubernetes retry succeeded: %v", err)
	case <-ctx.Done():
		t.Fatalf("Kubernetes retry did not succeed: %v", ctx.Err())
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("expected nil error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for run to stop")
	}

	if got := calls.Load(); got != 2 {
		t.Errorf("newKubeAgent calls = %d, want 2", got)
	}
}

func TestRetryLogEvent_LevelThrottling(t *testing.T) {
	// Ensure debug events are not filtered by the global level
	prev := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	t.Cleanup(func() { zerolog.SetGlobalLevel(prev) })

	tests := []struct {
		attempt   int
		wantLevel string
	}{
		{1, "warn"},
		{5, "warn"},
		{10, "warn"},
		{11, "info"},
		{25, "info"},
		{50, "info"},
		{51, "debug"},
		{100, "debug"},
	}

	for _, tt := range tests {
		var buf strings.Builder
		logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
		event := retryLogEvent(&logger, tt.attempt)
		event.Msg("test")

		output := buf.String()
		if !strings.Contains(output, `"level":"`+tt.wantLevel+`"`) {
			t.Errorf("attempt %d: expected level %q in output, got: %s", tt.attempt, tt.wantLevel, output)
		}
	}
}

func TestApplyRemoteSettingsPreservesFractionalSeconds(t *testing.T) {
	t.Parallel()
	logger := zerolog.Nop()
	cfg := &Config{}
	applyRemoteSettings(cfg, map[string]interface{}{"interval": 0.25}, &logger)
	if cfg.Interval != 250*time.Millisecond {
		t.Fatalf("interval = %s, want 250ms", cfg.Interval)
	}
}

func TestAgentIDFilePersistence(t *testing.T) {
	t.Parallel()
	t.Run("read returns empty when path is empty", func(t *testing.T) {
		id, err := readAgentIDFile("")
		if err != nil {
			t.Fatalf("expected no error for empty path, got %v", err)
		}
		if id != "" {
			t.Errorf("expected empty id, got %q", id)
		}
	})

	t.Run("read returns fs.ErrNotExist for missing file", func(t *testing.T) {
		dir := t.TempDir()
		_, err := readAgentIDFile(filepath.Join(dir, "missing"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("expected fs.ErrNotExist, got %v", err)
		}
	})

	t.Run("write then read round-trips the ID", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "subdir", "agent-id")
		const id = "1234abcd-5678-90ef-1234-567890abcdef"

		if err := writeAgentIDFile(path, id); err != nil {
			t.Fatalf("write failed: %v", err)
		}

		got, err := readAgentIDFile(path)
		if err != nil {
			t.Fatalf("read failed: %v", err)
		}
		if got != id {
			t.Errorf("round-trip mismatch: got %q, want %q", got, id)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode != 0o600 {
			t.Errorf("file permissions = %v, want 0600", mode)
		}
	})

	t.Run("read trims whitespace", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "agent-id")
		if err := os.WriteFile(path, []byte("  abc-123  \n\n"), 0o600); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		got, err := readAgentIDFile(path)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if got != "abc-123" {
			t.Errorf("expected trimmed value, got %q", got)
		}
	})

	t.Run("write is a no-op when path is empty or id is empty", func(t *testing.T) {
		if err := writeAgentIDFile("", "some-id"); err != nil {
			t.Errorf("expected no-op for empty path, got %v", err)
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "agent-id")
		if err := writeAgentIDFile(path, ""); err != nil {
			t.Errorf("expected no-op for empty id, got %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("expected file not to be created, got err=%v", err)
		}
	})
}

func TestSecureAgentStateDir(t *testing.T) {
	t.Parallel()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := secureAgentStateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); runtime.GOOS != "windows" && got != 0700 {
		t.Fatalf("state directory mode = %o, want 700", got)
	}
}

type stubTypedContainerUpdater struct {
	calls              int
	preflightCalls     int
	lifecycleInspects  int
	lifecycleMutations int
}

type capabilityDockerAgent struct {
	stubTypedContainerUpdater
	actions bool
}

func (*capabilityDockerAgent) Run(context.Context) error { return nil }
func (*capabilityDockerAgent) Close() error              { return nil }
func (a *capabilityDockerAgent) ContainerActionsAvailable() bool {
	return a.actions
}

func (s *stubTypedContainerUpdater) TypedContainerUpdatePreflight(context.Context, string, string, string) error {
	s.preflightCalls++
	return nil
}

func (s *stubTypedContainerUpdater) TypedContainerUpdate(context.Context, string, string, string, func(string)) (agentexec.DockerContainerUpdateOutcome, error) {
	s.calls++
	return agentexec.DockerContainerUpdateOutcome{Success: true}, nil
}

func (s *stubTypedContainerUpdater) InspectDockerContainerLifecycle(context.Context, string, string) (agentexec.DockerContainerLifecycleSnapshot, error) {
	s.lifecycleInspects++
	return agentexec.DockerContainerLifecycleSnapshot{ContainerID: strings.Repeat("a", 64), State: "running", Running: true}, nil
}

func (s *stubTypedContainerUpdater) MutateDockerContainerLifecycle(context.Context, string, string, string) error {
	s.lifecycleMutations++
	return nil
}

func TestLateBoundDockerUpdaterBridgesModuleWhenItComesUp(t *testing.T) {
	t.Parallel()
	bridge := &lateBoundDockerUpdater{}
	containerID := strings.Repeat("a", 12)
	expectedImageDigest := "sha256:" + strings.Repeat("1", 64)

	if err := bridge.TypedContainerUpdatePreflight(context.Background(), "docker", containerID, expectedImageDigest); err == nil {
		t.Fatal("bridge without a docker module accepted a preflight")
	} else if got := agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed); got != agentexec.ActionRefusalCapabilityUnavailable {
		t.Fatalf("bridge without a docker module refusal = %q, want %q", got, agentexec.ActionRefusalCapabilityUnavailable)
	}
	if _, err := bridge.TypedContainerUpdate(context.Background(), "docker", containerID, expectedImageDigest, nil); err == nil {
		t.Fatal("bridge without a docker module accepted an update")
	}

	bridge.set(struct{}{}) // non-implementing candidates must not install
	if err := bridge.TypedContainerUpdatePreflight(context.Background(), "docker", containerID, expectedImageDigest); err == nil {
		t.Fatal("bridge accepted a preflight after a non-implementing candidate was offered")
	}
	if _, err := bridge.TypedContainerUpdate(context.Background(), "docker", containerID, expectedImageDigest, nil); err == nil {
		t.Fatal("bridge accepted an update after a non-implementing candidate was offered")
	}

	stub := &stubTypedContainerUpdater{}
	bridge.set(stub)
	if err := bridge.TypedContainerUpdatePreflight(context.Background(), "docker", containerID, expectedImageDigest); err != nil {
		t.Fatalf("bridge preflight with an installed module refused: %v", err)
	}
	if stub.preflightCalls != 1 {
		t.Fatalf("expected one delegated preflight call, got %d", stub.preflightCalls)
	}
	if _, err := bridge.TypedContainerUpdate(context.Background(), "docker", containerID, expectedImageDigest, nil); err != nil {
		t.Fatalf("bridge with an installed module refused: %v", err)
	}
	if stub.calls != 1 {
		t.Fatalf("expected one delegated call, got %d", stub.calls)
	}
	if _, err := bridge.InspectDockerContainerLifecycle(context.Background(), "docker", strings.Repeat("a", 64)); err != nil {
		t.Fatalf("bridge lifecycle inspect refused: %v", err)
	}
	if err := bridge.MutateDockerContainerLifecycle(context.Background(), "docker", "restart", strings.Repeat("a", 64)); err != nil {
		t.Fatalf("bridge lifecycle mutation refused: %v", err)
	}
	if stub.lifecycleInspects != 1 || stub.lifecycleMutations != 1 {
		t.Fatalf("lifecycle calls = inspect %d mutate %d", stub.lifecycleInspects, stub.lifecycleMutations)
	}
}

func TestBindDockerActionBridgeRejectsSummaryOnlyModule(t *testing.T) {
	t.Parallel()
	bridge := &lateBoundDockerUpdater{}
	summaryOnly := &capabilityDockerAgent{actions: false}
	bindDockerActionBridge(bridge, summaryOnly)
	if _, err := bridge.TypedContainerUpdate(context.Background(), "docker", strings.Repeat("a", 12), "sha256:"+strings.Repeat("1", 64), nil); err == nil {
		t.Fatal("summary-only module was granted container update authority")
	}

	direct := &capabilityDockerAgent{actions: true}
	bindDockerActionBridge(bridge, direct)
	if _, err := bridge.TypedContainerUpdate(context.Background(), "docker", strings.Repeat("a", 12), "sha256:"+strings.Repeat("1", 64), nil); err != nil {
		t.Fatalf("direct runtime module was not bridged: %v", err)
	}
}

func TestDockerAgentImplementsTypedContainerUpdater(t *testing.T) {
	t.Parallel()
	// The bridge installs by structural assertion; if the Docker module's
	// method signature drifts, updates silently refuse at runtime. Pin it.
	var _ hostagent.DockerContainerUpdater = (*dockeragent.Agent)(nil)
	var _ hostagent.DockerContainerLifecycleOperator = (*dockeragent.Agent)(nil)
}

func TestAllowPlaintextHTTPFlagParsesAndDefaultsClosed(t *testing.T) {
	t.Parallel()
	t.Cleanup(func() { securityutil.SetOperatorPlaintextHTTPConsent(false) })

	cfg, err := loadConfig([]string{"--url", "http://192.168.1.10:7655", "--token", "t"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowPlaintextHTTP {
		t.Fatal("plaintext override must default to false")
	}

	cfg, err = loadConfig([]string{"--url", "http://192.168.1.10:7655", "--token", "t", "--allow-plaintext-http"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AllowPlaintextHTTP {
		t.Fatal("--allow-plaintext-http flag was not applied")
	}

	cfg, err = loadConfig([]string{"--url", "http://192.168.1.10:7655", "--token", "t"}, func(key string) string {
		if key == "PULSE_AGENT_ALLOW_PLAINTEXT_HTTP" {
			return "true"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AllowPlaintextHTTP {
		t.Fatal("PULSE_AGENT_ALLOW_PLAINTEXT_HTTP env was not applied")
	}
}

func TestApplyRemoteSettingsCarriesAvailabilityAssignmentsToStartup(t *testing.T) {
	t.Parallel()
	logger := zerolog.New(io.Discard)
	cfg := &Config{}

	applyRemoteSettings(cfg, map[string]interface{}{
		"availabilityTargets": []interface{}{
			map[string]interface{}{
				"id":                  "remote-a",
				"address":             "a.local",
				"protocol":            "icmp",
				"enabled":             true,
				"pollIntervalSeconds": float64(30),
			},
		},
	}, &logger)

	if len(cfg.AvailabilityTargets) != 1 {
		t.Fatalf("availability targets = %+v, want the assignment applied at boot", cfg.AvailabilityTargets)
	}
	if cfg.AvailabilityTargets[0].ID != "remote-a" {
		t.Fatalf("availability target = %+v", cfg.AvailabilityTargets[0])
	}

	applyRemoteSettings(cfg, map[string]interface{}{
		"availabilityTargets": "not-a-list",
	}, &logger)

	if len(cfg.AvailabilityTargets) != 1 {
		t.Fatalf("availability targets = %+v, want an unreadable payload ignored", cfg.AvailabilityTargets)
	}
}

func TestWireUpdaterHooksNudgesUpdaterOnNewerAckVersion(t *testing.T) {
	t.Parallel()

	hits := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"9.9.9"}`))
	}))
	defer srv.Close()

	updater := newUpdater(agentupdate.Config{
		CurrentVersion: "1.0.0",
		PulseURL:       srv.URL,
		// Keep the built-in initial check out of the way so the only thing
		// that can reach the server inside the assertion window is the nudge.
		InitialCheckDelay: time.Hour,
		CheckInterval:     time.Hour,
	})

	var hostCfg hostagent.Config
	wireUpdaterHooks(&hostCfg, updater)
	if hostCfg.UpdateStatus == nil {
		t.Fatal("UpdateStatus hook not wired")
	}
	if hostCfg.OnServerVersion == nil {
		t.Fatal("OnServerVersion hook not wired")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		updater.RunLoop(ctx)
	}()

	// Simulate what the host module does when a report ack carries a newer
	// server version. The wired updater must check for updates immediately.
	hostCfg.OnServerVersion("9.9.9")

	select {
	case path := <-hits:
		if !strings.Contains(path, "/api/agent/version") {
			t.Fatalf("first updater request hit %q, want the version check endpoint", path)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ack-carried server version did not trigger an immediate update check")
	}

	cancel()
	<-done
}

func TestLoadConfigRegistryCredentialOptOut(t *testing.T) {
	t.Parallel()
	t.Run("default keeps host credential reads enabled", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-token", "test-token"}, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DisableRegistryCredentials {
			t.Error("expected registry credential reads enabled by default")
		}
	})

	t.Run("env opt-out", func(t *testing.T) {
		env := map[string]string{
			"PULSE_TOKEN":                        "test-token",
			"PULSE_DISABLE_REGISTRY_CREDENTIALS": "true",
		}
		cfg, err := loadConfig([]string{}, func(s string) string { return env[s] })
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DisableRegistryCredentials {
			t.Error("expected PULSE_DISABLE_REGISTRY_CREDENTIALS to disable credential reads")
		}
	})

	t.Run("flag opt-out", func(t *testing.T) {
		cfg, err := loadConfig([]string{"-token", "test-token", "-disable-registry-credentials"}, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DisableRegistryCredentials {
			t.Error("expected --disable-registry-credentials to disable credential reads")
		}
	})
}

// Failure logs carry log text off the host, so they are off unless the
// operator turns them on with the flag or its environment variable.
func TestLoadConfigFailureLogsAreOptIn(t *testing.T) {
	t.Parallel()
	cfg, err := loadConfig([]string{"-token", "test-token"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnableFailureLogs {
		t.Fatal("failure logs are on by default")
	}

	env := map[string]string{"PULSE_TOKEN": "test-token", "PULSE_ENABLE_FAILURE_LOGS": "true"}
	cfg, err = loadConfig([]string{}, func(s string) string { return env[s] })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EnableFailureLogs {
		t.Fatal("PULSE_ENABLE_FAILURE_LOGS did not turn failure logs on")
	}

	cfg, err = loadConfig([]string{"-token", "test-token", "-enable-failure-logs"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EnableFailureLogs {
		t.Fatal("--enable-failure-logs did not turn failure logs on")
	}
}

func TestLoadConfigProxmoxBackupsFromPBSIsOptIn(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  string
		want bool
	}{
		{name: "default", want: false},
		{name: "environment", env: "true", want: true},
		{name: "flag", args: []string{"-proxmox-backups-from-pbs"}, want: true},
		{name: "flag wins over environment", args: []string{"-proxmox-backups-from-pbs=false"}, env: "true", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"PULSE_TOKEN": "test-token", "PULSE_PROXMOX_BACKUPS_FROM_PBS": tc.env}
			cfg, err := loadConfig(tc.args, func(key string) string { return env[key] })
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ProxmoxBackupsFromPBS != tc.want {
				t.Fatalf("ProxmoxBackupsFromPBS = %v, want %v", cfg.ProxmoxBackupsFromPBS, tc.want)
			}
		})
	}
}

// Exercise the real startup, filesystem and verified TLS config transport, but
// never start collectors, commands or updates on the test host.
type identityWriteFixture struct {
	stateDir string
	caPath   string
	server   *httptest.Server
	mu       sync.Mutex
	requests [][2]string
	files    map[string]string
	start    func(string, string, bool) (*identityStartupEvidence, error)
}

func newIdentityWriteFixture(t *testing.T) *identityWriteFixture {
	t.Helper()
	stateDir := t.TempDir()
	f := &identityWriteFixture{stateDir: stateDir}
	f.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, [2]string{r.URL.Path, r.Header.Get("X-API-Token")})
		f.mu.Unlock()
		if r.URL.Path == "/api/agents/agent/lookup" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"config":{}}`)
	}))
	t.Cleanup(f.server.Close)
	f.caPath = filepath.Join(f.stateDir, "saved-ca.pem")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw})
	f.files = map[string]string{"saved-ca.pem": string(ca), "token": "synthetic-manual\n", "runtime.token": "synthetic-runtime\n", "connection.env": "synthetic-connection-marker\n"}
	for name, data := range f.files {
		if err := os.WriteFile(filepath.Join(f.stateDir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.start = func(path, selector string, enroll bool) (*identityStartupEvidence, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		evidence := spyIdentityStartup(t, cancel)
		env := func(key string) string {
			if selector == "environment" && key == "PULSE_AGENT_ID" {
				return "synthetic-selected-id"
			}
			return ""
		}
		var err error
		// Keep the literal, locally owned temporary state visible to the
		// existing source guard; neither path borrows real service state.
		if selector == "flag" {
			err = run(ctx, []string{"--url", f.server.URL, "--state-dir", stateDir, "--token", "synthetic-primary-token",
				"--agent-id-file", path, "--agent-id", "synthetic-selected-id", "--hostname", "synthetic-identity-host", "--cacert", f.caPath,
				fmt.Sprintf("--enroll=%t", enroll), "--enable-host", "--enable-docker", "--enable-kubernetes", "--disable-auto-update", "--health-addr", "", "--command-authority", "monitoring-only"}, env)
		} else {
			err = run(ctx, []string{"--url", f.server.URL, "--state-dir", stateDir, "--token", "synthetic-primary-token",
				"--agent-id-file", path, "--hostname", "synthetic-identity-host", "--cacert", f.caPath,
				fmt.Sprintf("--enroll=%t", enroll), "--enable-host", "--enable-docker", "--enable-kubernetes", "--disable-auto-update", "--health-addr", "", "--command-authority", "monitoring-only"}, env)
		}
		return evidence, err
	}
	return f
}

func (f *identityWriteFixture) assertSavedState(t *testing.T) {
	t.Helper()
	for name, want := range f.files {
		path := filepath.Join(f.stateDir, name)
		data, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || string(data) != want || statErr != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatalf("startup changed saved %s", name)
		}
	}
}

func (f *identityWriteFixture) assertConsumers(t *testing.T, evidence *identityStartupEvidence, selector string) string {
	t.Helper()
	id := evidence.host.AgentID
	if id == "" || selector != "derived" && id != "synthetic-selected-id" || evidence.docker.AgentID != id || evidence.kube.AgentID != id || fmt.Sprint(evidence.calls) != "[service updater host docker kubernetes]" {
		t.Fatalf("startup consumers lost the selected identity: %v", evidence.calls)
	}
	if evidence.host.APIToken != "synthetic-primary-token" || evidence.docker.APIToken != "synthetic-primary-token" || evidence.kube.APIToken != "synthetic-primary-token" || evidence.updater.APIToken != "synthetic-primary-token" || evidence.host.EnableCommands || evidence.host.CommandAuthorityProfile != hostagent.CommandAuthorityMonitoringOnly || evidence.host.InsecureSkipVerify || evidence.docker.InsecureSkipVerify || evidence.kube.InsecureSkipVerify || evidence.updater.InsecureSkipVerify {
		t.Fatal("startup changed credential, TLS verification or command ceilings")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 2 || f.requests[0] != [2]string{"/api/agents/agent/lookup", "synthetic-primary-token"} || f.requests[1] != [2]string{"/api/agents/agent/" + id + "/config", "synthetic-primary-token"} {
		t.Fatal("remote configuration did not use the same selected identity and credential")
	}
	return id
}

// Obstruct replacement without making the file unreadable. On Windows a
// read-only destination blocks rename; Unix requires an unwritable parent.
func blockIdentityReplacement(t *testing.T, path string) func() {
	t.Helper()
	restore := func() { _ = os.Chmod(filepath.Dir(path), 0700) }
	if runtime.GOOS == "windows" {
		if err := os.Chmod(path, 0400); err != nil {
			t.Fatal(err)
		}
		restore = func() { _ = os.Chmod(path, 0600) }
	} else {
		if os.Geteuid() == 0 {
			t.Skip("Unix write obstruction requires an ordinary service user")
		}
		if err := os.Chmod(filepath.Dir(path), 0500); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(restore)
	if err := writeAgentIDFile(path, "synthetic-obstruction-probe"); err == nil {
		t.Fatal("fixture did not obstruct identity replacement")
	}
	return restore
}

// Explicit launch configuration remains authoritative even if its optional ID
// save fails. A stale file is not allowed to override flag/environment selection.
func TestRunConfiguredAgentIDSaveFailureStillReachesConsumers(t *testing.T) {
	for _, selector := range []string{"flag", "environment"} {
		for _, shape := range []string{"default-directory", "selected-directory", "non-directory-parent", "write-blocked"} {
			t.Run(selector+"/"+shape, func(t *testing.T) {
				f := newIdentityWriteFixture(t)
				path := filepath.Join(t.TempDir(), "agent-id")
				selected := path
				if shape == "default-directory" {
					path, selected = filepath.Join(f.stateDir, "agent-id"), ""
				}
				markerPath, marker := path, "synthetic-original-id\n"
				var repair func()
				switch shape {
				case "default-directory", "selected-directory":
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					markerPath = filepath.Join(path, "keep")
					repair = func() {
						if err := os.Rename(path, path+".retained"); err != nil {
							t.Fatal(err)
						}
					}
				case "non-directory-parent":
					path, selected = filepath.Join(markerPath, "agent-id"), filepath.Join(markerPath, "agent-id")
					repair = func() {
						if err := os.Rename(markerPath, markerPath+".retained"); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := os.WriteFile(markerPath, []byte(marker), 0600); err != nil {
					t.Fatal(err)
				}
				if shape == "write-blocked" {
					repair = blockIdentityReplacement(t, path)
				}
				before, err := os.Stat(markerPath)
				if err != nil {
					t.Fatal(err)
				}
				evidence, err := f.start(selected, selector, false)
				if err != nil {
					t.Fatalf("configured identity unnecessarily stopped monitoring: %v", err)
				}
				id := f.assertConsumers(t, evidence, selector)
				after, err := os.Stat(markerPath)
				data, readErr := os.ReadFile(markerPath)
				if err != nil || readErr != nil || string(data) != marker || !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Fatal("failed optional save replaced saved identity state or its attributes")
				}
				f.assertSavedState(t)
				// Restoring only this owned obstruction enables the existing
				// best-effort save; it must not change the configured identity.
				repair()
				f.mu.Lock()
				f.requests = nil
				f.mu.Unlock()
				evidence, err = f.start(selected, selector, false)
				if err != nil || f.assertConsumers(t, evidence, selector) != id {
					t.Fatalf("configured identity changed after restoring writable storage: %v", err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != id+"\n" {
					t.Fatal("writable optional destination did not save the configured identity")
				}
				if temporary, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".agent-id-*")); len(temporary) != 0 {
					t.Fatal("optional save left temporary state")
				}
				f.assertSavedState(t)
			})
		}
	}
}

// Model a confined launch with no saved identity and no creatable state directory.
// No mount or privilege is required to keep a configured cluster ID across starts.
func TestRunConfiguredAgentIDWithoutSavedStateStillReachesConsumers(t *testing.T) {
	for _, selector := range []string{"flag", "environment", "flag-over-environment"} {
		for _, shape := range []string{"non-directory-parent", "unwritable-parent"} {
			t.Run(selector+"/"+shape, func(t *testing.T) {
				f := newIdentityWriteFixture(t)
				parent := filepath.Join(t.TempDir(), "parent")
				stateDir := filepath.Join(parent, "state")
				const marker = "synthetic-parent-marker"
				if shape == "non-directory-parent" {
					if err := os.WriteFile(parent, []byte(marker), 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					if runtime.GOOS == "windows" || os.Geteuid() == 0 {
						t.Skip("unwritable parent requires an ordinary Unix service user")
					}
					if err := os.Mkdir(parent, 0500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
				}
				before, err := os.Stat(parent)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeAgentIDFile(filepath.Join(stateDir, "agent-id"), "synthetic-probe"); err == nil {
					t.Fatal("fixture did not prevent state creation")
				}
				for attempt := 0; attempt < 2; attempt++ {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					evidence := spyIdentityStartup(t, cancel)
					env := func(key string) string {
						if key == "PULSE_AGENT_ID" {
							if selector == "environment" {
								return "  synthetic-selected-id\t"
							}
							if selector == "flag-over-environment" {
								return "synthetic-shadowed-environment-id"
							}
						}
						return ""
					}
					if selector == "environment" {
						err = run(ctx, []string{"--url", f.server.URL, "--state-dir", stateDir, "--token", "synthetic-primary-token",
							"--hostname", "synthetic-identity-host", "--cacert", f.caPath,
							"--enable-host", "--enable-docker", "--enable-kubernetes", "--disable-auto-update", "--health-addr", "", "--command-authority", "monitoring-only"}, env)
					} else {
						err = run(ctx, []string{"--url", f.server.URL, "--state-dir", stateDir, "--token", "synthetic-primary-token",
							"--agent-id", "  synthetic-selected-id\t", "--hostname", "synthetic-identity-host", "--cacert", f.caPath,
							"--enable-host", "--enable-docker", "--enable-kubernetes", "--disable-auto-update", "--health-addr", "", "--command-authority", "monitoring-only"}, env)
					}
					if err != nil {
						t.Fatalf("configured identity with no saved state stopped attempt %d: %v", attempt, err)
					}
					f.assertConsumers(t, evidence, selector)
					f.mu.Lock()
					f.requests = nil
					f.mu.Unlock()
					if _, err := os.Stat(stateDir); err == nil {
						t.Fatal("startup created state despite its obstruction")
					}
					after, err := os.Stat(parent)
					if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
						t.Fatal("startup modified the state parent's attributes or identity")
					}
					if shape == "non-directory-parent" {
						if got, err := os.ReadFile(parent); err != nil || string(got) != marker {
							t.Fatal("startup changed obstructing state")
						}
					}
					f.assertSavedState(t)
				}
			})
		}
	}
}

func TestRunDerivedAgentIDRequiresPersistence(t *testing.T) {
	for _, shape := range []string{"missing", "empty", "whitespace"} {
		for _, enroll := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/enroll-%t", shape, enroll), func(t *testing.T) {
				f := newIdentityWriteFixture(t)
				path := filepath.Join(t.TempDir(), "agent-id")
				marker := ""
				if shape == "whitespace" {
					marker = " \n\t"
				}
				if shape == "missing" {
					if runtime.GOOS == "windows" {
						t.Skip("missing file write obstruction requires Unix directory permissions")
					}
				} else if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
					t.Fatal(err)
				}
				repair := blockIdentityReplacement(t, path)
				before, err := os.Stat(filepath.Dir(path))
				if err != nil {
					t.Fatal(err)
				}
				evidence, err := f.start(path, "derived", enroll)
				if err == nil || !strings.Contains(err.Error(), "cannot confirm saved agent ID before startup") || !strings.Contains(err.Error(), "writable") || !strings.Contains(err.Error(), "preserve existing state") {
					t.Errorf("unsaved derived identity did not stop with recovery guidance: %v", err)
				}
				for _, private := range []string{path, f.stateDir, "synthetic-"} {
					if strings.Contains(fmt.Sprint(err), private) {
						t.Error("identity-save diagnostic disclosed private input")
					}
				}
				f.mu.Lock()
				requests := len(f.requests)
				f.mu.Unlock()
				if requests != 0 || len(evidence.calls) != 0 {
					t.Errorf("unsaved derived identity reached enrollment/authenticated consumers: requests=%d constructors=%v", requests, evidence.calls)
				}
				after, err := os.Stat(filepath.Dir(path))
				if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Fatal("failed save changed the destination parent's attributes")
				}
				if shape == "missing" {
					if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("failed save created a derived identity")
					}
				} else if data, err := os.ReadFile(path); err != nil || string(data) != marker {
					t.Fatal("failed save replaced existing identity state")
				}
				f.assertSavedState(t)
				repair()
				evidence, err = f.start(path, "derived", false)
				if err != nil {
					t.Fatalf("derived identity did not recover after restoring writable storage: %v", err)
				}
				id := f.assertConsumers(t, evidence, "derived")
				if data, err := os.ReadFile(path); err != nil || string(data) != id+"\n" {
					t.Fatal("recovered derived identity does not survive restart")
				}
				if temporary, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".agent-id-*")); len(temporary) != 0 {
					t.Fatal("identity save left temporary state")
				}
				f.assertSavedState(t)
			})
		}
	}
}

func TestRunMatchingReadOnlyAgentIDStillReachesConsumers(t *testing.T) {
	for _, selector := range []string{"flag", "environment", "saved"} {
		for _, marker := range []string{"synthetic-selected-id\n", " \n synthetic-selected-id\t\n"} {
			t.Run(fmt.Sprintf("%s/whitespace-%t", selector, strings.HasPrefix(marker, " ")), func(t *testing.T) {
				f := newIdentityWriteFixture(t)
				path := filepath.Join(t.TempDir(), "agent-id")
				if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
					t.Fatal(err)
				}
				blockIdentityReplacement(t, path)
				before, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				evidence, err := f.start(path, selector, false)
				if err != nil {
					t.Fatalf("matching saved identity unnecessarily stopped monitoring: %v", err)
				}
				f.assertConsumers(t, evidence, selector)
				after, err := os.Stat(path)
				data, readErr := os.ReadFile(path)
				if err != nil || readErr != nil || string(data) != marker || !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Fatal("startup modified the confirmed read-only identity or its attributes")
				}
				if temporary, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".agent-id-*")); len(temporary) != 0 {
					t.Fatal("failed refresh left temporary state")
				}
				f.assertSavedState(t)
			})
		}
	}
}
