//go:build !windows

package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type commandCall struct {
	name string
	args []string
}

func newCommandCall(name string, args ...string) commandCall {
	return commandCall{name: name, args: append([]string(nil), args...)}
}

func commandCallIndex(calls []commandCall, name string, args ...string) int {
	for i, call := range calls {
		if call.name != name || len(call.args) != len(args) {
			continue
		}
		matches := true
		for j := range args {
			if call.args[j] != args[j] {
				matches = false
				break
			}
		}
		if matches {
			return i
		}
	}
	return -1
}

func hasCommandCall(calls []commandCall, name string, args ...string) bool {
	return commandCallIndex(calls, name, args...) >= 0
}

func canonicalSetupScriptCommand(expectedScriptURL string, setupToken string) string {
	return fmt.Sprintf(
		`curl -fsSL '%s' | { if [ "$(id -u)" -eq 0 ]; then PULSE_SETUP_TOKEN='%s' bash; elif command -v sudo >/dev/null 2>&1; then sudo env PULSE_SETUP_TOKEN='%s' bash; else echo "Root privileges required. Run as root (su -) and retry." >&2; exit 1; fi; }`,
		expectedScriptURL,
		setupToken,
		setupToken,
	)
}

func canonicalSetupScriptCommandWithoutEnv(expectedScriptURL string) string {
	return fmt.Sprintf(
		`curl -fsSL '%s' | { if [ "$(id -u)" -eq 0 ]; then bash; elif command -v sudo >/dev/null 2>&1; then sudo bash; else echo "Root privileges required. Run as root (su -) and retry." >&2; exit 1; fi; }`,
		expectedScriptURL,
	)
}

func canonicalSetupScriptURLResponseJSON(baseURL string, ptype string, host string, setupToken string) string {
	setupURL := fmt.Sprintf(
		"%s/api/setup-script?host=%s&pulse_url=%s&type=%s",
		baseURL,
		url.QueryEscape(host),
		url.QueryEscape(baseURL),
		url.QueryEscape(ptype),
	)
	downloadURL := fmt.Sprintf(
		"%s/api/setup-script?host=%s&pulse_url=%s&setup_token=%s&type=%s",
		baseURL,
		url.QueryEscape(host),
		url.QueryEscape(baseURL),
		url.QueryEscape(setupToken),
		url.QueryEscape(ptype),
	)
	commandWithEnv := canonicalSetupScriptCommand(setupURL, setupToken)
	commandWithoutEnv := canonicalSetupScriptCommandWithoutEnv(setupURL)
	return fmt.Sprintf(
		`{"type":"%s","host":"%s","url":"%s","downloadURL":"%s","scriptFileName":"pulse-setup-%s.sh","command":%q,"commandWithEnv":%q,"commandWithoutEnv":%q,"setupToken":"%s","tokenHint":"%s…%s","expires":1900000000}`,
		ptype,
		host,
		setupURL,
		downloadURL,
		ptype,
		commandWithEnv,
		commandWithEnv,
		commandWithoutEnv,
		setupToken,
		setupToken[:3],
		setupToken[len(setupToken)-3:],
	)
}

func TestProxmoxSetupNormalizePulseURL_AllowsLocalNetworkHTTP(t *testing.T) {
	got, err := normalizePulseURL("http://10.0.0.5:7655/pulse/")
	if err != nil {
		t.Fatalf("normalizePulseURL() error = %v", err)
	}
	if got != "http://10.0.0.5:7655/pulse" {
		t.Fatalf("normalizePulseURL() = %q", got)
	}
}

func TestRegisterWithPulse_Payload(t *testing.T) {
	var gotPayload autoRegisterRequest
	setupTokenRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/setup-script-url":
			setupTokenRequests++
			http.Error(w, "runtime must not request setup artifacts", http.StatusForbidden)
			return
		case "/api/auto-register":
			if gotToken := r.Header.Get("X-API-Token"); gotToken != "pulse-token" {
				t.Fatalf("X-API-Token header = %q, want runtime token", gotToken)
			}
			if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
				t.Fatalf("decode payload: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","message":"Node node-1 registered successfully at https://10.0.0.4:8006","action":"use_token","type":"pve","source":"agent","host":"https://10.0.0.4:8006","nodeId":"node-1","nodeName":"node-1","tokenId":"token-id","tokenValue":"token-value"}`))
			return
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := &ProxmoxSetup{
		logger:     zerolog.Nop(),
		httpClient: server.Client(),
		pulseURL:   server.URL,
		apiToken:   "pulse-token",
		hostname:   "node-1",
	}

	resp, err := p.registerWithPulse(context.Background(), proxmoxProductPVE, "https://10.0.0.4:8006", "token-id", "token-value")
	if err != nil {
		t.Fatalf("registerWithPulse failed: %v", err)
	}
	if resp.NodeName != "node-1" {
		t.Fatalf("unexpected nodeName %q", resp.NodeName)
	}

	if gotPayload.Type != proxmoxProductPVE {
		t.Fatalf("unexpected type %q", gotPayload.Type)
	}
	if gotPayload.Host != "https://10.0.0.4:8006" {
		t.Fatalf("unexpected host %q", gotPayload.Host)
	}
	if len(gotPayload.CandidateHosts) != 2 {
		t.Fatalf("unexpected candidateHosts %#v", gotPayload.CandidateHosts)
	}
	if gotPayload.CandidateHosts[0] != "https://10.0.0.4:8006" {
		t.Fatalf("unexpected primary candidateHost %q", gotPayload.CandidateHosts[0])
	}
	if gotPayload.CandidateHosts[1] != "https://node-1:8006" {
		t.Fatalf("unexpected candidateHosts %#v", gotPayload.CandidateHosts)
	}
	if gotPayload.ServerName != "node-1" {
		t.Fatalf("unexpected serverName %q", gotPayload.ServerName)
	}
	if gotPayload.AuthToken != "" {
		t.Fatalf("unexpected setup authToken %q", gotPayload.AuthToken)
	}
	if gotPayload.TokenID != "token-id" {
		t.Fatalf("unexpected tokenId %q", gotPayload.TokenID)
	}
	if gotPayload.TokenValue != "token-value" {
		t.Fatalf("unexpected tokenValue %q", gotPayload.TokenValue)
	}
	if gotPayload.Source != autoRegisterSourceAgent {
		t.Fatalf("unexpected source %q", gotPayload.Source)
	}
	if setupTokenRequests != 0 {
		t.Fatalf("setup-script-url requests = %d, want 0", setupTokenRequests)
	}
}

func TestAutoRegisterAPITokenHeader(t *testing.T) {
	if got := autoRegisterAPITokenHeader(" api-token ", "setup-token"); got != "" {
		t.Fatalf("autoRegisterAPITokenHeader()=%q, want empty when setup token is present", got)
	}
	if got := autoRegisterAPITokenHeader(" api-token ", "   "); got != "api-token" {
		t.Fatalf("autoRegisterAPITokenHeader()=%q, want %q when falling back to agent API token auth", got, "api-token")
	}
}

func TestRunHealthCheckUsesAgentTokenDirectly(t *testing.T) {
	for _, nodeType := range []proxmoxProductType{proxmoxProductPVE, proxmoxProductPBS} {
		t.Run(string(nodeType), func(t *testing.T) {
			setupArtifactRequests := 0
			registrationChecks := 0
			port := "8006"
			if nodeType == proxmoxProductPBS {
				port = "8007"
			}
			expectedHost := "https://10.0.0.9:" + port

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/setup-script-url":
					setupArtifactRequests++
					http.Error(w, "runtime must not request setup artifacts", http.StatusForbidden)
				case "/api/auto-register":
					registrationChecks++
					if got := r.Header.Get("X-API-Token"); got != "agent-runtime-token" {
						t.Fatalf("X-API-Token = %q, want runtime token", got)
					}
					var payload autoRegisterRequest
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatalf("decode registration check: %v", err)
					}
					if !payload.CheckRegistration {
						t.Fatalf("expected registration check, got %#v", payload)
					}
					if payload.Host != expectedHost {
						t.Fatalf("host = %q, want %q", payload.Host, expectedHost)
					}
					if payload.AuthToken != "" {
						t.Fatalf("unexpected setup auth token %q", payload.AuthToken)
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"registered":true}`))
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
				}
			}))
			defer server.Close()

			mc := &mockCollector{}
			setup := NewProxmoxSetup(
				zerolog.Nop(),
				server.Client(),
				mc,
				server.URL,
				"agent-runtime-token",
				string(nodeType),
				"node-1",
				"10.0.0.9",
				t.TempDir(),
				false,
			)
			stateFile := setup.stateFileForType(nodeType)
			mc.statFn = func(name string) (os.FileInfo, error) {
				if name == stateFile {
					return nil, nil
				}
				return nil, os.ErrNotExist
			}

			for i := 0; i < 3; i++ {
				results, err := setup.RunHealthCheck(context.Background())
				if err != nil {
					t.Fatalf("RunHealthCheck() iteration %d: %v", i+1, err)
				}
				if len(results) != 0 {
					t.Fatalf("healthy iteration %d returned repair results %#v", i+1, results)
				}
			}
			if registrationChecks != 3 {
				t.Fatalf("registration checks = %d, want 3", registrationChecks)
			}
			if setupArtifactRequests != 0 {
				t.Fatalf("setup-script-url requests = %d, want 0", setupArtifactRequests)
			}
		})
	}
}

