package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Anthropic tests focus on request/response correctness and endpoint behavior.

func TestAnthropicClient_New(t *testing.T) {
	c := NewAnthropicClient("test-key", "claude-3", 0)
	if c.baseURL != anthropicAPIURL {
		t.Errorf("Expected default baseURL, got %s", c.baseURL)
	}
	if c.client.Timeout != 300*time.Second {
		t.Errorf("Expected default timeout 300s, got %v", c.client.Timeout)
	}

	c2 := NewAnthropicClientWithBaseURL("test-key", "claude-3", "", -1)
	if c2.baseURL != anthropicAPIURL {
		t.Errorf("Expected default baseURL for empty, got %s", c2.baseURL)
	}
	if c2.client.Timeout != 300*time.Second {
		t.Errorf("Expected default timeout for negative, got %v", c2.client.Timeout)
	}
}

func TestAnthropicClient_Name(t *testing.T) {
	client := NewAnthropicClient("test-key", "claude-3-5-sonnet", 0)
	if client.Name() != "anthropic" {
		t.Errorf("Expected 'anthropic', got '%s'", client.Name())
	}
}

func TestAnthropicClient_Chat_ContextCanceled(t *testing.T) {
	client := NewAnthropicClient("test-key", "claude-3-5-sonnet", 0)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	_, err := client.Chat(ctx, ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hello"}},
	})

	if err == nil {
		t.Error("Expected error for canceled context")
	}
}

func TestAnthropicClient_Chat_Timeout(t *testing.T) {
	client := NewAnthropicClient("test-key", "claude-3-5-sonnet", 0)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()

	_, err := client.Chat(ctx, ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hello"}},
	})

	if err == nil {
		t.Error("Expected timeout error")
	}
}

func TestAnthropicClient_Chat_Success_TextAndToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("path = %s, want /v1/messages", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Fatalf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") != anthropicAPIVersion {
			t.Fatalf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}

		var got anthropicRequest
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		if got.Model != "claude-3-5-sonnet" {
			t.Fatalf("Model = %q", got.Model)
		}
		if got.System != "You are helpful" {
			t.Fatalf("System = %q", got.System)
		}
		if got.MaxTokens != 123 {
			t.Fatalf("MaxTokens = %d", got.MaxTokens)
		}
		if len(got.Messages) != 1 || got.Messages[0].Role != "user" {
			t.Fatalf("unexpected messages: %+v", got.Messages)
		}
		if got.Messages[0].Content != "Hello" {
			t.Fatalf("unexpected message content: %+v", got.Messages[0])
		}
		if len(got.Tools) != 2 {
			t.Fatalf("tools = %d, want 2", len(got.Tools))
		}
		if got.Tools[0].Name != "get_time" || got.Tools[0].Type != "" {
			t.Fatalf("unexpected function tool: %+v", got.Tools[0])
		}
		if got.Tools[1].Type != "web_search_20250305" || got.Tools[1].Name != "web_search" || got.Tools[1].MaxUses != 2 {
			t.Fatalf("unexpected web search tool: %+v", got.Tools[1])
		}

		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_123",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "tool_use",
			Content: []anthropicContent{
				{Type: "text", Text: "Hi"},
				{Type: "tool_use", ID: "tool_1", Name: "get_time", Input: map[string]any{"tz": "UTC"}},
			},
			Usage: anthropicUsage{InputTokens: 10, OutputTokens: 20},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	out, err := client.Chat(context.Background(), ChatRequest{
		System:    "You are helpful",
		Messages:  []Message{{Role: "user", Content: "Hello"}},
		MaxTokens: 123,
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]any{"type": "object"},
			},
			{
				Type:    "web_search_20250305",
				Name:    "web_search",
				MaxUses: 2,
			},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if out.Content != "Hi" {
		t.Fatalf("Content = %q, want Hi", out.Content)
	}
	if out.StopReason != "tool_use" {
		t.Fatalf("StopReason = %q, want tool_use", out.StopReason)
	}
	if len(out.ToolCalls) != 1 || out.ToolCalls[0].ID != "tool_1" || out.ToolCalls[0].Name != "get_time" {
		t.Fatalf("unexpected ToolCalls: %+v", out.ToolCalls)
	}
	if out.ToolCalls[0].Input["tz"] != "UTC" {
		t.Fatalf("unexpected ToolCall input: %+v", out.ToolCalls[0].Input)
	}
	if out.InputTokens != 10 || out.OutputTokens != 20 {
		t.Fatalf("unexpected usage: %+v", out)
	}
}

