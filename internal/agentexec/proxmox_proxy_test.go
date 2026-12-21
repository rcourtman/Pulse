package agentexec

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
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

func TestHandleProxmoxProxyWebSocketIsolatesReadOnlySessionsFromCommandDispatch(t *testing.T) {
	// Command validator rejects everything; read-only proxy validator admits the monitoring token.
	srv := NewServer(func(token, agentID, hostname string) bool {
		return false
	})
	defer srv.Shutdown()
	srv.SetProxmoxProxyAdmissionValidator(func(token, agentID, hostname string) (AgentAdmission, bool) {
		if token != "monitoring-only-token" || agentID != "agent-ro-1" {
			return AgentAdmission{}, false
		}
		return AgentAdmission{
			OrganizationID: "org-acme",
			TokenID:        "tok-mon-1",
			TokenHash:      "hash-mon-1",
			AgentID:        agentID,
			Hostname:       hostname,
			RuntimeRole:    "monitoring_collector",
		}, true
	}, nil)

	ts := httptest.NewServer(http.HandlerFunc(srv.HandleProxmoxProxyWebSocket))
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": []string{ts.URL}})
	if err != nil {
		t.Fatalf("dial proxmox proxy ws: %v", err)
	}
	defer conn.Close()

	regMsg, err := NewMessage(MsgTypeAgentRegister, "", AgentRegisterPayload{
		AgentID:  "agent-ro-1",
		Hostname: "pve-acme-1",
		Version:  "6.11.0-test",
		Platform: "linux",
		Token:    "monitoring-only-token",
	})
	if err != nil {
		t.Fatalf("NewMessage register: %v", err)
	}
	if err := conn.WriteJSON(regMsg); err != nil {
		t.Fatalf("write register: %v", err)
	}
	var ack Message
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatalf("read register ack: %v", err)
	}
	var regResp RegisteredPayload
	if err := ack.DecodePayload(&regResp); err != nil || !regResp.Success {
		t.Fatalf("expected successful proxy registration, got err=%v resp=%+v", err, regResp)
	}

	if !srv.IsProxmoxProxyConnectedForOrganization("org-acme", "agent-ro-1") {
		t.Fatal("expected read-only proxy agent to be connected in org-acme")
	}
	if srv.IsAgentConnectedForOrganization("org-acme", "agent-ro-1") {
		t.Fatal("read-only proxy agent must never appear in command-execution agent map")
	}
	if got := srv.GetConnectedAgentsForOrganization("org-acme"); len(got) != 0 {
		t.Fatalf("expected zero command-eligible agents, got %+v", got)
	}
	if _, err := srv.ForOrganization("org-acme").ExecuteCommand(context.Background(), "agent-ro-1", ExecuteCommandPayload{
		Command: "id",
	}); err == nil {
		t.Fatal("ExecuteCommand must refuse read-only proxy sessions")
	}

	// Answer one proxmox_api_proxy request over the read-only socket.
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	_, _ = gz.Write([]byte(`{"data":[{"node":"pve-acme-1","status":"online"}]}`))
	_ = gz.Close()

	go func() {
		var incoming Message
		if err := conn.ReadJSON(&incoming); err != nil {
			return
		}
		if incoming.Type != MsgTypeProxmoxAPIProxy {
			return
		}
		var req ProxmoxAPIProxyPayload
		if err := json.Unmarshal(incoming.Payload, &req); err != nil {
			return
		}
		reply, _ := NewMessage(MsgTypeProxmoxAPIProxyResult, req.RequestID, ProxmoxAPIProxyResultPayload{
			RequestID:      req.RequestID,
			StatusCode:     http.StatusOK,
			ContentType:    "application/json",
			BodyGzipBase64: base64.StdEncoding.EncodeToString(compressed.Bytes()),
		})
		_ = conn.WriteJSON(reply)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := srv.ForOrganization("org-acme").ProxyProxmoxAPI(ctx, "agent-ro-1", ProxmoxAPIProxyPayload{
		Target: ProxmoxProxyTargetPVE,
		Path:   "/api2/json/nodes",
	})
	if err != nil {
		t.Fatalf("ProxyProxmoxAPI over read-only channel failed: %v", err)
	}
	if res.StatusCode != http.StatusOK || res.BodyGzipBase64 == "" {
		t.Fatalf("unexpected proxy result: %+v", res)
	}
}