func TestRunHealthCheckSurfacesRejectedAgentToken(t *testing.T) {
	setupArtifactRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/setup-script-url":
			setupArtifactRequests++
			http.Error(w, "runtime must not request setup artifacts", http.StatusForbidden)
		case "/api/auto-register":
			http.Error(w, "token expired or rotated", http.StatusForbidden)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	var logs strings.Builder
	logger := zerolog.New(&logs)
	mc := &mockCollector{}
	setup := NewProxmoxSetup(
		logger,
		server.Client(),
		mc,
		server.URL,
		"rejected-agent-token",
		"pve",
		"node-1",
		"10.0.0.9",
		t.TempDir(),
		false,
	)
	stateFile := setup.pveStateFilePath()
	mc.statFn = func(name string) (os.FileInfo, error) {
		if name == stateFile {
			return nil, nil
		}
		return nil, os.ErrNotExist
	}

	results, err := setup.RunHealthCheck(context.Background())
	if err != nil {
		t.Fatalf("RunHealthCheck(): %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("rejected token returned repair results %#v", results)
	}
	if setupArtifactRequests != 0 {
		t.Fatalf("setup-script-url requests = %d, want 0", setupArtifactRequests)
	}
	if got := logs.String(); !strings.Contains(got, "HTTP 403") || !strings.Contains(got, "token expired or rotated") {
		t.Fatalf("authorization failure diagnostics missing from logs: %s", got)
	}
}

func TestRunAllLeavesCredentialsUnchangedWhenAgentCannotCreateMissingSource(t *testing.T) {
	setupArtifactRequests := 0
	registrationChecks := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/setup-script-url":
			setupArtifactRequests++
			http.Error(w, "runtime must not request setup artifacts", http.StatusForbidden)
		case "/api/auto-register":
			registrationChecks++
			if got := r.Header.Get("X-API-Token"); got != "ordinary-agent-token" {
				t.Fatalf("X-API-Token = %q, want ordinary agent token", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"registered":false,"sourceExists":false,"canRegister":false}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	var logs strings.Builder
	logger := zerolog.New(&logs)
	mc := &mockCollector{
		statFn: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		commandCombinedOutputFn: func(ctx context.Context, name string, arg ...string) (string, error) {
			t.Fatalf("local credential command must not run when server denies source creation: %s %v", name, arg)
			return "", nil
		},
	}
	stateDir := t.TempDir()
	setup := NewProxmoxSetup(
		logger,
		server.Client(),
		mc,
		server.URL,
		"ordinary-agent-token",
		"pve",
		"node-1",
		"10.0.0.9",
		stateDir,
		false,
	)
	results, err := setup.RunAll(context.Background())
	if err == nil {
		t.Fatal("RunAll() returned nil error for a blocked registration; the denial must be loud (#1644)")
	}
	if !strings.Contains(err.Error(), "registration blocked") {
		t.Fatalf("RunAll() error = %v, want blocked-registration diagnostic", err)
	}
	if len(results) != 0 {
		t.Fatalf("missing source returned setup results %#v", results)
	}
	if registrationChecks != 1 {
		t.Fatalf("registration checks = %d, want 1", registrationChecks)
	}
	if setupArtifactRequests != 0 {
		t.Fatalf("setup-script-url requests = %d, want 0", setupArtifactRequests)
	}
	if got := logs.String(); !strings.Contains(got, "Proxmox registration blocked") {
		t.Fatalf("missing-source diagnostic absent from logs: %s", got)
	}
	marker, readErr := os.ReadFile(filepath.Join(stateDir, "proxmox-pve-registration-blocked"))
	if readErr != nil {
		t.Fatalf("read registration-blocked marker: %v", readErr)
	}
	if !strings.Contains(string(marker), "Settings -> Infrastructure") {
		t.Fatalf("registration-blocked marker lacks operator remediation: %s", marker)
	}
}

func TestRegisterWithPulse_AcceptsServerSelectedFallbackHost(t *testing.T) {
	var gotPayload autoRegisterRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/setup-script-url":
			publicURL := "http://" + r.Host
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, "pve", "https://node-1:8006", "setup-token-123")))
			return
		case "/api/auto-register":
			if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
				t.Fatalf("decode payload: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","message":"Node node-1 registered successfully at https://10.0.0.4:8006","action":"use_token","type":"pve","source":"agent","host":"https://10.0.0.4:8006","nodeId":"node-1","nodeName":"node-1","tokenId":"token-id","tokenValue":"token-value"}`))
			return
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	mc := &mockCollector{}
	mc.lookupIPFn = func(host string) ([]net.IP, error) {
		if host == "node-1" {
			return []net.IP{net.ParseIP("10.9.0.10")}, nil
		}
		return nil, nil
	}
	mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
		return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.4")}}, nil
	}
	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		return "", fmt.Errorf("unused hostname -I fallback")
	}

	p := &ProxmoxSetup{
		logger:     zerolog.Nop(),
		collector:  mc,
		httpClient: server.Client(),
		pulseURL:   server.URL,
		apiToken:   "pulse-token",
		hostname:   "node-1",
	}

	resp, err := p.registerWithPulse(context.Background(), proxmoxProductPVE, "https://node-1:8006", "token-id", "token-value")
	if err != nil {
		t.Fatalf("registerWithPulse failed: %v", err)
	}
	if resp.Host != "https://10.0.0.4:8006" {
		t.Fatalf("response host = %q, want fallback host", resp.Host)
	}
	if len(gotPayload.CandidateHosts) != 2 {
		t.Fatalf("candidateHosts len = %d, want 2", len(gotPayload.CandidateHosts))
	}
	if gotPayload.CandidateHosts[0] != "https://node-1:8006" {
		t.Fatalf("candidateHosts[0] = %q, want hostname candidate first", gotPayload.CandidateHosts[0])
	}
	if gotPayload.CandidateHosts[1] != "https://10.0.0.4:8006" {
		t.Fatalf("candidateHosts[1] = %q, want route-aware fallback host", gotPayload.CandidateHosts[1])
	}
}

func TestParseTokenValue_RegexFallback(t *testing.T) {
	p := &ProxmoxSetup{logger: zerolog.Nop()}
	output := "some noise then 7c5709fb-6aee-4c32-8b9f-5c2656912345 more noise"
	got := p.parseTokenValue(output)
	if got != "7c5709fb-6aee-4c32-8b9f-5c2656912345" {
		t.Errorf("got %s", got)
	}
	if p.parseTokenValue("no uuid") != "" {
		t.Error("expected empty")
	}
}

func TestParsePBSTokenValue_RegexFallback(t *testing.T) {
	p := &ProxmoxSetup{logger: zerolog.Nop()}
	output := `random "value" : "pbs-abc-123" text`
	got := p.parsePBSTokenValue(output)
	if got != "pbs-abc-123" {
		t.Errorf("got %s", got)
	}
	if p.parsePBSTokenValue("no match") != "" {
		t.Error("expected empty")
	}
}

func TestSelectBestIP(t *testing.T) {
	tests := []struct {
		name       string
		ips        []string
		hostnameIP string
		expected   string
	}{
		{
			name:       "prefers hostname IP matching 10.x range over 192.x range",
			ips:        []string{"10.0.0.1", "192.168.1.100"},
			hostnameIP: "10.0.0.1",
			expected:   "10.0.0.1",
		},
		{
			name:       "prefers 192.168.x.x LAN over 172.20.x.x hostname match (Corosync)",
			ips:        []string{"172.20.0.1", "192.168.1.100"},
			hostnameIP: "172.20.0.1",
			expected:   "192.168.1.100",
		},
		{
			name:       "hostname breaks tie between equal subnets",
			ips:        []string{"10.0.0.1", "10.0.0.2"},
			hostnameIP: "10.0.0.2",
			expected:   "10.0.0.2",
		},
		{
			name:       "falls back to score heuristic if no hostname IP match",
			ips:        []string{"10.0.0.1", "192.168.1.100"},
			hostnameIP: "10.0.0.2",
			expected:   "192.168.1.100",
		},
		{
			name:       "prefers 192.168.x.x over corosync 172.20.x.x",
			ips:        []string{"172.20.0.80", "192.168.1.100"},
			hostnameIP: "",
			expected:   "192.168.1.100",
		},
		{
			name:     "returns corosync IP if only option",
			ips:      []string{"127.0.0.1", "172.20.0.80"},
			expected: "172.20.0.80",
		},
		{
			name:     "empty list returns empty",
			ips:      []string{},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := selectBestIP(tt.ips, tt.hostnameIP)
			if result != tt.expected {
				t.Errorf("selectBestIP(%v, %q) = %q, want %q", tt.ips, tt.hostnameIP, result, tt.expected)
			}
		})
	}
}

func TestScoreIPv4(t *testing.T) {
	tests := []struct {
		ip            string
		expectedScore int
	}{
		{"192.168.1.1", 100},
		{"10.0.0.1", 90},
		{"100.64.0.1", 85},
		{"10.32.0.1", 70},
		{"172.16.0.1", 50},
		{"169.254.1.1", 0},
		{"8.8.8.8", 30},
		{"not-an-ip", 0},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			result := scoreIPv4(tt.ip)
			if result != tt.expectedScore {
				t.Errorf("scoreIPv4(%q) = %d, want %d", tt.ip, result, tt.expectedScore)
			}
		})
	}
}

func TestStateFileForType(t *testing.T) {
	setup := &ProxmoxSetup{stateDir: "/var/lib/pulse-agent"}
	if setup.stateFileForType("pve") != "/var/lib/pulse-agent/proxmox-pve-registered" {
		t.Error("wrong PVE state file")
	}
	if setup.stateFileForType("pbs") != "/var/lib/pulse-agent/proxmox-pbs-registered" {
		t.Error("wrong PBS state file")
	}
	if setup.stateFileForType("unknown") != "/var/lib/pulse-agent/proxmox-registered" {
		t.Error("wrong unknown state file")
	}
}

func TestGetHostURL(t *testing.T) {
	mc := &mockCollector{}
	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
		hostname:  "test-host",
	}

	t.Run("uses reportIP override", func(t *testing.T) {
		p.reportIP = "1.2.3.4"
		if got := p.getHostURL(context.Background(), "pve"); got != "https://1.2.3.4:8006" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("formats IPv6 reportIP override", func(t *testing.T) {
		p.reportIP = "2001:db8::1"
		if got := p.getHostURL(context.Background(), proxmoxProductPBS); got != "https://[2001:db8::1]:8007" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("prefers route-aware IP before resolvable hostname fallback", func(t *testing.T) {
		p.reportIP = ""
		p.pulseURL = "https://pulse:7655"
		mc.lookupIPFn = func(h string) ([]net.IP, error) {
			if h == "test-host" {
				return []net.IP{net.ParseIP("10.9.0.10")}, nil
			}
			return nil, nil
		}
		mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.1.1.1")}}, nil
		}
		if got := p.getHostURL(context.Background(), "pve"); got != "https://10.1.1.1:8006" {
			t.Errorf("got %s", got)
		}
		candidates := p.candidateHostURLs(context.Background(), "pve")
		if len(candidates) < 2 {
			t.Fatalf("candidateHostURLs() = %#v, want route IP then hostname fallback", candidates)
		}
		if candidates[0] != "https://10.1.1.1:8006" {
			t.Fatalf("candidateHostURLs()[0] = %q, want route-aware IP", candidates[0])
		}
		if candidates[1] != "https://test-host:8006" {
			t.Fatalf("candidateHostURLs()[1] = %q, want hostname fallback", candidates[1])
		}
	})

	t.Run("uses IP that reaches pulse when hostname is not resolvable", func(t *testing.T) {
		p.reportIP = ""
		p.pulseURL = "https://pulse:7655"
		mc.lookupIPFn = func(h string) ([]net.IP, error) { return nil, nil }
		mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.1.1.1")}}, nil
		}
		if got := p.getHostURL(context.Background(), "pve"); got != "https://10.1.1.1:8006" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("falls back to hostname -I and best IP", func(t *testing.T) {
		p.reportIP = ""
		p.pulseURL = "" // trigger getIPThatReachesPulse returning empty
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) { return nil, fmt.Errorf("fail") }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "hostname" && len(arg) > 0 && arg[0] == "-I" {
				return "10.0.0.5 172.20.0.1 127.0.0.1", nil
			}
			return "", nil
		}
		mc.hostnameFn = func() (string, error) { return "test-host", nil }
		mc.lookupIPFn = func(h string) ([]net.IP, error) { return []net.IP{net.ParseIP("127.0.1.1")}, nil }

		if got := p.getHostURL(context.Background(), "pbs"); got != "https://10.0.0.5:8007" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("final fallback to hostname", func(t *testing.T) {
		p.pulseURL = ""
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) { return nil, fmt.Errorf("fail") }
		mc.lookupIPFn = func(h string) ([]net.IP, error) { return nil, fmt.Errorf("fail") }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			return "", fmt.Errorf("fail")
		}
		if got := p.getHostURL(context.Background(), "pve"); got != "https://test-host:8006" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("hostname probe uses caller context", func(t *testing.T) {
		p.reportIP = ""
		p.pulseURL = ""
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) { return nil, fmt.Errorf("fail") }

		var sawCanceledCtx bool
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "hostname" && len(arg) > 0 && arg[0] == "-I" && ctx.Err() == context.Canceled {
				sawCanceledCtx = true
			}
			return "", context.Canceled
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		if got := p.getHostURL(canceledCtx, "pve"); got != "https://test-host:8006" {
			t.Errorf("got %s", got)
		}
		if !sawCanceledCtx {
			t.Fatalf("expected hostname probe to observe canceled caller context")
		}
	})
}

func TestGetIPThatReachesPulse_IPv6Target(t *testing.T) {
	mc := &mockCollector{}
	var dialAddress string
	mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
		dialAddress = address
		return nil, fmt.Errorf("expected failure to stop flow")
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
		pulseURL:  "https://[2001:db8::1]",
	}

	_ = p.getIPThatReachesPulse()
	if dialAddress != "[2001:db8::1]:443" {
		t.Fatalf("dial address = %q, want %q", dialAddress, "[2001:db8::1]:443")
	}
}

func TestProxmoxSetup_RunForType(t *testing.T) {
	mc := &mockCollector{}
	var expectedTokenID string
	registrationExists := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/setup-script-url":
			publicURL := "http://" + r.Host
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, "pve", "https://10.0.0.1:8006", "setup-token-run-for-type")))
		case "/api/auto-register":
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode auto-register payload: %v", err)
			}
			if check, _ := payload["checkRegistration"].(bool); check {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(fmt.Sprintf(`{"registered":%t}`, registrationExists)))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","message":"Node node-1 registered successfully at https://10.0.0.1:8006","action":"use_token","type":"pve","source":"agent","host":"https://10.0.0.1:8006","nodeId":"node-1","nodeName":"node-1","tokenId":"%s","tokenValue":"my-token"}`, expectedTokenID)))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "pve", "host", "", t.TempDir(), false)
	p.retryBackoffs = []time.Duration{}
	expectedTokenID = fmt.Sprintf("%s!%s", proxmoxUserPVE, p.monitorTokenName())

	t.Run("skips if already registered", func(t *testing.T) {
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, nil } // exists
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}
		res, err := p.runForType(context.Background(), "pve")
		if err != nil || res != nil {
			t.Errorf("expected skip")
		}
	})

	t.Run("performs registration successfully", func(t *testing.T) {
		registrationExists = false
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			// pveum user token add pulse-monitor@pve ... --privsep 1
			// arg[0]=user, arg[1]=token, arg[2]=add
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
				return "│ value │ my-token │", nil
			}
			return "", nil
		}
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return nil }
		mc.writeFileFn = func(f string, d []byte, m os.FileMode) error { return nil }
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}

		res, err := p.runForType(context.Background(), "pve")
		if err != nil || res == nil || !res.Registered {
			t.Fatalf("failed: %v", err)
		}
		if res.TokenValue != "my-token" {
			t.Errorf("got %s", res.TokenValue)
		}
	})
}

