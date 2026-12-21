package pulsecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/spf13/cobra"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTopologyCommand_HelpDoesNotLeakEnvToken(t *testing.T) {
	t.Parallel()
	const sentinel = "sentinel-secret-token-99999"
	const secretAPIURL = "https://admin:topsecret@private-pulse.corp.internal:7655"
	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{
			Getenv: func(k string) string {
				switch k {
				case "PULSE_API_TOKEN":
					return sentinel
				case "PULSE_API_URL":
					return secretAPIURL
				default:
					return ""
				}
			},
		},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--anonymize", "--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute topology --help: %v", err)
	}
	for _, forbidden := range []string{sentinel, "private-pulse.corp.internal", "topsecret"} {
		if strings.Contains(out.String(), forbidden) {
			t.Fatalf("topology --help leaked %q:\n%s", forbidden, out.String())
		}
	}
}

func TestTopologyCommand_JSONAndQueryParams(t *testing.T) {
	t.Parallel()
	var gotPath string
	var gotQuery string
	var gotAuth string
	var gotSurface string

	payload := unified.TopologySnapshot{
		GeneratedAt: time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC),
		Anonymized:  true,
		Summary:     unified.TopologySummary{NodeCount: 2, EdgeCount: 1, NetworkCount: 1, HostCount: 1, WorkloadCount: 1},
		Networks:    []unified.TopologyNetwork{{ID: "net-1", Label: "Network 1", Kind: "subnet", MemberCount: 2, MemberIDs: []string{"node-1", "node-2"}}},
		Nodes: []unified.TopologyNode{
			{ID: "node-1", Name: "Host 1", Type: "agent", Platform: "proxmox", Status: "online"},
			{ID: "node-2", Name: "VM 1", Type: "vm", Platform: "proxmox", Status: "online", ParentID: "node-1", ParentName: "Host 1"},
		},
		Edges: []unified.TopologyEdge{
			{ID: "e1", SourceID: "node-2", TargetID: "node-1", Type: "runs_on", Direction: "directed", Source: "parent", EvidenceKind: "configured"},
		},
		Exposed: []unified.TopologyExposure{},
	}
	raw, _ := json.Marshal(payload)

	client := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotPath = req.URL.Path
		gotQuery = req.URL.RawQuery
		gotAuth = req.Header.Get("Authorization")
		gotSurface = req.Header.Get(agentcapabilities.AgentSurfaceHeader)
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(raw)),
		}, nil
	})

	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{
			HTTPClient: client,
			Getenv: func(k string) string {
				switch k {
				case "PULSE_API_URL":
					return "http://pulse.local:7655"
				case "PULSE_API_TOKEN":
					return "tok-123"
				default:
					return ""
				}
			},
		},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--resource-id", "w1", "--platform", "proxmox", "--limit", "50", "--anonymize"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute topology json: %v", err)
	}

	if gotPath != "/api/agent/topology" {
		t.Fatalf("path = %q, want /api/agent/topology", gotPath)
	}
	if gotAuth != "Bearer tok-123" {
		t.Fatalf("Authorization = %q, want Bearer tok-123", gotAuth)
	}
	if gotSurface != agentcapabilities.AgentSurfacePulseCLI {
		t.Fatalf("%s = %q, want %q", agentcapabilities.AgentSurfaceHeader, gotSurface, agentcapabilities.AgentSurfacePulseCLI)
	}
	for _, wantParam := range []string{"resourceId=w1", "platform=proxmox", "limit=50", "anonymize=true"} {
		if !strings.Contains(gotQuery, wantParam) {
			t.Fatalf("query %q missing %q", gotQuery, wantParam)
		}
	}
	if !strings.Contains(out.String(), `"runs_on"`) {
		t.Fatalf("expected runs_on in JSON output: %s", out.String())
	}
}

func TestTopologyCommand_AnonymizeFailsClosedWhenServerUnredacted(t *testing.T) {
	t.Parallel()
	payload := unified.TopologySnapshot{
		GeneratedAt: time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC),
		Anonymized:  false,
		Nodes:       []unified.TopologyNode{{ID: "h1", Name: "secret-pve1", Type: "agent", Platform: "proxmox", Status: "online"}},
		Networks:    []unified.TopologyNetwork{},
		Edges:       []unified.TopologyEdge{},
		Exposed:     []unified.TopologyExposure{},
	}
	raw, _ := json.Marshal(payload)

	client := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(raw)),
		}, nil
	})

	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{HTTPClient: client, Getenv: func(string) string { return "" }},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--token", "tok-1", "--anonymize"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "anonymized=true") {
		t.Fatalf("expected anonymize fail-closed error, got %v", err)
	}
	if strings.Contains(out.String(), "secret-pve1") {
		t.Fatalf("unredacted output was printed despite fail-closed check: %s", out.String())
	}
}

