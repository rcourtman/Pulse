package agentcapabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestProjectCapabilityCall_ValidatesSchemaTypedGETFilters(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}

	// Valid arguments project cleanly.
	projected, err := ProjectCapabilityCall(cap, map[string]any{
		ResourceIDArgumentName: "pve:qemu:101",
		"platform":             "proxmox",
		"anonymize":            true,
		"summaryOnly":          false,
		"limit":                float64(50),
	})
	if err != nil {
		t.Fatalf("valid get_topology args failed: %v", err)
	}
	if projected.Query.Get("anonymize") != "true" || projected.Query.Get("limit") != "50" {
		t.Fatalf("unexpected query: %v", projected.Query)
	}

	// Malformed anonymize values MUST error rather than silently dropping to unredacted default.
	for _, bad := range []any{"yes", 1, float64(1), nil, []any{true}, map[string]any{"v": true}} {
		if _, err := ProjectCapabilityCall(cap, map[string]any{"anonymize": bad}); err == nil {
			t.Errorf("expected error for malformed anonymize=%#v, got nil", bad)
		}
	}

	// Malformed integer limit or unknown property MUST error.
	if _, err := ProjectCapabilityCall(cap, map[string]any{"limit": 1.5}); err == nil {
		t.Error("expected error for fractional limit=1.5")
	}
	if _, err := ProjectCapabilityCall(cap, map[string]any{"summaryOnly": "notabool"}); err == nil {
		t.Error("expected error for malformed summaryOnly=notabool")
	}
}

func TestCallCapabilityHTTP_TopologyAnonymizeFailsClosed(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}

	client := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"generatedAt":"2026-11-29T18:00:00Z","summary":{"nodeCount":1,"edgeCount":0,"networkCount":0,"exposedCount":0},"networks":[],"nodes":[{"id":"h1","name":"secret-host","type":"agent","platform":"proxmox","status":"online"}],"edges":[],"exposed":[]}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(body)),
		}, nil
	})

	_, err := CallCapabilityHTTP(context.Background(), client, "http://127.0.0.1:7655", "tok", cap, map[string]any{"anonymize": true})
	if err == nil || !strings.Contains(err.Error(), "anonymized=true") {
		t.Fatalf("expected fail-closed anonymize error, got %v", err)
	}

	// Succeeds when server confirms anonymized: true.
	okClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"generatedAt":"2026-11-29T18:00:00Z","anonymized":true,"summary":{"nodeCount":1,"edgeCount":0,"networkCount":0,"exposedCount":0},"networks":[],"nodes":[{"id":"node-1","name":"Host 1","type":"agent","platform":"proxmox","status":"online"}],"edges":[],"exposed":[]}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(body)),
		}, nil
	})
	resp, err := CallCapabilityHTTP(context.Background(), okClient, "http://127.0.0.1:7655", "tok", cap, map[string]any{"anonymize": true})
	if err != nil {
		t.Fatalf("expected anonymized response to succeed, got %v", err)
	}
	if !resp.OK() {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	// Verify topology OutputSchema declares required nested fields for nodes and edges.
	var schema map[string]any
	if err := json.Unmarshal(cap.OutputSchema, &schema); err != nil {
		t.Fatalf("unmarshal OutputSchema: %v", err)
	}
	props, _ := schema["properties"].(map[string]any)
	edgesSchema, _ := props["edges"].(map[string]any)
	edgeItems, _ := edgesSchema["items"].(map[string]any)
	reqFields, _ := edgeItems["required"].([]any)
	if len(reqFields) < 5 {
		t.Fatalf("expected nested required fields on edges.items, got %v", reqFields)
	}
}

type httpDoerFunc func(*http.Request) (*http.Response, error)

func (f httpDoerFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCallCapabilityHTTP_TopologyAnonymizeManifestAndErrorRedaction(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}

	// Integer minimum/maximum enforced during GET projection.
	if _, err := ProjectCapabilityCall(cap, map[string]any{"limit": 0}); err == nil {
		t.Error("expected error for limit=0 below minimum 1")
	}
	if _, err := ProjectCapabilityCall(cap, map[string]any{"limit": 99999}); err == nil {
		t.Error("expected error for limit=99999 above maximum 2000")
	}

	// ExecuteCapabilityToolHTTP rejects misspelled/unknown query argument.
	called := false
	neverClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})
	if _, err := ExecuteCapabilityToolHTTP(context.Background(), neverClient, "http://127.0.0.1:7655", "tok", []Capability{cap}, ToolCallParams{
		Name:      GetTopologyCapabilityName,
		Arguments: map[string]any{"anonymise": true},
	}); err == nil {
		t.Fatal("expected error for unknown argument anonymise")
	}
	if called {
		t.Fatal("HTTP request should not be sent for unknown argument")
	}

	// Older server manifest omitting anonymize from InputSchema fails closed BEFORE HTTP.
	olderCap := cap
	olderCap.InputSchema = json.RawMessage(`{"type":"object","properties":{"platform":{"type":"string"}},"additionalProperties":false}`)
	if _, err := CallCapabilityHTTP(context.Background(), neverClient, "http://127.0.0.1:7655", "tok", olderCap, map[string]any{"anonymize": true}); err == nil || !strings.Contains(err.Error(), "does not declare boolean anonymize") {
		t.Fatalf("expected fail-closed error against manifest omitting anonymize, got %v", err)
	}
	if called {
		t.Fatal("HTTP request must not be sent when manifest omits anonymize")
	}

	// Non-2xx error body is redacted when anonymize=true.
	errClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(bytes.NewBufferString("secret-host.lan 10.99.88.77 panic")),
		}, nil
	})
	resp, err := CallCapabilityHTTP(context.Background(), errClient, "http://127.0.0.1:7655", "tok", cap, map[string]any{"anonymize": true})
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if strings.Contains(string(resp.Body), "secret-host.lan") || strings.Contains(string(resp.Body), "10.99.88.77") {
		t.Fatalf("non-2xx error body was not redacted on anonymized request: %s", string(resp.Body))
	}
}