func TestAnthropicClient_Chat_ToolChoiceNone_DropsTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		if _, ok := got["tools"]; ok {
			t.Fatalf("tools field should be omitted when tool_choice is none: %+v", got["tools"])
		}
		if _, ok := got["tool_choice"]; ok {
			t.Fatalf("tool_choice field should be omitted when tools are dropped: %+v", got["tool_choice"])
		}

		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_123",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "end_turn",
			Content:    []anthropicContent{{Type: "text", Text: "No tools"}},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	out, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hello"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]any{"type": "object"},
			},
		},
		ToolChoice: &ToolChoice{Type: ToolChoiceNone},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if out.Content != "No tools" {
		t.Fatalf("Content = %q, want No tools", out.Content)
	}
}

func TestAnthropicClient_Chat_ToolChoiceRequired_KeepsToolsAndUsesAny(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		toolChoice, ok := got["tool_choice"].(map[string]any)
		if !ok {
			t.Fatalf("tool_choice field should be present when tools are required: %+v", got["tool_choice"])
		}
		if toolChoice["type"] != "any" {
			t.Fatalf("tool_choice.type = %v, want any", toolChoice["type"])
		}
		tools, ok := got["tools"].([]any)
		if !ok || len(tools) != 1 {
			t.Fatalf("tools field should contain one tool when tool_choice is required: %+v", got["tools"])
		}
		tool, ok := tools[0].(map[string]any)
		if !ok || tool["name"] != "get_time" {
			t.Fatalf("unexpected tool definition: %+v", tools[0])
		}

		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_123",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "tool_use",
			Content: []anthropicContent{
				{
					Type:  "tool_use",
					ID:    "tool_1",
					Name:  "get_time",
					Input: map[string]interface{}{"tz": "UTC"},
				},
			},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	out, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hello"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]any{"type": "object"},
			},
		},
		ToolChoice: &ToolChoice{Type: ToolChoiceRequired},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if out.StopReason != "tool_use" {
		t.Fatalf("StopReason = %q, want tool_use", out.StopReason)
	}
	if len(out.ToolCalls) != 1 || out.ToolCalls[0].ID != "tool_1" || out.ToolCalls[0].Name != "get_time" {
		t.Fatalf("unexpected ToolCalls: %+v", out.ToolCalls)
	}
	if out.ToolCalls[0].Input["tz"] != "UTC" {
		t.Fatalf("unexpected ToolCall input: %+v", out.ToolCalls[0].Input)
	}
}

