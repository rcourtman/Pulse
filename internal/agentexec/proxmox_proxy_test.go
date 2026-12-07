package agentexec

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestValidateProxmoxAPIProxyPayload(t *testing.T) {
	valid := ProxmoxAPIProxyPayload{
		RequestID: "req-1",
		Target:    "PVE",
		Path:      "/api2/json/nodes",
		Query:     "full=1",
	}
	if err := ValidateProxmoxAPIProxyPayload(&valid); err != nil {
		t.Fatalf("unexpected error for valid payload: %v", err)
	}
	if valid.Target != ProxmoxProxyTargetPVE {
		t.Fatalf("Target=%q, want %q", valid.Target, ProxmoxProxyTargetPVE)
	}
	if valid.TimeoutSeconds != defaultProxmoxProxyTimeoutSeconds {
		t.Fatalf("TimeoutSeconds=%d, want %d", valid.TimeoutSeconds, defaultProxmoxProxyTimeoutSeconds)
	}

	cases := []struct {
		name    string
		payload ProxmoxAPIProxyPayload
	}{
		{"missing request_id", ProxmoxAPIProxyPayload{Target: "pve", Path: "/api2/json/nodes"}},
		{"unknown target", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pmg", Path: "/api2/json/nodes"}},
		{"non api2 path", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pve", Path: "/etc/passwd"}},
		{"path traversal", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pve", Path: "/api2/json/../secret"}},
		{"query in path", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pve", Path: "/api2/json/nodes?x=1"}},
		{"at sign in path", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pve", Path: "/api2/json/@evil"}},
		{"control char in path", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pve", Path: "/api2/json/nodes\r\n"}},
		{"control char in query", ProxmoxAPIProxyPayload{RequestID: "r1", Target: "pbs", Path: "/api2/json/version", Query: "a=1\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.payload
			if err := ValidateProxmoxAPIProxyPayload(&p); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestProxmoxProxyRoundTripper_EnforcesGETAndDecompressesBody(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	_, _ = gz.Write([]byte(`{"data":[{"node":"pve1","status":"online"}]}`))
	_ = gz.Close()

	var capturedReq ProxmoxAPIProxyPayload
	rt := &ProxmoxProxyRoundTripper{
		agentID: "agent-pve-1",
		target:  ProxmoxProxyTargetPVE,
		proxyFn: func(ctx context.Context, agentID string, req ProxmoxAPIProxyPayload) (*ProxmoxAPIProxyResultPayload, error) {
			if agentID != "agent-pve-1" {
				t.Fatalf("agentID=%q, want agent-pve-1", agentID)
			}
			capturedReq = req
			return &ProxmoxAPIProxyResultPayload{
				RequestID:      req.RequestID,
				StatusCode:     http.StatusOK,
				ContentType:    "application/json",
				BodyGzipBase64: base64.StdEncoding.EncodeToString(compressed.Bytes()),
			}, nil
		},
	}

	// Non-GET requests must be refused immediately.
	postReq, _ := http.NewRequest(http.MethodPost, "https://127.0.0.1:8006/api2/json/nodes/pve1/qemu", strings.NewReader("vmid=100"))
	if _, err := rt.RoundTrip(postReq); err == nil || !strings.Contains(err.Error(), "only allows GET") {
		t.Fatalf("expected GET-only refusal, got %v", err)
	}

	// Valid GET request succeeds and returns decompressed JSON.
	getReq, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1:8006/api2/json/nodes?full=1", nil)
	resp, err := rt.RoundTrip(getReq)
	if err != nil {
		t.Fatalf("RoundTrip GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode=%d, want 200", resp.StatusCode)
	}
	if capturedReq.Path != "/api2/json/nodes" || capturedReq.Query != "full=1" {
		t.Fatalf("unexpected captured req: %+v", capturedReq)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !strings.Contains(string(body), `"node":"pve1"`) {
		t.Fatalf("unexpected body %q", string(body))
	}
}
