package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A tool that needs no arguments is often called with no argument text at all.
func TestChatStream_ToolCallWithoutArgumentsHasEmptyInput(t *testing.T) {
	tests := []struct {
		name   string
		client func(string) StreamingProvider
		body   string
	}{
		{
			name: "anthropic",
			client: func(url string) StreamingProvider {
				return NewAnthropicClientWithBaseURL("key", "test-model", url, time.Minute)
			},
			body: `data: {"type":"content_block_start","content_block":{"type":"tool_use","id":"t1","name":"patrol_get_findings","input":{}}}` + "\n\n" +
				`data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":""}}` + "\n\n" +
				`data: {"type":"content_block_stop"}` + "\n\n" +
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}` + "\n\n" +
				`data: {"type":"message_stop"}` + "\n\n",
		},
		{
			name: "openai-compatible",
			client: func(url string) StreamingProvider {
				return NewOpenAIClient("key", "test-model", url, time.Minute)
			},
			body: `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"patrol_get_findings","arguments":""}}]}}]}` + "\n\n" +
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
				"data: [DONE]\n\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			var calls []ToolCall
			if err := tt.client(server.URL).ChatStream(context.Background(), ChatRequest{
				Messages: []Message{{Role: "user", Content: "List the findings"}},
			}, func(event StreamEvent) {
				if done, ok := event.Data.(DoneEvent); ok {
					calls = done.ToolCalls
				}
			}); err != nil {
				t.Fatalf("ChatStream: %v", err)
			}
			if len(calls) != 1 || calls[0].Input == nil || len(calls[0].Input) != 0 {
				t.Fatalf("tool calls = %+v, want one call with an empty input", calls)
			}
		})
	}
}

// Anthropic requires input on every replayed tool call, even an empty one.
func TestAnthropicChatStream_ReplaysToolCallWithEmptyInput(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"message_stop"}`+"\n\n")
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("key", "test-model", server.URL, time.Minute)
	if err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{
		{Role: "user", Content: "List the findings"},
		{Role: "assistant", Content: "Looking.", ToolCalls: []ToolCall{
			{ID: "t1", Name: "patrol_get_findings", Input: map[string]interface{}{}},
			{ID: "t2", Name: "patrol_get_findings"},
		}},
		{Role: "user", ToolResult: &ToolResult{ToolUseID: "t1", Content: "none"}},
		{Role: "user", ToolResult: &ToolResult{ToolUseID: "t2", Content: "none"}},
	}}, func(StreamEvent) {}); err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if got := strings.Count(body, `"input":{}`); got != 2 {
		t.Errorf("request has %d empty tool inputs, want 2: %s", got, body)
	}
	if got := strings.Count(body, `"input":`); got != 2 {
		t.Errorf("request has input on %d blocks, want only the 2 tool calls: %s", got, body)
	}
}