func TestAnthropicClient_Chat_ToolResultInRequest(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_123",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "end_turn",
			Content:    []anthropicContent{{Type: "text", Text: "ok"}},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	_, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{
			{
				ToolResult: &ToolResult{
					ToolUseID: "tool_1",
					Content:   "{\"time\":\"00:00\"}",
					IsError:   true,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 1 {
		t.Fatalf("unexpected messages: %+v", got["messages"])
	}
	first, ok := msgs[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected message type: %T", msgs[0])
	}
	if first["role"] != "user" {
		t.Fatalf("role = %v, want user", first["role"])
	}
	contentArr, ok := first["content"].([]any)
	if !ok || len(contentArr) != 1 {
		t.Fatalf("unexpected content: %+v", first["content"])
	}
	block, ok := contentArr[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected content block type: %T", contentArr[0])
	}
	if block["type"] != "tool_result" || block["tool_use_id"] != "tool_1" || block["is_error"] != true {
		t.Fatalf("unexpected tool_result block: %+v", block)
	}
	if _, ok := block["content"].(string); !ok {
		t.Fatalf("expected tool_result content to be a string, got: %+v", block["content"])
	}
}

func TestAnthropicClient_ListModels_UsesConfiguredHost(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/v1/models" {
			t.Fatalf("path = %s, want /v1/models", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Fatalf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") != anthropicAPIVersion {
			t.Fatalf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "claude-3-5-sonnet", "display_name": "Claude 3.5 Sonnet", "created_at": "2024-01-01T00:00:00Z"},
			},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "claude-3-5-sonnet" || models[0].Name != "Claude 3.5 Sonnet" {
		t.Fatalf("unexpected models: %+v", models)
	}
}

func TestAnthropicClient_TestConnection_CallsListModels(t *testing.T) {
	t.Parallel()
	var called int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Fatalf("path = %s, want /v1/models", r.URL.Path)
		}
		called++
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL+"/v1/messages", 0)
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if called != 1 {
		t.Fatalf("ListModels calls = %d, want 1", called)
	}
}
func TestAnthropicClient_Chat_AssistantToolCallsInRequest(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID: "msg_123", Type: "message", Role: "assistant", Model: "claude-3",
			StopReason: "end_turn", Content: []anthropicContent{{Type: "text", Text: "ok"}},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3", server.URL, 0)
	_, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: "assistant", Content: "I will use a tool.", ToolCalls: []ToolCall{{ID: "tc1", Name: "tool1", Input: map[string]any{"arg1": "val1"}}}},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	msgs := got["messages"].([]any)
	asstMsg := msgs[0].(map[string]any)
	content := asstMsg["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("Expected 2 content blocks, got %d", len(content))
	}
}

func TestAnthropicClient_Chat_StripPrefixAndDefaultMaxTokens(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID: "msg_123", Type: "message", Role: "assistant", Model: "claude-3",
			StopReason: "end_turn", Content: []anthropicContent{{Type: "text", Text: "ok"}},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3", server.URL, 0)
	_, err := client.Chat(context.Background(), ChatRequest{
		Model:    "anthropic:claude-3-opus",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if got["model"] != "claude-3-opus" {
		t.Errorf("Expected model 'claude-3-opus', got %s", got["model"])
	}
	if got["max_tokens"].(float64) != 4096 {
		t.Errorf("Expected default max_tokens 4096, got %v", got["max_tokens"])
	}
}

func TestAnthropicClient_Chat_ServerToolAndWebSearchResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_123",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3",
			StopReason: "end_turn",
			Content: []anthropicContent{
				{Type: "text", Text: "I found this information."},
				{Type: "server_tool_use", ID: "st1", Name: "web_search"},
				{Type: "web_search_tool_result", ID: "ws1"},
			},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "I found this information." {
		t.Errorf("Expected content, got %s", resp.Content)
	}
}

func TestAnthropicClient_Chat_Retry(t *testing.T) {
	t.Parallel()
	var count int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if count == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"message":"Overloaded"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID: "msg_123", Type: "message", Role: "assistant",
			StopReason: "end_turn", Content: []anthropicContent{{Type: "text", Text: "ok"}},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3", server.URL, 0)
	_, err := client.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected 2 attempts, got %d", count)
	}
}

func TestAnthropicClient_ModelsEndpoint_Invalid(t *testing.T) {
	client := &AnthropicClient{baseURL: "invalid-url"}
	endpoint := client.modelsEndpoint()
	if endpoint != "https://api.anthropic.com/v1/models" {
		t.Errorf("Expected default models endpoint for invalid baseURL, got %s", endpoint)
	}
}