func TestTopologyCommand_MarkdownEscapesMarkupAndControls(t *testing.T) {
	t.Parallel()
	payload := unified.TopologySnapshot{
		GeneratedAt: time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC),
		Summary:     unified.TopologySummary{FocusResourceID: "vm:`evil`\x1b[31m", NodeCount: 2, EdgeCount: 1, NetworkCount: 1, ExposedCount: 1, HostCount: 1, WorkloadCount: 1},
		Networks:    []unified.TopologyNetwork{{ID: "net:10.0.0.0/24", Label: "10.0.0.0/24", Kind: "subnet", CIDR: "10.0.0.0/24", MemberCount: 2, MemberIDs: []string{"h1", "w1"}}},
		Nodes: []unified.TopologyNode{
			{ID: "h1", Name: "pve1", Type: "agent", Platform: "proxmox", Status: "online", Addresses: []string{"10.0.0.10"}},
			{ID: "w1", Name: "[click](http://evil)<script>\x1b[2J\nline2", Type: "app-container", Platform: "docker", Status: "online", ParentID: "h1", ParentName: "pve1"},
		},
		Edges: []unified.TopologyEdge{
			{ID: "e1", SourceID: "w1", TargetID: "h1", Type: "runs_on", Direction: "directed", Source: "parent", EvidenceKind: "configured"},
		},
		Exposed: []unified.TopologyExposure{
			{ResourceID: "w1", ResourceName: "jellyfin", ProxyID: "t1", ProxyName: "traefik", Kind: "traefik", Hosts: []string{"media.example.com"}},
		},
	}
	raw, _ := json.Marshal(payload)

	client := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(raw)),
		}, nil
	})

	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{HTTPClient: client, Getenv: func(string) string { return "" }},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--api-url", "http://127.0.0.1:7655", "--token", "tok-1", "--format", "markdown"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute topology markdown: %v", err)
	}

	text := out.String()
	for _, want := range []string{"# Infrastructure Topology", "## Networks", "## Nodes", "## Dependencies", "## Exposed Services", `\[click\]`, `\<script\>`, "media.example.com"} {
		if !strings.Contains(text, want) {
			t.Errorf("markdown output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") {
		t.Errorf("markdown output retained raw ANSI escape control char:\n%q", text)
	}
	if strings.Contains(text, "[click](http://evil)") || strings.Contains(text, "<script>") {
		t.Errorf("markdown output retained unescaped link or HTML:\n%s", text)
	}
}

func TestTopologyCommand_ValidationErrors(t *testing.T) {
	t.Parallel()
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{Getenv: func(string) string { return "" }},
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--format", "xml", "--token", "tok"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "invalid format") {
		t.Fatalf("expected invalid format error, got %v", err)
	}

	cmd2 := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{Getenv: func(string) string { return "" }},
	})
	cmd2.SetOut(&out)
	cmd2.SetErr(&out)
	cmd2.SetArgs([]string{"topology"})
	if err := cmd2.Execute(); err == nil || !strings.Contains(err.Error(), "api token is required") {
		t.Fatalf("expected missing token error, got %v", err)
	}
}

func TestTopologyCommand_AnonymizeRedactsErrorsAndStripsUnicodeControls(t *testing.T) {
	t.Parallel()
	// Non-2xx error body must NOT be echoed when --anonymize is requested.
	errClient := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(bytes.NewBufferString("secret-prod-pve.lan 10.42.0.9 failed")),
		}, nil
	})
	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{HTTPClient: errClient, Getenv: func(string) string { return "" }},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--token", "tok-1", "--anonymize"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	if strings.Contains(err.Error(), "secret-prod-pve.lan") || strings.Contains(err.Error(), "10.42.0.9") {
		t.Fatalf("CLI leaked raw server error body under --anonymize: %v", err)
	}

	// Markdown must strip Unicode C1 controls (U+009B) and bidi override (U+202E).
	var md bytes.Buffer
	snap := unified.TopologySnapshot{
		Summary: unified.TopologySummary{NodeCount: 1},
		Nodes: []unified.TopologyNode{
			{ID: "n1", Name: "safe31m‮evil", Type: "vm", Platform: "proxmox", Status: "online"},
		},
	}
	if err := writeTopologyMarkdown(&md, snap); err != nil {
		t.Fatalf("writeTopologyMarkdown: %v", err)
	}
	if strings.ContainsRune(md.String(), '') || strings.ContainsRune(md.String(), '‮') {
		t.Fatalf("markdown retained C1 or bidi override runes: %q", md.String())
	}
}