func TestProxmoxSetup_MonitorTokenNameIsNodeScoped(t *testing.T) {
	first := &ProxmoxSetup{
		pulseURL: "https://pulse.example.com",
		hostname: "pve01",
	}
	second := &ProxmoxSetup{
		pulseURL: "https://pulse.example.com",
		hostname: "pve02",
	}
	fallback := &ProxmoxSetup{
		pulseURL: "https://pulse.example.com",
	}

	if got := first.monitorTokenName(); got != "pulse-pve01" {
		t.Fatalf("first node token name = %q, want pulse-pve01", got)
	}
	if got := second.monitorTokenName(); got != "pulse-pve02" {
		t.Fatalf("second node token name = %q, want pulse-pve02", got)
	}
	if first.monitorTokenName() == second.monitorTokenName() {
		t.Fatal("PVE cluster nodes pointed at the same Pulse URL must not share one Proxmox API token name")
	}
	if got := fallback.monitorTokenName(); got != "pulse-pulse-example-com" {
		t.Fatalf("fallback token name = %q, want pulse-pulse-example-com", got)
	}
}

func TestProxmoxSetup_DoesNotMutateTokenBeforeDestinationCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	mutations := 0
	mc := &mockCollector{
		statFn: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		dialTimeoutFn: func(string, string, time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		},
		commandCombinedOutputFn: func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "pveum" || name == "proxmox-backup-manager" {
				mutations++
			}
			return "", nil
		},
	}
	p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "pve", "node", "", t.TempDir(), false)
	p.retryBackoffs = []time.Duration{}
	result, err := p.runForType(context.Background(), proxmoxProductPVE)
	if err != nil {
		t.Fatalf("runForType: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %+v, want nil while destination is unavailable", result)
	}
	if mutations != 0 {
		t.Fatalf("Proxmox command mutations = %d, want 0", mutations)
	}

	p.WithMonitorTokenName("pulse-node-observer-deadbeef")
	if got := p.monitorTokenName(); got != "pulse-node-observer-deadbeef" {
		t.Fatalf("observer token name = %q", got)
	}
}

func TestProxmoxSetup_SetupPVETokenUsesPrivilegeSeparatedTokenACLs(t *testing.T) {
	mc := &mockCollector{}
	calls := make([]commandCall, 0)
	tokenName := "pulse-node-1"
	tokenID := fmt.Sprintf("%s!%s", proxmoxUserPVE, tokenName)

	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		calls = append(calls, newCommandCall(name, arg...))
		if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
			return "│ value │ pve-token-value │", nil
		}
		return "", nil
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
	}

	gotTokenID, gotTokenValue, err := p.setupPVEToken(context.Background(), tokenName)
	if err != nil {
		t.Fatalf("setupPVEToken() error = %v", err)
	}
	if gotTokenID != tokenID {
		t.Fatalf("tokenID = %q, want %q", gotTokenID, tokenID)
	}
	if gotTokenValue != "pve-token-value" {
		t.Fatalf("tokenValue = %q, want pve-token-value", gotTokenValue)
	}

	tokenAddIndex := commandCallIndex(calls, "pveum", "user", "token", "add", proxmoxUserPVE, tokenName, "--privsep", "1")
	if tokenAddIndex < 0 {
		t.Fatalf("missing privilege-separated PVE token creation command; calls=%#v", calls)
	}
	if hasCommandCall(calls, "pveum", "user", "token", "add", proxmoxUserPVE, tokenName, "--privsep", "0") {
		t.Fatalf("PVE setup still creates an unprivileged shared token")
	}

	requiredACLs := []struct {
		name string
		args []string
	}{
		{name: "pveum", args: []string{"aclmod", "/", "-user", proxmoxUserPVE, "-role", "PVEAuditor"}},
		{name: "pveum", args: []string{"aclmod", "/", "-token", tokenID, "-role", "PVEAuditor"}},
		{name: "pveum", args: []string{"aclmod", "/", "-user", proxmoxUserPVE, "-role", proxmoxMonitorRole}},
		{name: "pveum", args: []string{"aclmod", "/", "-token", tokenID, "-role", proxmoxMonitorRole}},
		{name: "pveum", args: []string{"aclmod", "/storage", "-user", proxmoxUserPVE, "-role", "PVEDatastoreAdmin"}},
		{name: "pveum", args: []string{"aclmod", "/storage", "-token", tokenID, "-role", "PVEDatastoreAdmin"}},
	}
	for _, required := range requiredACLs {
		idx := commandCallIndex(calls, required.name, required.args...)
		if idx < 0 {
			t.Fatalf("missing PVE ACL command %s %#v; calls=%#v", required.name, required.args, calls)
		}
		if idx < tokenAddIndex {
			t.Fatalf("PVE token ACL %s %#v was applied before token creation", required.name, required.args)
		}
	}
}

