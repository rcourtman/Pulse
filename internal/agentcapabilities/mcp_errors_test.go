package agentcapabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serveMCPLine(t *testing.T, baseURL, line string) map[string]any {
	t.Helper()
	server := MCPManifestToolServer{
		Client:    http.DefaultClient,
		BaseURL:   baseURL,
		Token:     "token",
		SurfaceID: SurfaceIDPulseMCP,
		Manifest:  CanonicalManifest(),
	}
	var out bytes.Buffer
	err := ServeJSONRPCLines(context.Background(), strings.NewReader(line+"\n"), func(ctx context.Context, req JSONRPCRequest) JSONRPCResponse {
		return DispatchMCPToolServerRequest(ctx, req, server.Handlers(nil))
	}, func(resp JSONRPCResponse) error { return WriteJSONRPCMessage(&out, resp) })
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("%s: response %q: %v", line, out.String(), err)
	}
	return resp
}

func TestMCPReportsCallerMistakesWithTheirOwnCodes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request that cannot work must not reach Pulse")
	}))
	defer upstream.Close()

	cases := []struct {
		line    string
		code    float64
		message string
		id      any
	}{
		{`{"jsonrpc":`, JSONRPCErrorParse, "malformed", nil},
		{`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, JSONRPCErrorInvalidRequest, "batch requests are not supported", nil},
		{`"ping"`, JSONRPCErrorInvalidRequest, "malformed", nil},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`, JSONRPCErrorInvalidParams, "unknown tool: nope", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`, JSONRPCErrorInvalidParams, "tools/call params", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_resource_context","arguments":{}}}`, JSONRPCErrorInvalidParams, "missing path argument(s): resourceId", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_fleet_context","arguments":{"bogus":"x"}}}`, JSONRPCErrorInvalidParams, "bogus", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_operator_state","arguments":{"resourceId":"vm-1","intentionalyOffline":true}}}`, JSONRPCErrorInvalidParams, "intentionallyOffline", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"file:///etc/hosts"}}`, JSONRPCErrorInvalidParams, "unsupported resource URI", 1.0},
		{`{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"nope"}}`, JSONRPCErrorInvalidParams, "unknown prompt", 1.0},
	}
	for _, tc := range cases {
		resp := serveMCPLine(t, upstream.URL, tc.line)
		id, hasID := resp["id"]
		if !hasID || id != tc.id {
			t.Errorf("%s: id = %v (present %v); want %v", tc.line, id, hasID, tc.id)
		}
		rpcErr, _ := resp["error"].(map[string]any)
		if rpcErr["code"] != tc.code || !strings.Contains(rpcErr["message"].(string), tc.message) {
			t.Errorf("%s: error = %v; want code %v mentioning %q", tc.line, rpcErr, tc.code, tc.message)
		}
	}
}

func TestMCPSetOperatorStateAcceptsTheStateItReadBack(t *testing.T) {
	var body map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()
	resp := serveMCPLine(t, upstream.URL, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_operator_state","arguments":{"resourceId":"vm-1","canonicalId":"vm-1","note":"kept","setAt":"2026-01-01T00:00:00Z","autoRemediationPolicy":"inherit"}}}`)
	if resp["error"] != nil || body["note"] != "kept" || body["autoRemediationPolicy"] != "inherit" {
		t.Fatalf("response = %v, forwarded body = %v", resp, body)
	}
}

func TestMCPToolResultAlwaysCarriesText(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	resp := serveMCPLine(t, upstream.URL, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"clear_operator_state","arguments":{"resourceId":"vm-1"}}}`)
	result, _ := resp["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["text"] == nil || result["isError"] != nil {
		t.Fatalf("result = %v; want one text block that says the call worked", result)
	}
}