func TestTopologyCommand_AnonymizeScrubsHostileErrorEnvelopeCode(t *testing.T) {
	t.Parallel()
	hostileClient := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"error":"secret-envelope-host.lan 10.8.8.8","message":"boom"}`
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(body)),
		}, nil
	})
	var out bytes.Buffer
	cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
		Topology: &TopologyDeps{HTTPClient: hostileClient, Getenv: func(string) string { return "" }},
	})
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"topology", "--token", "tok-1", "--anonymize"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "secret-envelope-host.lan") || strings.Contains(err.Error(), "10.8.8.8") {
		t.Fatalf("CLI echoed non-allowlisted error code under --anonymize: %v", err)
	}
}

func TestTopologyCommand_AnonymizeRedactsTransportDecodeAndWhitespaceCode(t *testing.T) {
	t.Parallel()
	newCmd := func(client HTTPDoer) *cobra.Command {
		var out bytes.Buffer
		cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
			Topology: &TopologyDeps{HTTPClient: client, Getenv: func(string) string { return "" }},
		})
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		return cmd
	}

	t.Run("transport error redacts URL and filters", func(t *testing.T) {
		cmd := newCmd(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("Get %q: dial tcp 10.77.88.99:7655: i/o timeout", req.URL.String())
		}))
		cmd.SetArgs([]string{
			"topology",
			"--api-url", "https://secret-pulse.corp.lan:7655",
			"--token", "tok",
			"--resource-id", "pve:node:secret-node-99",
			"--network", "10.77.88.0/24",
			"--anonymize",
		})
		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected transport error")
		}
		for _, forbidden := range []string{"secret-pulse.corp.lan", "secret-node-99", "10.77.88.99", "10.77.88.0"} {
			if strings.Contains(err.Error(), forbidden) {
				t.Errorf("CLI anonymized transport error leaked %q: %v", forbidden, err)
			}
		}
	})

	t.Run("invalid generatedAt timestamp does not leak raw server value when unredacted or redacted", func(t *testing.T) {
		for _, body := range []string{
			`{"anonymized":false,"generatedAt":"secret-host-in-ts.corp.lan","nodes":[]}`,
			`{"anonymized":true,"generatedAt":"secret-host-in-ts.corp.lan","nodes":[]}`,
		} {
			cmd := newCmd(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}))
			cmd.SetArgs([]string{"topology", "--api-url", "http://127.0.0.1:7655", "--token", "tok", "--anonymize"})
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for body %s", body)
			}
			if strings.Contains(err.Error(), "secret-host-in-ts.corp.lan") {
				t.Errorf("CLI decode error leaked server generatedAt string: %v", err)
			}
		}
	})

	t.Run("padded allowlisted error code emits canonical trimmed code", func(t *testing.T) {
		cmd := newCmd(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := `{"error":"\tunauthorized\n","message":"secret-host.corp.lan"}`
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}))
		cmd.SetArgs([]string{"topology", "--api-url", "http://127.0.0.1:7655", "--token", "tok", "--anonymize"})
		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected HTTP error")
		}
		if err.Error() != "topology request failed: 401 (unauthorized)" {
			t.Errorf("CLI error = %q, want %q", err.Error(), "topology request failed: 401 (unauthorized)")
		}
	})
}

func TestTopologyCommand_RejectsPositionalArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		argv      []string
		forbidden string
	}{
		{[]string{"topology", "anonymize=true", "--token", "tok"}, "anonymize=true"},
		{[]string{"topology", "pve:node:private-host", "--token", "tok"}, "pve:node:private-host"},
		{[]string{"topology", "--anonymize", "pve:node:private-host", "--token", "tok"}, "pve:node:private-host"},
		{[]string{"topology", "--anonymize", "--format", "pve:node:private-host", "--token", "tok"}, "pve:node:private-host"},
		{[]string{"topology", "--anonymize", "--limit", "pve:node:private-host", "--token", "tok"}, "pve:node:private-host"},
	} {
		called := false
		var stdout, stderr bytes.Buffer
		cmd := NewRootCommand(CommandSpec{Use: "pulse"}, RuntimeSpec{}, CommandDeps{
			Topology: &TopologyDeps{
				HTTPClient: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					called = true
					return nil, fmt.Errorf("unexpected HTTP call")
				}),
				Getenv: func(string) string { return "" },
			},
		})
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs(tc.argv)
		err := cmd.Execute()
		if err == nil {
			t.Errorf("argv %v: expected error for positional argument, got nil", tc.argv)
			continue
		}
		if called {
			t.Errorf("argv %v: HTTP client must not be called when positional arguments are passed", tc.argv)
		}
		if stdout.Len() != 0 {
			t.Errorf("argv %v: expected empty stdout, got %q", tc.argv, stdout.String())
		}
		if strings.Contains(err.Error(), tc.forbidden) {
			t.Errorf("argv %v: positional-arg error echoed %q: %v", tc.argv, tc.forbidden, err)
		}
		if strings.Contains(stderr.String(), tc.forbidden) {
			t.Errorf("argv %v: positional-arg stderr echoed %q: %s", tc.argv, tc.forbidden, stderr.String())
		}
	}
}