func TestAnthropicClient_ChatStream_ToolUse(t *testing.T) {
	stream := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi "}}`,
		`{"type":"content_block_stop"}`,
		`{"type":"content_block_start","content_block":{"type":"tool_use","id":"tool_1","name":"get_time"}}`,
		`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"tz"}}`,
		`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"\":\"UTC\"}"}}`,
		`{"type":"content_block_stop"}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`,
		`{"type":"message_stop"}`,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range stream {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)

	var content string
	var done DoneEvent
	var doneCalled bool
	var toolStarts int
	var toolProgressEvents []ToolProgressEvent

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		switch event.Type {
		case "content":
			if data, ok := event.Data.(ContentEvent); ok {
				content += data.Text
			}
		case "tool_start":
			toolStarts++
		case "tool_progress":
			if data, ok := event.Data.(ToolProgressEvent); ok {
				toolProgressEvents = append(toolProgressEvents, data)
			}
		case "done":
			if data, ok := event.Data.(DoneEvent); ok {
				done = data
				doneCalled = true
			}
		}
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	if content != "Hi " {
		t.Fatalf("content = %q", content)
	}
	if toolStarts != 1 {
		t.Fatalf("toolStarts = %d, want 1", toolStarts)
	}
	if len(toolProgressEvents) != 2 {
		t.Fatalf("toolProgressEvents = %d, want 2", len(toolProgressEvents))
	}
	if toolProgressEvents[0].ID != "tool_1" || toolProgressEvents[0].Name != "get_time" {
		t.Fatalf("unexpected first tool progress identity: %+v", toolProgressEvents[0])
	}
	if toolProgressEvents[0].RawInput != `{"tz` || toolProgressEvents[0].Input != nil || toolProgressEvents[0].Message != "Receiving tool input." {
		t.Fatalf("unexpected partial tool progress: %+v", toolProgressEvents[0])
	}
	if toolProgressEvents[1].Message != "Prepared tool input." {
		t.Fatalf("unexpected complete tool progress message: %+v", toolProgressEvents[1])
	}
	if got, want := toolProgressEvents[1].Input["tz"], "UTC"; got != want {
		t.Fatalf("tool progress input tz = %v, want %q", got, want)
	}
	if !doneCalled {
		t.Fatalf("done event not called")
	}
	if done.StopReason != "tool_use" || len(done.ToolCalls) != 1 {
		t.Fatalf("unexpected done: %+v", done)
	}
	if done.ToolCalls[0].Name != "get_time" || done.InputTokens != 5 || done.OutputTokens != 7 {
		t.Fatalf("unexpected tool call or usage: %+v", done)
	}
}

func TestAnthropicClient_ChatStream_UsesSharedToolResultProjection(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		stream := []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":2}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"done"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range stream {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: "system", Content: "hidden"},
			{
				Role: "user",
				ToolResult: &ToolResult{
					ToolUseID: "tool_1",
					Content:   `{"ok":true}`,
					IsError:   true,
				},
			},
		},
	}, func(StreamEvent) {})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 1 {
		t.Fatalf("unexpected messages: %+v", got["messages"])
	}
	first, ok := msgs[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected message type: %T", msgs[0])
	}
	if first["role"] != "user" {
		t.Fatalf("role = %v, want user", first["role"])
	}
	contentArr, ok := first["content"].([]any)
	if !ok || len(contentArr) != 1 {
		t.Fatalf("unexpected content: %+v", first["content"])
	}
	block, ok := contentArr[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected content block type: %T", contentArr[0])
	}
	if block["type"] != "tool_result" || block["tool_use_id"] != "tool_1" || block["is_error"] != true {
		t.Fatalf("unexpected tool_result block: %+v", block)
	}
	if _, ok := block["content"].(string); !ok {
		t.Fatalf("expected tool_result content to be a string, got: %+v", block["content"])
	}
}

func TestAnthropicClient_ChatStream_ToolChoiceNone_DropsTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		if _, ok := got["tools"]; ok {
			t.Fatalf("tools field should be omitted when tool_choice is none: %+v", got["tools"])
		}
		if _, ok := got["tool_choice"]; ok {
			t.Fatalf("tool_choice field should be omitted when tools are dropped: %+v", got["tool_choice"])
		}

		stream := []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":2}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
			`{"type":"message_stop"}`,
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range stream {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)

	var content string
	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]any{"type": "object"},
			},
		},
		ToolChoice: &ToolChoice{Type: ToolChoiceNone},
	}, func(event StreamEvent) {
		switch event.Type {
		case "content":
			if data, ok := event.Data.(ContentEvent); ok {
				content += data.Text
			}
		case "done":
			doneCalled = true
		}
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if content != "Hello" {
		t.Fatalf("content = %q, want Hello", content)
	}
	if !doneCalled {
		t.Fatalf("done event not called")
	}
}