// With backups read from PBS the token gets the read-only roles only. The role a
// rotated token already had is dropped, and the user shared with other Pulse
// servers and cluster members is left as it is.
func TestProxmoxSetup_BackupsFromPBSKeepsTokenReadOnlyOnStorage(t *testing.T) {
	mc := &mockCollector{}
	var calls []commandCall
	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		calls = append(calls, newCommandCall(name, arg...))
		if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
			return "│ value │ pve-token-value │", nil
		}
		return "", nil
	}
	p := (&ProxmoxSetup{logger: zerolog.Nop(), collector: mc}).WithBackupsFromPBS(true)

	tokenID, _, err := p.setupPVEToken(context.Background(), "pulse-node-1")
	if err != nil {
		t.Fatalf("setupPVEToken() error = %v", err)
	}
	for _, role := range []string{"PVEAuditor", proxmoxMonitorRole} {
		if !hasCommandCall(calls, "pveum", "aclmod", "/", "-token", tokenID, "-role", role) {
			t.Fatalf("token is missing %s; calls=%#v", role, calls)
		}
	}
	if !hasCommandCall(calls, "pveum", "acl", "delete", "/storage", "-token", tokenID, "-role", "PVEDatastoreAdmin") {
		t.Fatalf("token keeps an earlier storage role; calls=%#v", calls)
	}
	for _, call := range calls {
		line := fmt.Sprintf("%v", call)
		if strings.Contains(line, "aclmod /storage") {
			t.Fatalf("storage role was granted: %s", line)
		}
		if strings.Contains(line, "acl delete") && strings.Contains(line, "-user") {
			t.Fatalf("the shared user was changed: %s", line)
		}
	}
}

// PBS leaves sync jobs that use a remote out of its lists unless the user and
// the token both hold Remote.Audit, which the Audit role does not include.
func TestProxmoxSetup_PBSTokenCanReadRemoteSyncJobs(t *testing.T) {
	mc := &mockCollector{}
	var calls []commandCall
	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		calls = append(calls, newCommandCall(name, arg...))
		if len(arg) > 1 && arg[1] == "generate-token" {
			return `Result: {"tokenid": "pulse-monitor@pbs!pulse-node-1", "value": "pbs-token-value"}`, nil
		}
		return "", nil
	}
	p := &ProxmoxSetup{logger: zerolog.Nop(), collector: mc}

	tokenID, _, err := p.setupPBSToken(context.Background(), "pulse-node-1")
	if err != nil {
		t.Fatalf("setupPBSToken() error = %v", err)
	}
	for _, authID := range []string{"pulse-monitor@pbs", tokenID} {
		for _, acl := range [][2]string{{"/", "Audit"}, {"/remote", "RemoteAudit"}} {
			if !hasCommandCall(calls, "proxmox-backup-manager", "acl", "update", acl[0], acl[1], "--auth-id", authID) {
				t.Errorf("%s is missing %s on %s; calls=%#v", authID, acl[1], acl[0], calls)
			}
		}
	}
}