func TestCallCapabilityHTTP_EmptySchemaAndErrorCodeAllowlist(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}

	// Empty schema with additionalProperties:false must STILL reject unknown args and fail closed on anonymize.
	emptyStrictCap := cap
	emptyStrictCap.InputSchema = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
	called := false
	neverClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})
	if err := ValidateStrictQueryArguments(emptyStrictCap, map[string]any{"anything": "x"}); err == nil {
		t.Fatal("expected ValidateStrictQueryArguments to reject unknown arg on empty strict schema")
	}
	if _, err := CallCapabilityHTTP(context.Background(), neverClient, "http://127.0.0.1:7655", "tok", emptyStrictCap, map[string]any{"anonymize": true}); err == nil {
		t.Fatal("expected fail-closed error when empty schema does not declare anonymize")
	}
	if called {
		t.Fatal("HTTP request must not be sent when empty schema omits anonymize")
	}

	// Structured JSON error envelope with identifying text in "error" field MUST be scrubbed.
	hostileErrClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"error":"secret-router.lan 10.1.2.3 failed","message":"bad"}`
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Status:     "500 Internal Server Error",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(body)),
		}, nil
	})
	resp, err := CallCapabilityHTTP(context.Background(), hostileErrClient, "http://127.0.0.1:7655", "tok", cap, map[string]any{"anonymize": true})
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if strings.Contains(string(resp.Body), "secret-router.lan") || strings.Contains(string(resp.Body), "10.1.2.3") {
		t.Fatalf("hostile error field leaked through anonymized error redaction: %s", string(resp.Body))
	}
}

func TestCallCapabilityHTTP_AnonymizeRedactsTransportAndTrimsCode(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}

	// Transport error (*url.Error) carrying hostname and raw filters MUST be redacted.
	transportErrClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("Get %q: dial tcp 10.77.88.99:7655: connection refused", req.URL.String())
	})
	_, err := CallCapabilityHTTP(
		context.Background(),
		transportErrClient,
		"https://secret-pulse.corp.lan:7655",
		"tok",
		cap,
		map[string]any{
			"anonymize":  true,
			"resourceId": "pve:node:secret-node-99",
			"network":    "10.77.88.0/24",
		},
	)
	if err == nil {
		t.Fatal("expected transport error")
	}
	for _, forbidden := range []string{"secret-pulse.corp.lan", "secret-node-99", "10.77.88.99", "10.77.88.0"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Errorf("anonymized MCP transport error leaked %q: %v", forbidden, err)
		}
	}

	// Allowlisted code with surrounding whitespace/newlines MUST be emitted trimmed.
	paddedCodeClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Status:     "403 Forbidden",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(`{"error":"\tforbidden\n","message":"secret-host.lan"}`)),
		}, nil
	})
	resp, err := CallCapabilityHTTP(context.Background(), paddedCodeClient, "https://secret-pulse.corp.lan:7655", "tok", cap, map[string]any{"anonymize": true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	env, ok := DecodeErrorEnvelope(resp.Body)
	if !ok {
		t.Fatalf("expected JSON error envelope, got %s", string(resp.Body))
	}
	if env.Error != "forbidden" {
		t.Errorf("env.Error = %q, want canonical trimmed %q", env.Error, "forbidden")
	}
	if strings.Contains(string(resp.Body), "secret-host.lan") {
		t.Errorf("redacted envelope leaked server message: %s", string(resp.Body))
	}
}

func TestProjectCapabilityCall_OpenVsClosedGetSchema(t *testing.T) {
	openOmitted := Capability{
		Name:        "list_open_omitted",
		Method:      http.MethodGet,
		Path:        "/api/agent/custom",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
	}
	proj, err := ProjectCapabilityCall(openOmitted, map[string]any{"limit": 10, "extraFilter": "prod", "verbose": true})
	if err != nil {
		t.Fatalf("open schema projection failed: %v", err)
	}
	if proj.Query.Get("limit") != "10" || proj.Query.Get("extraFilter") != "prod" || proj.Query.Get("verbose") != "true" {
		t.Fatalf("open schema (omitted additionalProperties) dropped allowed extra args: %v", proj.Query)
	}

	openExplicit := Capability{
		Name:        "list_open_true",
		Method:      http.MethodGet,
		Path:        "/api/agent/custom",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":true}`),
	}
	projTrue, err := ProjectCapabilityCall(openExplicit, map[string]any{"limit": 5, "site": "branch"})
	if err != nil {
		t.Fatalf("open additionalProperties:true projection failed: %v", err)
	}
	if projTrue.Query.Get("limit") != "5" || projTrue.Query.Get("site") != "branch" {
		t.Fatalf("open schema (additionalProperties:true) dropped allowed extra args: %v", projTrue.Query)
	}

	closedSchema := Capability{
		Name:        "list_closed",
		Method:      http.MethodGet,
		Path:        "/api/agent/custom",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false}`),
	}
	projClosed, err := ProjectCapabilityCall(closedSchema, map[string]any{"limit": 5, "site": "branch"})
	if err != nil {
		t.Fatalf("closed schema projection failed: %v", err)
	}
	if projClosed.Query.Get("limit") != "5" || projClosed.Query.Get("site") != "" {
		t.Fatalf("closed schema should not project undeclared args: %v", projClosed.Query)
	}
	if _, _, err := BuildCapabilityHTTPRequest(context.Background(), "http://127.0.0.1:7655", "tok", closedSchema, map[string]any{"limit": 5, "site": "branch"}); err == nil {
		t.Fatal("expected BuildCapabilityHTTPRequest to reject undeclared arg on closed schema")
	}
	if err := ValidateStrictQueryArguments(closedSchema, map[string]any{"limit": 5, "site": "branch"}); err == nil {
		t.Fatal("expected ValidateStrictQueryArguments to reject undeclared arg on closed schema")
	}

	// Direct CallCapabilityHTTP with typo anonymise=true MUST fail before dispatch
	// rather than silently sending an unredacted topology request.
	topoCap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}
	dispatched := false
	neverClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		dispatched = true
		return nil, fmt.Errorf("unexpected HTTP dispatch")
	})
	if _, err := CallCapabilityHTTP(context.Background(), neverClient, "http://127.0.0.1:7655", "tok", topoCap, map[string]any{"anonymise": true}); err == nil {
		t.Fatal("expected CallCapabilityHTTP to reject typo anonymise=true")
	}
	if dispatched {
		t.Fatal("CallCapabilityHTTP dispatched unredacted request for unknown argument anonymise")
	}
}

func TestExecuteCapabilityToolHTTP_AnonymizeRedactsUnknownArgumentKey(t *testing.T) {
	cap, ok := FindCapability(CanonicalManifest().Capabilities, GetTopologyCapabilityName)
	if !ok {
		t.Fatalf("canonical manifest missing %s", GetTopologyCapabilityName)
	}
	called := false
	neverClient := httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})
	_, err := ExecuteCapabilityToolHTTP(
		context.Background(),
		neverClient,
		"https://secret-pulse.corp.lan:7655",
		"tok",
		[]Capability{cap},
		ToolCallParams{
			Name: GetTopologyCapabilityName,
			Arguments: map[string]any{
				"anonymize":              true,
				"secret-router.corp.lan": "1",
			},
		},
	)
	if err == nil {
		t.Fatal("expected error for unknown argument")
	}
	if called {
		t.Fatal("HTTP request must not be sent for unknown argument")
	}
	if strings.Contains(err.Error(), "secret-router.corp.lan") || strings.Contains(err.Error(), "secret-pulse.corp.lan") {
		t.Fatalf("anonymized MCP strict validation error leaked identifier: %v", err)
	}

	// Direct BuildCapabilityHTTPRequest must also redact unknown keys under anonymize=true.
	_, _, buildErr := BuildCapabilityHTTPRequest(
		context.Background(),
		"https://secret-pulse.corp.lan:7655",
		"tok",
		cap,
		map[string]any{
			"anonymize":              true,
			"secret-router.corp.lan": "1",
		},
	)
	if buildErr == nil {
		t.Fatal("expected BuildCapabilityHTTPRequest error for unknown argument")
	}
	if strings.Contains(buildErr.Error(), "secret-router.corp.lan") || strings.Contains(buildErr.Error(), "secret-pulse.corp.lan") {
		t.Fatalf("anonymized BuildCapabilityHTTPRequest error leaked identifier: %v", buildErr)
	}

	// Direct BuildCapabilityHTTPRequest with malformed baseURL must also redact URL under anonymize=true.
	_, _, urlErr := BuildCapabilityHTTPRequest(
		context.Background(),
		"https://secret-pulse.corp.lan:notaport",
		"tok",
		cap,
		map[string]any{"anonymize": true},
	)
	if urlErr == nil {
		t.Fatal("expected BuildCapabilityHTTPRequest error for malformed baseURL")
	}
	if strings.Contains(urlErr.Error(), "secret-pulse.corp.lan") {
		t.Fatalf("anonymized BuildCapabilityHTTPRequest URL error leaked host: %v", urlErr)
	}
}