func TestAnthropicClient_SupportsThinking(t *testing.T) {
	client := NewAnthropicClient("test-key", "claude-3-5-sonnet", 0)
	if client.SupportsThinking("claude-3-5-sonnet") {
		t.Fatal("expected SupportsThinking to be false")
	}
}

func TestBuildAnthropicSystem(t *testing.T) {
	t.Run("plain string when no cacheable prefix", func(t *testing.T) {
		got := buildAnthropicSystem("base+mode+time", "")
		if s, ok := got.(string); !ok || s != "base+mode+time" {
			t.Fatalf("buildAnthropicSystem = %#v, want plain string", got)
		}
		if anthropicSystemIsCached(got) {
			t.Fatal("plain system must not be reported as cached")
		}
	})

	t.Run("non-prefix falls back to plain string", func(t *testing.T) {
		got := buildAnthropicSystem("base+mode+time", "different")
		if _, ok := got.(string); !ok {
			t.Fatalf("buildAnthropicSystem = %#v, want plain string fallback", got)
		}
	})

	t.Run("splits stable prefix with a cache breakpoint", func(t *testing.T) {
		got := buildAnthropicSystem("base+mode+time", "base+mode")
		blocks, ok := got.([]anthropicSystemBlock)
		if !ok || len(blocks) != 2 {
			t.Fatalf("buildAnthropicSystem = %#v, want two blocks", got)
		}
		if blocks[0].Text != "base+mode" || blocks[0].CacheControl == nil || blocks[0].CacheControl.Type != "ephemeral" {
			t.Fatalf("unexpected stable block: %+v", blocks[0])
		}
		if blocks[1].Text != "+time" || blocks[1].CacheControl != nil {
			t.Fatalf("unexpected volatile block: %+v", blocks[1])
		}
		if !anthropicSystemIsCached(got) {
			t.Fatal("block system must be reported as cached")
		}
	})
}