// The option can be turned on after registration, when setup itself is skipped.
func TestProxmoxSetup_BackupsFromPBSNarrowsRegisteredToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option bool
		uid    int
		want   bool
	}{
		{name: "on", option: true, uid: 0, want: true},
		{name: "off", option: false, uid: 0, want: false},
		{name: "on without root", option: true, uid: 1000, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"registered":true}`))
			}))
			defer server.Close()

			mc := &mockCollector{}
			mc.statFn = func(string) (os.FileInfo, error) { return nil, nil }
			mc.dialTimeoutFn = func(string, string, time.Duration) (net.Conn, error) {
				return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
			}
			var calls []commandCall
			mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
				calls = append(calls, newCommandCall(name, arg...))
				return "", nil
			}
			p := NewProxmoxSetup(zerolog.Nop(), server.Client(), &uidOverrideCollector{SystemCollector: mc, uid: tc.uid},
				server.URL, "token", "pve", "host", "", t.TempDir(), false).WithBackupsFromPBS(tc.option)
			p.retryBackoffs = []time.Duration{}

			if res, err := p.runForType(context.Background(), "pve"); err != nil || res != nil {
				t.Fatalf("runForType() = %v, %v; want the registered node skipped", res, err)
			}
			tokenID := fmt.Sprintf("%s!%s", proxmoxUserPVE, p.monitorTokenName())
			got := hasCommandCall(calls, "pveum", "acl", "delete", "/storage", "-token", tokenID, "-role", "PVEDatastoreAdmin")
			if got != tc.want {
				t.Fatalf("token narrowed = %v, want %v; calls=%#v", got, tc.want, calls)
			}
			for _, call := range calls {
				if strings.Contains(fmt.Sprintf("%v", call), "aclmod") {
					t.Fatalf("a registered node was granted a role: %#v", call)
				}
			}
		})
	}
}

func TestPrivProbeRoleName_Sanitizes(t *testing.T) {
	got := privProbeRoleName("VM.GuestAgent.Audit")
	if got != "PulseTmpPrivCheck_VM_GuestAgent_Audit" {
		t.Fatalf("unexpected role name: %q", got)
	}

	got2 := privProbeRoleName("a:b/c d,e.f")
	if strings.ContainsAny(got2, ".:/ ,") {
		t.Fatalf("expected sanitized role name, got: %q", got2)
	}
}

// fakePVETokens answers pveum token commands the way Proxmox VE does: 9.3 with
// a token policy, or a release that cannot regenerate a secret.
type fakePVETokens struct {
	exists         bool
	expire         int64
	secret         string
	requireExpiry  bool
	canRegenerate  bool
	regenerateFail string
	calls          []string
}

func (f *fakePVETokens) run(_ context.Context, name string, arg ...string) (string, error) {
	if name != "pveum" || len(arg) < 3 || arg[1] != "token" {
		return "", nil
	}
	f.calls = append(f.calls, arg[2])
	refused := errors.New("exit status 2")
	switch arg[2] {
	case "add":
		if f.exists {
			return "400 Parameter verification failed.\ntokenid: Token already exists.\npveum user token add <userid> <tokenid> [OPTIONS] [FORMAT_OPTIONS]\n", refused
		}
		if f.requireExpiry {
			return "generating token failed: the datacenter token policy requires an expiration date\n", refused
		}
		f.exists, f.expire, f.secret = true, 0, "added-secret"
		return "│ value        │ added-secret │\n", nil
	case "modify":
		if !f.canRegenerate {
			return "Unknown option: regenerate\n400 unable to parse option\npveum user token modify <userid> <tokenid> [OPTIONS] [FORMAT_OPTIONS]\n", refused
		}
		if f.regenerateFail != "" {
			return f.regenerateFail, refused
		}
		f.secret = "regenerated-secret"
		return fmt.Sprintf("perl: warning: Setting locale failed.\n{\"expire\":%d,\"full-tokenid\":\"pulse-monitor@pve!pulse-node\",\"privsep\":1,\"value\":\"regenerated-secret\"}\n", f.expire), nil
	case "remove":
		f.exists, f.secret = false, ""
	}
	return "", nil
}

func TestProxmoxSetup_SetupPVETokenRotatesWithoutLosingTheToken(t *testing.T) {
	past, future := time.Now().Add(-time.Hour).Unix(), time.Now().Add(time.Hour).Unix()
	tests := []struct {
		name      string
		tokens    fakePVETokens
		wantValue string
		wantCalls string
		wantErr   string
		wantKept  string
	}{
		{"policy requires expiry", fakePVETokens{exists: true, secret: "old", requireExpiry: true, canRegenerate: true}, "regenerated-secret", "add modify", "", "regenerated-secret"},
		{"unexpired date is kept", fakePVETokens{exists: true, secret: "old", expire: future, requireExpiry: true, canRegenerate: true}, "regenerated-secret", "add modify", "", "regenerated-secret"},
		{"older Proxmox VE", fakePVETokens{exists: true, secret: "old"}, "added-secret", "add modify remove add", "", "added-secret"},
		{"expired token is replaced", fakePVETokens{exists: true, secret: "old", expire: past, canRegenerate: true}, "added-secret", "add modify remove add", "", "added-secret"},
		{"failed regeneration keeps the token", fakePVETokens{exists: true, secret: "old", canRegenerate: true, regenerateFail: "updating token info failed: cluster not ready - no quorum?\n"}, "", "add modify", "no quorum?", "old"},
		{"first setup refused", fakePVETokens{requireExpiry: true, canRegenerate: true}, "", "add", "the datacenter token policy requires an expiration date", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := tt.tokens
			p := &ProxmoxSetup{logger: zerolog.Nop(), collector: &mockCollector{commandCombinedOutputFn: tokens.run}, hostname: "node"}
			_, value, err := p.setupPVEToken(context.Background(), "pulse-node")
			if tt.wantErr == "" && err != nil {
				t.Fatalf("setupPVEToken: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "Manual Token Setup")) {
				t.Fatalf("error = %v, want Proxmox's reason %q and the manual steps", err, tt.wantErr)
			}
			if value != tt.wantValue {
				t.Errorf("token value = %q, want %q", value, tt.wantValue)
			}
			if got := strings.Join(tokens.calls, " "); got != tt.wantCalls {
				t.Errorf("token commands = %q, want %q", got, tt.wantCalls)
			}
			if tokens.secret != tt.wantKept {
				t.Errorf("secret held by Proxmox = %q, want %q", tokens.secret, tt.wantKept)
			}
		})
	}
}

func TestProxmoxSetup_ProbePVEPrivilege_CreatesAndDeletesRole(t *testing.T) {
	mc := &mockCollector{}
	addCalls := 0
	deleteCalls := 0

	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		if name != "pveum" || len(arg) < 3 {
			return "", nil
		}
		if arg[0] == "role" && arg[1] == "add" && strings.HasPrefix(arg[2], "PulseTmpPrivCheck_") {
			addCalls++
			return "", nil
		}
		if arg[0] == "role" && arg[1] == "delete" && strings.HasPrefix(arg[2], "PulseTmpPrivCheck_") {
			deleteCalls++
			return "", nil
		}
		return "", nil
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
	}

	if ok := p.probePVEPrivilege(context.Background(), "Sys.Audit"); !ok {
		t.Fatalf("expected probe to succeed")
	}
	if addCalls != 1 || deleteCalls != 1 {
		t.Fatalf("expected 1 add and 1 delete call, got add=%d delete=%d", addCalls, deleteCalls)
	}
}

func TestProxmoxSetup_ProbePVEPrivilege_ReturnsFalseOnAddError(t *testing.T) {
	mc := &mockCollector{}
	deleteCalls := 0
	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		if name == "pveum" && len(arg) >= 3 && arg[0] == "role" && arg[1] == "add" && strings.HasPrefix(arg[2], "PulseTmpPrivCheck_") {
			return "", fmt.Errorf("unknown privilege")
		}
		if name == "pveum" && len(arg) >= 3 && arg[0] == "role" && arg[1] == "delete" {
			deleteCalls++
		}
		return "", nil
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
	}

	if ok := p.probePVEPrivilege(context.Background(), "VM.Monitor"); ok {
		t.Fatalf("expected probe to fail")
	}
	if deleteCalls != 0 {
		t.Fatalf("expected no delete calls when add fails, got %d", deleteCalls)
	}
}

// Roles are shared by a cluster, so another node's probe can hold the name.
func TestMonitorRoleKeepsPrivilegesWhenAProbeRoleExists(t *testing.T) {
	var privileges string
	collector := &mockCollector{commandCombinedOutputFn: func(_ context.Context, _ string, arg ...string) (string, error) {
		if len(arg) < 3 || arg[0] != "role" {
			return "", nil
		}
		if arg[1] == "add" && strings.HasPrefix(arg[2], "PulseTmpPrivCheck_") {
			if strings.Contains(arg[2], "GuestAgent") {
				return "invalid privilege", fmt.Errorf("exit status 255")
			}
			return "role '" + arg[2] + "' already exists", fmt.Errorf("exit status 255")
		}
		if arg[1] == "modify" {
			privileges = arg[len(arg)-1]
		}
		return "", nil
	}}
	setup := &ProxmoxSetup{logger: zerolog.Nop(), collector: collector}
	setup.configurePVEPermissions(context.Background(), "pulse-monitor@pve!pulse-node-1")
	if privileges != "Sys.Audit,VM.Monitor,Datastore.Audit" {
		t.Fatalf("PulseMonitor privileges = %q, want every supported one", privileges)
	}
}

func TestProxmoxSetup_ConfigurePVEPermissions_PrefersGuestAgentPrivileges(t *testing.T) {
	mc := &mockCollector{}
	var pulseMonitorPrivs string
	var calls []commandCall
	tokenID := fmt.Sprintf("%s!%s", proxmoxUserPVE, "pulse-node-1")

	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		calls = append(calls, newCommandCall(name, arg...))
		if name != "pveum" {
			return "", nil
		}

		if len(arg) >= 5 && arg[0] == "role" && (arg[1] == "modify" || arg[1] == "add") && arg[2] == proxmoxMonitorRole {
			for i := 0; i < len(arg)-1; i++ {
				if arg[i] == "-privs" {
					pulseMonitorPrivs = arg[i+1]
				}
			}
			return "", nil
		}

		return "", nil
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
	}

	p.configurePVEPermissions(context.Background(), tokenID)

	if !strings.Contains(pulseMonitorPrivs, "VM.GuestAgent.Audit") {
		t.Fatalf("expected PulseMonitor privileges to include VM.GuestAgent.Audit, got %q", pulseMonitorPrivs)
	}
	if strings.Contains(pulseMonitorPrivs, "VM.GuestAgent.FileRead") {
		t.Fatalf("did not expect PulseMonitor privileges to auto-grant VM.GuestAgent.FileRead, got %q", pulseMonitorPrivs)
	}
	if hasCommandCall(calls, "pveum", "role", "add", privProbeRoleName("VM.GuestAgent.FileRead"), "-privs", "VM.GuestAgent.FileRead") {
		t.Fatalf("expected setup not to probe VM.GuestAgent.FileRead; calls=%#v", calls)
	}
	if strings.Contains(pulseMonitorPrivs, "VM.Monitor") {
		t.Fatalf("did not expect PulseMonitor privileges to include VM.Monitor when guest-agent privileges are available, got %q", pulseMonitorPrivs)
	}
	if hasCommandCall(calls, "pveum", "role", "add", privProbeRoleName("VM.Monitor"), "-privs", "VM.Monitor") {
		t.Fatalf("expected guest-agent privilege support to avoid probing legacy VM.Monitor; calls=%#v", calls)
	}
}

func TestProxmoxSetup_ConfigurePVEPermissions_FallsBackToGuestAgentAudit(t *testing.T) {
	mc := &mockCollector{}
	var pulseMonitorPrivs string
	var calls []commandCall
	tokenID := fmt.Sprintf("%s!%s", proxmoxUserPVE, "pulse-node-1")

	mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		calls = append(calls, newCommandCall(name, arg...))
		if name != "pveum" {
			return "", nil
		}

		// Temp role privilege probe: pveum role add PulseTmpPrivCheck_* -privs <priv>
		if len(arg) >= 5 && arg[0] == "role" && arg[1] == "add" && strings.HasPrefix(arg[2], "PulseTmpPrivCheck_") {
			for i := 0; i < len(arg)-1; i++ {
				if arg[i] == "-privs" {
					priv := arg[i+1]
					if priv == "VM.Monitor" {
						return "", fmt.Errorf("unknown privilege")
					}
					return "", nil
				}
			}
		}

		// Capture configured privileges for PulseMonitor role.
		if len(arg) >= 5 && arg[0] == "role" && (arg[1] == "modify" || arg[1] == "add") && arg[2] == proxmoxMonitorRole {
			for i := 0; i < len(arg)-1; i++ {
				if arg[i] == "-privs" {
					pulseMonitorPrivs = arg[i+1]
				}
			}
			return "", nil
		}

		return "", nil
	}

	p := &ProxmoxSetup{
		logger:    zerolog.Nop(),
		collector: mc,
	}

	p.configurePVEPermissions(context.Background(), tokenID)

	if !strings.Contains(pulseMonitorPrivs, "VM.GuestAgent.Audit") {
		t.Fatalf("expected PulseMonitor privileges to include VM.GuestAgent.Audit, got %q", pulseMonitorPrivs)
	}
	if strings.Contains(pulseMonitorPrivs, "VM.Monitor") {
		t.Fatalf("did not expect PulseMonitor privileges to include VM.Monitor when it is unavailable, got %q", pulseMonitorPrivs)
	}
	if strings.Contains(pulseMonitorPrivs, " ") {
		t.Fatalf("expected comma-separated privileges, got %q", pulseMonitorPrivs)
	}
	if !hasCommandCall(calls, "pveum", "aclmod", "/", "-token", tokenID, "-role", proxmoxMonitorRole) {
		t.Fatalf("expected PulseMonitor role to be applied to the privilege-separated token; calls=%#v", calls)
	}
}

func TestProxmoxSetup_RunAll(t *testing.T) {
	mc := &mockCollector{}

	t.Run("detects both and runs both", func(t *testing.T) {
		var expectedPVETokenID string
		var expectedPBSTokenID string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/setup-script-url":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode setup token payload: %v", err)
				}
				publicURL := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, payload["type"].(string), payload["host"].(string), "setup-token-"+payload["type"].(string))))
			case "/api/auto-register":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode auto-register payload: %v", err)
				}
				regType := payload["type"].(string)
				tokenID := expectedPVETokenID
				tokenValue := "v1"
				if regType == "pbs" {
					tokenID = expectedPBSTokenID
					tokenValue = "v2"
				}
				host := payload["host"].(string)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","message":"Node node-1 registered successfully at %s","action":"use_token","type":"%s","source":"agent","host":"%s","nodeId":"node-1","nodeName":"node-1","tokenId":"%s","tokenValue":"%s"}`, host, regType, host, tokenID, tokenValue)))
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
		}))
		defer server.Close()

		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "", "host", "", t.TempDir(), false)
		p.retryBackoffs = []time.Duration{}
		expectedPVETokenID = fmt.Sprintf("%s!%s", proxmoxUserPVE, p.monitorTokenName())
		expectedPBSTokenID = fmt.Sprintf("%s!%s", proxmoxUserPBS, p.monitorTokenName())
		mc.lookPathFn = func(file string) (string, error) { return "/bin/" + file, nil }
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			// PVE: pveum user token add ...
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" {
				return "│ value │ v1 │", nil
			}
			// PBS: proxmox-backup-manager user generate-token ...
			if name == "proxmox-backup-manager" && len(arg) > 1 && arg[1] == "generate-token" {
				return `{"value":"v2"}`, nil
			}
			return "", nil
		}
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return nil }
		mc.writeFileFn = func(f string, d []byte, m os.FileMode) error { return nil }
		mc.dialTimeoutFn = func(n, a string, d time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}

		results, err := p.RunAll(context.Background())
		if err != nil || len(results) != 2 {
			t.Errorf("expected 2 results, got %d (err: %v)", len(results), err)
		}
	})

	t.Run("forced type", func(t *testing.T) {
		p := NewProxmoxSetup(zerolog.Nop(), http.DefaultClient, mc, "https://pulse", "token", "pbs", "host", "", t.TempDir(), false)
		p.retryBackoffs = []time.Duration{} // disable retries so registration fails immediately in test
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "proxmox-backup-manager" && len(arg) > 1 && arg[1] == "generate-token" {
				return `{"value":"v2"}`, nil
			}
			return "", nil
		}

		results, _ := p.RunAll(context.Background())
		if len(results) != 0 {
			t.Errorf("expected no token mutation while Pulse registration state is unreachable")
		}
	})

	t.Run("re-registers when Pulse has no matching node for a stale local marker", func(t *testing.T) {
		mc := &mockCollector{}
		requestKinds := make([]string, 0, 2)
		var expectedPVETokenID string

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/setup-script-url":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode setup token payload: %v", err)
				}
				publicURL := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, payload["type"].(string), payload["host"].(string), "setup-token-check")))
			case "/api/auto-register":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode auto-register payload: %v", err)
				}
				if check, _ := payload["checkRegistration"].(bool); check {
					requestKinds = append(requestKinds, "check")
					if _, ok := payload["tokenId"]; ok {
						t.Fatalf("expected registration check payload to omit tokenId, got %#v", payload["tokenId"])
					}
					if _, ok := payload["tokenValue"]; ok {
						t.Fatalf("expected registration check payload to omit tokenValue, got %#v", payload["tokenValue"])
					}
					if payload["source"] != "agent" {
						t.Fatalf("source = %#v, want agent", payload["source"])
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"registered":false}`))
					return
				}
				requestKinds = append(requestKinds, "register")
				if payload["tokenId"] != expectedPVETokenID {
					t.Fatalf("tokenId = %#v, want %q", payload["tokenId"], expectedPVETokenID)
				}
				if payload["tokenValue"] != "v1" {
					t.Fatalf("tokenValue = %#v, want v1", payload["tokenValue"])
				}
				host := payload["host"].(string)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","message":"Node node-1 registered successfully at %s","action":"use_token","type":"pve","source":"agent","host":"%s","nodeId":"node-1","nodeName":"node-1","tokenId":"%s","tokenValue":"v1"}`, host, host, expectedPVETokenID)))
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
		}))
		defer server.Close()

		stateDir := t.TempDir()
		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "", "host", "", stateDir, false)
		p.retryBackoffs = []time.Duration{}
		expectedPVETokenID = fmt.Sprintf("%s!%s", proxmoxUserPVE, p.monitorTokenName())

		pveStateFile := p.pveStateFilePath()
		mc.lookPathFn = func(file string) (string, error) {
			if file == "pvesh" {
				return "/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		}
		mc.statFn = func(name string) (os.FileInfo, error) {
			if name == pveStateFile {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
				return "│ value │ v1 │", nil
			}
			return "", nil
		}
		mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}
		mc.mkdirAllFn = func(path string, perm os.FileMode) error { return nil }
		mc.chmodFn = func(name string, mode os.FileMode) error { return nil }
		mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error { return nil }

		results, err := p.RunAll(context.Background())
		if err != nil {
			t.Fatalf("RunAll: %v", err)
		}
		if len(results) != 1 || !results[0].Registered || results[0].ProxmoxType != "pve" {
			t.Fatalf("expected one re-registered pve result, got %#v", results)
		}
		if strings.Join(requestKinds, ",") != "check,register" {
			t.Fatalf("unexpected request sequence: %v", requestKinds)
		}
	})

	t.Run("skips when Pulse confirms the local marker still matches a registered node", func(t *testing.T) {
		mc := &mockCollector{}
		requestKinds := make([]string, 0, 1)

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/setup-script-url":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode setup token payload: %v", err)
				}
				publicURL := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, payload["type"].(string), payload["host"].(string), "setup-token-check")))
			case "/api/auto-register":
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode auto-register payload: %v", err)
				}
				if check, _ := payload["checkRegistration"].(bool); !check {
					t.Fatalf("expected only registration-check request, got %#v", payload)
				}
				requestKinds = append(requestKinds, "check")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"registered":true}`))
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
		}))
		defer server.Close()

		stateDir := t.TempDir()
		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "", "host", "", stateDir, false)
		p.retryBackoffs = []time.Duration{}

		pveStateFile := p.pveStateFilePath()
		mc.lookPathFn = func(file string) (string, error) {
			if file == "pvesh" {
				return "/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		}
		mc.statFn = func(name string) (os.FileInfo, error) {
			if name == pveStateFile {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "hostname" && len(arg) == 1 && arg[0] == "-I" {
				return "", nil
			}
			t.Fatalf("did not expect token setup command %q %v", name, arg)
			return "", nil
		}
		mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}

		results, err := p.RunAll(context.Background())
		if err != nil {
			t.Fatalf("RunAll: %v", err)
		}
		if len(results) != 0 {
			t.Fatalf("expected no setup results when registration already exists, got %#v", results)
		}
		if strings.Join(requestKinds, ",") != "check" {
			t.Fatalf("unexpected request sequence: %v", requestKinds)
		}
	})

	t.Run("invalid forced type returns error", func(t *testing.T) {
		p := NewProxmoxSetup(zerolog.Nop(), http.DefaultClient, mc, "https://pulse", "token", "invalid", "host", "", t.TempDir(), false)
		if _, err := p.RunAll(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid proxmox type") {
			t.Fatalf("expected proxmox type validation error, got %v", err)
		}
	})
}

func TestIsTypeRegistered_Legacy(t *testing.T) {
	// A real directory of its own: a match records the type there.
	stateDir := t.TempDir()
	legacyState := filepath.Join(stateDir, "proxmox-registered")
	mc := &mockCollector{}
	p := &ProxmoxSetup{collector: mc, stateDir: stateDir}

	t.Run("legacy state file exists and pve installed", func(t *testing.T) {
		mc.statFn = func(name string) (os.FileInfo, error) {
			if name == legacyState {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
		mc.lookPathFn = func(file string) (string, error) {
			if file == "pvesh" {
				return "/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		}
		if !p.isTypeRegistered("pve") {
			t.Error("expected registered via legacy pve")
		}
	})

	t.Run("legacy state file exists and pbs only", func(t *testing.T) {
		mc.statFn = func(name string) (os.FileInfo, error) {
			if name == legacyState {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
		mc.lookPathFn = func(file string) (string, error) {
			if file == "proxmox-backup-manager" {
				return "/bin/pbs", nil
			}
			return "", os.ErrNotExist
		}
		if !p.isTypeRegistered("pbs") {
			t.Error("expected registered via legacy pbs")
		}
	})

	t.Run("legacy exists but no products found", func(t *testing.T) {
		mc.statFn = func(name string) (os.FileInfo, error) {
			if name == legacyState {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
		mc.lookPathFn = func(file string) (string, error) { return "", os.ErrNotExist }
		if p.isTypeRegistered("pve") {
			t.Error("expected false")
		}
	})

	t.Run("nothing exists", func(t *testing.T) {
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		if p.isTypeRegistered("pve") {
			t.Error("expected false")
		}
	})
}

func TestProxmoxSetup_MarkAsRegistered_Errors(t *testing.T) {
	mc := &mockCollector{}
	p := &ProxmoxSetup{collector: mc, logger: zerolog.Nop(), stateDir: "/var/lib/pulse-agent"}

	t.Run("mkdir error", func(t *testing.T) {
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return fmt.Errorf("fail") }
		p.markAsRegistered() // should just walk away
	})

	t.Run("write error", func(t *testing.T) {
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return nil }
		mc.writeFileFn = func(f string, d []byte, m os.FileMode) error { return fmt.Errorf("fail") }
		p.markAsRegistered()
	})
}

func TestProxmoxSetup_MarkAsRegistered_EnforcesPrivatePermissions(t *testing.T) {
	mc := &mockCollector{}
	p := &ProxmoxSetup{collector: mc, logger: zerolog.Nop(), stateDir: "/var/lib/pulse-agent"}

	var gotDirPerm os.FileMode
	var gotFilePerm os.FileMode
	chmodPerms := make(map[string]os.FileMode)

	mc.mkdirAllFn = func(path string, perm os.FileMode) error {
		gotDirPerm = perm
		return nil
	}
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error {
		gotFilePerm = perm
		return nil
	}
	mc.chmodFn = func(name string, mode os.FileMode) error {
		chmodPerms[name] = mode
		return nil
	}

	p.markAsRegistered()

	if gotDirPerm != proxmoxStateDirPerm {
		t.Fatalf("MkdirAll perm = %o, want %o", gotDirPerm, proxmoxStateDirPerm)
	}
	if gotFilePerm != proxmoxStateFilePerm {
		t.Fatalf("WriteFile perm = %o, want %o", gotFilePerm, proxmoxStateFilePerm)
	}
	if chmodPerms["/var/lib/pulse-agent"] != proxmoxStateDirPerm {
		t.Fatalf("Chmod state dir = %o, want %o", chmodPerms["/var/lib/pulse-agent"], proxmoxStateDirPerm)
	}
	if chmodPerms["/var/lib/pulse-agent/proxmox-registered"] != proxmoxStateFilePerm {
		t.Fatalf("Chmod state file = %o, want %o", chmodPerms["/var/lib/pulse-agent/proxmox-registered"], proxmoxStateFilePerm)
	}
}

func TestProxmoxSetup_MarkTypeAsRegistered_Errors(t *testing.T) {
	mc := &mockCollector{}
	p := &ProxmoxSetup{collector: mc, logger: zerolog.Nop(), stateDir: "/var/lib/pulse-agent"}

	t.Run("mkdir error", func(t *testing.T) {
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return fmt.Errorf("fail") }
		p.markTypeAsRegistered("pve")
	})

	t.Run("write error", func(t *testing.T) {
		mc.mkdirAllFn = func(p string, m os.FileMode) error { return nil }
		mc.writeFileFn = func(f string, d []byte, m os.FileMode) error { return fmt.Errorf("fail") }
		p.markTypeAsRegistered("pve")
	})
}

func TestProxmoxSetup_MarkTypeAsRegistered_EnforcesPrivatePermissions(t *testing.T) {
	mc := &mockCollector{}
	p := &ProxmoxSetup{collector: mc, logger: zerolog.Nop(), stateDir: "/var/lib/pulse-agent"}

	var gotDirPerm os.FileMode
	var gotFilePerm os.FileMode
	chmodPerms := make(map[string]os.FileMode)
	targetFile := p.stateFileForType("pve")

	mc.mkdirAllFn = func(path string, perm os.FileMode) error {
		gotDirPerm = perm
		return nil
	}
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error {
		if filename != targetFile {
			t.Fatalf("write target file = %q, want %q", filename, targetFile)
		}
		gotFilePerm = perm
		return nil
	}
	mc.chmodFn = func(name string, mode os.FileMode) error {
		chmodPerms[name] = mode
		return nil
	}

	p.markTypeAsRegistered("pve")

	if gotDirPerm != proxmoxStateDirPerm {
		t.Fatalf("MkdirAll perm = %o, want %o", gotDirPerm, proxmoxStateDirPerm)
	}
	if gotFilePerm != proxmoxStateFilePerm {
		t.Fatalf("WriteFile perm = %o, want %o", gotFilePerm, proxmoxStateFilePerm)
	}
	if chmodPerms["/var/lib/pulse-agent"] != proxmoxStateDirPerm {
		t.Fatalf("Chmod state dir = %o, want %o", chmodPerms["/var/lib/pulse-agent"], proxmoxStateDirPerm)
	}
	if chmodPerms[targetFile] != proxmoxStateFilePerm {
		t.Fatalf("Chmod(%q) = %o, want %o", targetFile, chmodPerms[targetFile], proxmoxStateFilePerm)
	}
}

func TestProxmoxSetup_Run_TopLevel(t *testing.T) {
	newTopLevelCollector := func() *mockCollector {
		mc := &mockCollector{}
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		mc.mkdirAllFn = func(path string, perm os.FileMode) error { return nil }
		mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error { return nil }
		mc.dialTimeoutFn = func(network, address string, timeout time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		}
		return mc
	}

	t.Run("auto-detects and runs", func(t *testing.T) {
		mc := newTopLevelCollector()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/setup-script-url":
				publicURL := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, "pve", "https://10.0.0.1:8006", "setup-token-top-level")))
			case "/api/auto-register":
				var payload autoRegisterRequest
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("decode payload: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","message":"Node node-1 registered successfully at %s","action":"use_token","type":"%s","source":"agent","host":"%s","nodeId":"node-1","nodeName":"node-1","tokenId":"%s","tokenValue":"%s"}`, payload.Host, payload.Type, payload.Host, payload.TokenID, payload.TokenValue)))
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
		}))
		defer server.Close()

		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "", "host", "", t.TempDir(), false)
		p.retryBackoffs = []time.Duration{}
		mc.lookPathFn = func(file string) (string, error) {
			if file == "pvesh" {
				return "/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		}
		mc.statFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" {
				return "│ value │ v1 │", nil
			}
			return "", nil
		}

		res, err := p.Run(context.Background())
		if err != nil || res == nil || !res.Registered || res.ProxmoxType != "pve" {
			t.Fatalf("failed: %v (res: %v)", err, res)
		}
	})

	t.Run("invalid pulse URL fails fast", func(t *testing.T) {
		mc := newTopLevelCollector()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, "not-a-url", "token", "", "host", "", t.TempDir(), false)
		if _, err := p.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid pulse URL") {
			t.Fatalf("expected pulse URL validation error, got %v", err)
		}
	})

	t.Run("missing token still registers when auth is optional", func(t *testing.T) {
		mc := newTopLevelCollector()
		var gotPayload autoRegisterRequest
		requestCount := 0
		noTokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount++
			switch r.URL.Path {
			case "/api/setup-script-url":
				if gotToken := r.Header.Get("X-API-Token"); gotToken != "" {
					t.Fatalf("setup token auth header = %q, want empty", gotToken)
				}
				publicURL := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(canonicalSetupScriptURLResponseJSON(publicURL, "pve", "https://10.0.0.1:8006", "setup-token-optional")))
			case "/api/auto-register":
				if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
					t.Fatalf("decode payload: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"success","message":"Node node-1 registered successfully at %s","action":"use_token","type":"%s","source":"agent","host":"%s","nodeId":"node-1","nodeName":"node-1","tokenId":"%s","tokenValue":"%s"}`, gotPayload.Host, gotPayload.Type, gotPayload.Host, gotPayload.TokenID, gotPayload.TokenValue)))
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
		}))
		defer noTokenServer.Close()

		p := NewProxmoxSetup(zerolog.Nop(), noTokenServer.Client(), mc, noTokenServer.URL, " ", "", "host", "", t.TempDir(), false)
		p.retryBackoffs = []time.Duration{}
		mc.lookPathFn = func(file string) (string, error) {
			if file == "pvesh" {
				return "/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		}
		mc.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" {
				return "│ value │ optional-token │", nil
			}
			return "", nil
		}
		res, err := p.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res == nil || !res.Registered {
			t.Fatalf("expected proxmox setup to register without token, got %+v", res)
		}
		if gotPayload.AuthToken != "setup-token-optional" {
			t.Fatalf("authToken = %q, want %q", gotPayload.AuthToken, "setup-token-optional")
		}
		if requestCount != 4 {
			t.Fatalf("requestCount = %d, want 4 (reachability check plus registration)", requestCount)
		}
	})

	t.Run("invalid proxmox type fails fast", func(t *testing.T) {
		mc := newTopLevelCollector()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "token", "bad", "host", "", t.TempDir(), false)
		if _, err := p.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid proxmox type") {
			t.Fatalf("expected proxmox type validation error, got %v", err)
		}
	})
}

func TestObserverProxmoxSetupRequiresDestinationPlaintextOptIn(t *testing.T) {
	setup := NewProxmoxSetup(
		zerolog.Nop(),
		http.DefaultClient,
		nil,
		"http://203.0.113.10:7655",
		"observer-token",
		"pve",
		"node",
		"",
		t.TempDir(),
		false,
	).WithObserverPlaintextPolicy(false)

	if _, err := setup.Run(context.Background()); err == nil {
		t.Fatal("expected observer Proxmox setup to reject plaintext without destination opt-in")
	} else if !strings.Contains(err.Error(), "explicitly allows plaintext HTTP") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Helpers

type mockConn struct {
	net.Conn
	localAddr net.Addr
}

func (m *mockConn) LocalAddr() net.Addr { return m.localAddr }
func (m *mockConn) Close() error        { return nil }

// combinedProxmoxHostServer answers the RunAll traffic of a host running both
// PVE and PBS. blockedTypes are the products whose bootstrap grant the server
// refuses, so the same fixture drives both the clean combined install and the
// partial-refusal case.
func combinedProxmoxHostServer(t *testing.T, blockedTypes map[string]bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auto-register" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode auto-register payload: %v", err)
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		regType, _ := payload["type"].(string)
		host, _ := payload["host"].(string)
		w.Header().Set("Content-Type", "application/json")
		if check, _ := payload["checkRegistration"].(bool); check {
			_, _ = fmt.Fprintf(w, `{"registered":false,"sourceExists":false,"canRegister":%t}`, !blockedTypes[regType])
			return
		}
		if blockedTypes[regType] {
			http.Error(w, "agent token auth permits token updates for existing nodes only", http.StatusForbidden)
			return
		}
		tokenUser := proxmoxUserPVE
		if regType == "pbs" {
			tokenUser = proxmoxUserPBS
		}
		_, _ = fmt.Fprintf(w,
			`{"status":"success","message":"registered","action":"use_token","type":"%s","source":"agent","host":"%s","nodeId":"node-1","nodeName":"node-1","tokenId":"%s!%s","tokenValue":"v-%s"}`,
			regType, host, tokenUser, "pulse-node-1", regType)
	}))
}