func TestAnthropicClient_Chat_CacheableSystemPrefix(t *testing.T) {
	var got anthropicRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_1",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "end_turn",
			Content:    []anthropicContent{{Type: "text", Text: "ok"}},
			Usage:      anthropicUsage{InputTokens: 1, OutputTokens: 1},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)
	if _, err := client.Chat(context.Background(), ChatRequest{
		System:                "stable promptCURRENT TIME: now",
		SystemCacheablePrefix: "stable prompt",
		Messages:              []Message{{Role: "user", Content: "Hi"}},
		Tools:                 []Tool{{Name: "get_time", Description: "d", InputSchema: map[string]any{"type": "object"}}},
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	blocks, ok := got.System.([]interface{})
	if !ok || len(blocks) != 2 {
		t.Fatalf("system = %#v, want two content blocks", got.System)
	}
	first, _ := blocks[0].(map[string]interface{})
	if first["text"] != "stable prompt" {
		t.Fatalf("first block = %#v", first)
	}
	cc, _ := first["cache_control"].(map[string]interface{})
	if cc["type"] != "ephemeral" {
		t.Fatalf("first block cache_control = %#v", first["cache_control"])
	}
	second, _ := blocks[1].(map[string]interface{})
	if second["text"] != "CURRENT TIME: now" {
		t.Fatalf("second block = %#v", second)
	}
	if _, present := second["cache_control"]; present {
		t.Fatalf("volatile block must not carry a breakpoint: %#v", second)
	}
	if got.Tools[0].CacheControl != nil {
		t.Fatalf("tool breakpoint must be dropped when the system block is cached: %+v", got.Tools[0])
	}
}

func TestAnthropicClient_Chat_KeepsToolBreakpointWithoutCacheableSystem(t *testing.T) {
	var got anthropicRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_1",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-3-5-sonnet",
			StopReason: "end_turn",
			Content:    []anthropicContent{{Type: "text", Text: "ok"}},
			Usage:      anthropicUsage{InputTokens: 1, OutputTokens: 1},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)
	if _, err := client.Chat(context.Background(), ChatRequest{
		System:   "plain prompt",
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools:    []Tool{{Name: "get_time", Description: "d", InputSchema: map[string]any{"type": "object"}}},
	}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if _, ok := got.System.(string); !ok {
		t.Fatalf("system = %#v, want plain string", got.System)
	}
	if got.Tools[0].CacheControl == nil {
		t.Fatal("tool breakpoint must remain when the system prompt is not cached")
	}
}

func TestAnthropicClient_ChatStream_CacheableSystemPrefix(t *testing.T) {
	var got anthropicStreamRequest
	stream := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}`,
		`{"type":"content_block_stop"}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
		`{"type":"message_stop"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range stream {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-3-5-sonnet", server.URL, 0)
	if err := client.ChatStream(context.Background(), ChatRequest{
		System:                "stableCURRENT",
		SystemCacheablePrefix: "stable",
		Messages:              []Message{{Role: "user", Content: "Hi"}},
		Tools:                 []Tool{{Name: "get_time", Description: "d", InputSchema: map[string]any{"type": "object"}}},
	}, func(StreamEvent) {}); err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	blocks, ok := got.System.([]interface{})
	if !ok || len(blocks) != 2 {
		t.Fatalf("system = %#v, want two content blocks", got.System)
	}
	first, _ := blocks[0].(map[string]interface{})
	if cc, _ := first["cache_control"].(map[string]interface{}); cc["type"] != "ephemeral" {
		t.Fatalf("first block cache_control = %#v", first["cache_control"])
	}
	if got.Tools[0].CacheControl != nil {
		t.Fatalf("tool breakpoint must be dropped when the system block is cached: %+v", got.Tools[0])
	}
}

// Issue #2350: cache-creation and cache-read usage must survive both response
// paths so cost accounting can price each bucket at its own rate.
func TestAnthropicClient_Chat_KeepsPromptCacheUsageBuckets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(anthropicResponse{
			ID:         "msg_cache",
			Type:       "message",
			Role:       "assistant",
			Model:      "claude-sonnet-5",
			StopReason: "end_turn",
			Content:    []anthropicContent{{Type: "text", Text: "ok"}},
			Usage: anthropicUsage{
				InputTokens:              100,
				CacheCreationInputTokens: 1000,
				CacheReadInputTokens:     5000,
				OutputTokens:             20,
			},
		})
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-sonnet-5", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.InputTokens != 100 || resp.OutputTokens != 20 {
		t.Fatalf("ordinary usage changed: in=%d out=%d", resp.InputTokens, resp.OutputTokens)
	}
	if resp.CacheCreationInputTokens != 1000 || resp.CacheReadInputTokens != 5000 {
		t.Fatalf("cache buckets dropped: creation=%d read=%d", resp.CacheCreationInputTokens, resp.CacheReadInputTokens)
	}
}

func TestAnthropicClient_ChatStream_KeepsPromptCacheUsageBuckets(t *testing.T) {
	// message_start carries the prompt-side usage; the final message_delta
	// repeats it as cumulative values, which must assign, not double.
	stream := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":100,"cache_creation_input_tokens":1000,"cache_read_input_tokens":5000,"output_tokens":1}}}`,
		`{"type":"content_block_start","content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}`,
		`{"type":"content_block_stop"}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":100,"cache_creation_input_tokens":1000,"cache_read_input_tokens":5000,"output_tokens":20}}`,
		`{"type":"message_stop"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, event := range stream {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()

	client := NewAnthropicClientWithBaseURL("test-key", "claude-sonnet-5", server.URL, 0)
	var done DoneEvent
	doneCalled := false
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		if event.Type == "done" {
			if data, ok := event.Data.(DoneEvent); ok {
				done = data
				doneCalled = true
			}
		}
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if !doneCalled {
		t.Fatal("no done event")
	}
	if done.InputTokens != 100 || done.OutputTokens != 20 {
		t.Fatalf("ordinary usage changed: in=%d out=%d", done.InputTokens, done.OutputTokens)
	}
	if done.CacheCreationInputTokens != 1000 || done.CacheReadInputTokens != 5000 {
		t.Fatalf("cache buckets dropped or doubled: creation=%d read=%d", done.CacheCreationInputTokens, done.CacheReadInputTokens)
	}
}