// combinedProxmoxHostCollector mimics a machine with both Proxmox products
// installed, recording every state-file write so the markers RunAll publishes
// can be asserted without touching the real state dir.
func combinedProxmoxHostCollector(writes map[string]string) *mockCollector {
	mc := &mockCollector{}
	mc.lookPathFn = func(file string) (string, error) { return "/usr/sbin/" + file, nil }
	mc.statFn = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	mc.mkdirAllFn = func(string, os.FileMode) error { return nil }
	mc.chmodFn = func(string, os.FileMode) error { return nil }
	mc.writeFileFn = func(filename string, data []byte, _ os.FileMode) error {
		writes[filepath.Base(filename)] = string(data)
		return nil
	}
	mc.dialTimeoutFn = func(string, string, time.Duration) (net.Conn, error) {
		return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
	}
	mc.commandCombinedOutputFn = func(_ context.Context, name string, arg ...string) (string, error) {
		if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
			return "│ value │ v-pve │", nil
		}
		if name == "proxmox-backup-manager" && len(arg) > 1 && arg[1] == "generate-token" {
			return `{"value":"v-pbs"}`, nil
		}
		return "", nil
	}
	return mc
}

// TestRunAllCombinedHostRegistersBothTypes covers the officially supported
// PVE+PBS-on-one-machine deployment (#1644). The server now grants one
// bootstrap create per canonical type, so both legs must register, and RunAll
// must publish the detected-types marker the installer reads to decide how many
// outcomes to wait for before reporting.
func TestRunAllCombinedHostRegistersBothTypes(t *testing.T) {
	server := combinedProxmoxHostServer(t, nil)
	defer server.Close()

	writes := make(map[string]string)
	mc := combinedProxmoxHostCollector(writes)
	p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "install-token", "", "node-1", "", "/state", false)
	p.retryBackoffs = []time.Duration{}

	results, err := p.RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want one per detected product: %#v", len(results), results)
	}
	registered := map[string]bool{}
	for _, result := range results {
		if !result.Registered {
			t.Fatalf("%s was not registered: %#v", result.ProxmoxType, result)
		}
		registered[result.ProxmoxType] = true
	}
	if !registered["pve"] || !registered["pbs"] {
		t.Fatalf("registered types = %v, want both pve and pbs", registered)
	}

	if got := writes["proxmox-detected-types"]; got != "pve\npbs\n" {
		t.Fatalf("detected-types marker = %q, want both products one per line", got)
	}
	for _, marker := range []string{"proxmox-pve-registered", "proxmox-pbs-registered"} {
		if _, ok := writes[marker]; !ok {
			t.Fatalf("RunAll did not write %s; writes = %v", marker, writes)
		}
	}
}

// TestRunAllReportsPartialProxmoxFailure pins that one product's genuine
// refusal no longer erases the other's success: the working product is still
// registered and returned, the refusal is still recorded in its own blocked
// marker, and RunAll does not report the whole setup as failed.
func TestRunAllReportsPartialProxmoxFailure(t *testing.T) {
	server := combinedProxmoxHostServer(t, map[string]bool{"pbs": true})
	defer server.Close()

	stateDir := t.TempDir()
	writes := make(map[string]string)
	mc := combinedProxmoxHostCollector(writes)
	var logs strings.Builder
	p := NewProxmoxSetup(zerolog.New(&logs), server.Client(), mc, server.URL, "install-token", "", "node-1", "", stateDir, false)
	p.retryBackoffs = []time.Duration{}

	results, err := p.RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll returned an error for a partially successful combined host: %v", err)
	}
	if len(results) != 1 || results[0].ProxmoxType != "pve" || !results[0].Registered {
		t.Fatalf("results = %#v, want the pve registration to survive the pbs refusal", results)
	}
	if _, ok := writes["proxmox-pve-registered"]; !ok {
		t.Fatalf("pve registration marker missing; writes = %v", writes)
	}

	blocked, readErr := os.ReadFile(filepath.Join(stateDir, "proxmox-pbs-registration-blocked"))
	if readErr != nil {
		t.Fatalf("read pbs registration-blocked marker: %v", readErr)
	}
	if !strings.Contains(string(blocked), "Settings -> Infrastructure") {
		t.Fatalf("pbs blocked marker lacks operator remediation: %s", blocked)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "proxmox-pve-registration-blocked")); !os.IsNotExist(err) {
		t.Fatalf("pve was marked blocked despite registering (stat err = %v)", err)
	}
	if !strings.Contains(logs.String(), "the remaining products were registered") {
		t.Fatalf("partial failure summary missing from logs: %s", logs.String())
	}
}

// TestRunAllFailsWhenEveryDetectedTypeFails keeps a fully denied combined host
// loud: with nothing registered there is no partial success to protect, so the
// caller must see an error rather than an empty, silent result set.
func TestRunAllFailsWhenEveryDetectedTypeFails(t *testing.T) {
	server := combinedProxmoxHostServer(t, map[string]bool{"pve": true, "pbs": true})
	defer server.Close()

	stateDir := t.TempDir()
	writes := make(map[string]string)
	mc := combinedProxmoxHostCollector(writes)
	p := NewProxmoxSetup(zerolog.Nop(), server.Client(), mc, server.URL, "install-token", "", "node-1", "", stateDir, false)
	p.retryBackoffs = []time.Duration{}

	results, err := p.RunAll(context.Background())
	if err == nil {
		t.Fatal("RunAll returned nil error when every detected Proxmox product was refused")
	}
	for _, want := range []string{"pve", "pbs"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("RunAll error %v does not name the failed %s product", err, want)
		}
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want none", results)
	}
}

func TestProxmoxSetupFetchTokenAcceptsCoherentPrivateOrLegacyServerTransport(t *testing.T) {
	for _, product := range []string{"pve", "pbs"} {
		for _, mode := range []string{"private", "legacy", "mixed"} {
			t.Run(product+"_"+mode, func(t *testing.T) {
				base, host, token := "https://pulse.example", "https://node.example:8006", "setup-token-123"
				var artifact map[string]any
				if err := json.Unmarshal([]byte(canonicalSetupScriptURLResponseJSON(base, product, host, token)), &artifact); err != nil {
					t.Fatal(err)
				}
				if mode != "legacy" {
					command := `curl -fsSL '` + artifact["url"].(string) + `' -o "$install_script"; if [ "$(id -u)" -eq 0 ]; then :; elif command -v sudo >/dev/null 2>&1; then :; fi; PULSE_SETUP_TOKEN_FILE="$token_file" bash "$install_script"`
					artifact["downloadURL"] = artifact["url"]
					artifact["command"] = command
					artifact["commandWithEnv"] = command
					artifact["commandWithoutEnv"] = command
					if mode == "mixed" {
						artifact["commandWithEnv"] = canonicalSetupScriptCommand(artifact["url"].(string), token)
					}
				}
				body, err := json.Marshal(artifact)
				if err != nil {
					t.Fatal(err)
				}
				p := &ProxmoxSetup{pulseURL: base, httpClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path != "/api/setup-script-url" {
						t.Errorf("unexpected endpoint %s", req.URL.Path)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
				})}}
				got, err := p.fetchSetupToken(context.Background(), proxmoxProductType(product), host)
				if mode == "mixed" {
					if err == nil {
						t.Fatal("mixed private/legacy credential transport accepted")
					}
					return
				}
				if err != nil || got != token {
					t.Fatalf("%s metadata refused: %v", mode, err)
				}
			})
		}
	}
}

func TestProxmoxSetupUnprivilegedPreprovisionedSkipsCLIAndHealthCheck(t *testing.T) {
	for _, tc := range []struct {
		name      string
		target    string
		hasCLI    bool
		useParent bool
	}{
		{name: "pve_with_cli", target: "pve", hasCLI: true},
		{name: "pbs_without_cli_in_path", target: "pbs", hasCLI: false},
		{name: "observer_fallback_to_primary_dir", target: "pve", hasCLI: true, useParent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primaryDir := t.TempDir()
			setupDir := primaryDir
			fallbackDir := ""
			if tc.useParent {
				setupDir = filepath.Join(primaryDir, "observers", "obs-1")
				fallbackDir = primaryDir
			}
			const secret = "preplaced-super-secret-value"
			tokenID := "pulse-monitor@" + tc.target + "!manual-ro"
			if err := SaveLocalProxmoxProxyCredential(primaryDir, tc.target, tokenID, secret); err != nil {
				t.Fatalf("SaveLocalProxmoxProxyCredential: %v", err)
			}

			var httpCalls, cliCalls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpCalls++
				http.Error(w, "unexpected server call", http.StatusInternalServerError)
			}))
			defer server.Close()

			mc := &mockCollector{
				goos: "linux",
				lookPathFn: func(file string) (string, error) {
					if tc.hasCLI && file == "pvesh" {
						return "/usr/bin/pvesh", nil
					}
					return "", os.ErrNotExist
				},
				statFn: func(string) (os.FileInfo, error) {
					// Pretend a stale registered marker exists from an earlier root install.
					return nil, nil
				},
				commandCombinedOutputFn: func(context.Context, string, ...string) (string, error) {
					cliCalls++
					return "", os.ErrPermission
				},
			}

			var logs bytes.Buffer
			setup := NewProxmoxSetup(zerolog.New(&logs).Level(zerolog.InfoLevel), server.Client(), &uidOverrideCollector{SystemCollector: mc, uid: 1000}, server.URL, "mon-only-token", "", "pve-node-1", "", setupDir, false).
				WithFallbackStateDir(fallbackDir)
			setup.retryBackoffs = []time.Duration{}

			results, err := setup.RunAll(context.Background())
			if err != nil {
				t.Fatalf("RunAll() error = %v", err)
			}
			if len(results) != 0 {
				t.Fatalf("RunAll() results = %#v, want empty", results)
			}

			hcResults, err := setup.RunHealthCheck(context.Background())
			if err != nil {
				t.Fatalf("RunHealthCheck() error = %v", err)
			}
			if len(hcResults) != 0 {
				t.Fatalf("RunHealthCheck() results = %#v, want empty", hcResults)
			}

			if cliCalls != 0 {
				t.Fatalf("expected 0 CLI calls, got %d", cliCalls)
			}
			if httpCalls != 0 {
				t.Fatalf("expected 0 auto-register HTTP calls, got %d", httpCalls)
			}
			logText := logs.String()
			if !strings.Contains(logText, "Using pre-provisioned local Proxmox proxy credentials") || !strings.Contains(logText, tokenID) {
				t.Fatalf("expected Info log confirming pre-provisioned proxy credential, got:\n%s", logText)
			}
			if strings.Contains(logText, secret) {
				t.Fatalf("pre-provisioned secret leaked to logs:\n%s", logText)
			}
		})
	}
}

func TestProxmoxSetupUnprivilegedWithoutPreprovisionedCredentialReturnsActionableError(t *testing.T) {
	server := combinedProxmoxHostServer(t, nil)
	defer server.Close()

	stateDir := t.TempDir()
	var cliCalls int
	mc := &mockCollector{
		goos: "linux",
		lookPathFn: func(file string) (string, error) {
			if file == "pvesh" {
				return "/usr/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		},
		statFn: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		dialTimeoutFn: func(string, string, time.Duration) (net.Conn, error) {
			return &mockConn{localAddr: &net.UDPAddr{IP: net.ParseIP("10.0.0.1")}}, nil
		},
		commandCombinedOutputFn: func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "pveum" || name == "proxmox-backup-manager" {
				cliCalls++
			}
			return "", os.ErrPermission
		},
	}

	setup := NewProxmoxSetup(zerolog.Nop(), server.Client(), &uidOverrideCollector{SystemCollector: mc, uid: 1000}, server.URL, "install-token", "", "node-1", "", stateDir, false)
	setup.retryBackoffs = []time.Duration{}

	_, err := setup.RunAll(context.Background())
	if err == nil {
		t.Fatal("expected actionable error when running unprivileged without pre-placed credential")
	}
	if cliCalls != 0 {
		t.Fatalf("expected 0 pveum calls when unprivileged, got %d", cliCalls)
	}
	if !strings.Contains(err.Error(), "requires root privileges") || !strings.Contains(err.Error(), "proxmox-pve-proxy.json") {
		t.Fatalf("error = %q, want root/pre-place guidance", err.Error())
	}
}

func TestProxmoxSetupPrivilegedStillRotatesEvenWhenLocalProxyFileExists(t *testing.T) {
	server := combinedProxmoxHostServer(t, nil)
	defer server.Close()

	stateDir := t.TempDir()
	if err := SaveLocalProxmoxProxyCredential(stateDir, "pve", "pulse-monitor@pve!old", "old-secret"); err != nil {
		t.Fatalf("SaveLocalProxmoxProxyCredential: %v", err)
	}

	writes := make(map[string]string)
	mc := combinedProxmoxHostCollector(writes)
	mc.lookPathFn = func(file string) (string, error) {
		if file == "pvesh" {
			return "/usr/bin/pvesh", nil
		}
		return "", os.ErrNotExist
	}
	setup := NewProxmoxSetup(zerolog.Nop(), server.Client(), &uidOverrideCollector{SystemCollector: mc, uid: 0}, server.URL, "install-token", "", "node-1", "", stateDir, false)
	setup.retryBackoffs = []time.Duration{}

	results, err := setup.RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll() privileged error = %v", err)
	}
	if len(results) != 1 || !results[0].Registered {
		t.Fatalf("expected privileged RunAll to rotate and register, got %#v", results)
	}
	_, tokenVal, err := LoadLocalProxmoxProxyCredential(stateDir, "pve")
	if err != nil || tokenVal != "v-pve" {
		t.Fatalf("expected refreshed local proxy credential v-pve, got %q (err=%v)", tokenVal, err)
	}
}
