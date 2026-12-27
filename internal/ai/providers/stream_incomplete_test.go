package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A reply the provider did not finish must reach the caller as an error or as
// an output-limit stop, never as a completed answer.
func TestChatStreamReportsIncompleteReplies(t *testing.T) {
	const anthropicStart = `data: {"type":"message_start","message":{"usage":{"input_tokens":10}}}` + "\n\n" +
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"The disk is"}}` + "\n\n"
	const geminiPartial = `{"candidates":[{"content":{"parts":[{"text":"The disk is"}]}`
	cases := []struct {
		name, provider, payload string
		wantErr, wantStop       string
		wantRefused             bool
	}{
		{"anthropic output limit", "anthropic", anthropicStart + `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":5}}` + "\n\n" + `data: {"type":"message_stop"}` + "\n\n", "", "max_tokens", false},
		{"anthropic finished", "anthropic", anthropicStart + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n" + `data: {"type":"message_stop"}`, "", "end_turn", false},
		{"anthropic refusal", "anthropic", anthropicStart + `data: {"type":"message_delta","delta":{"stop_reason":"refusal"},"usage":{"output_tokens":5}}` + "\n\n" + `data: {"type":"message_stop"}` + "\n\n", "refused", "", true},
		{"anthropic cut", "anthropic", anthropicStart, "stream ended before completion marker", "", false},
		{"anthropic overloaded", "anthropic", anthropicStart + `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n", "Overloaded", "", false},
		{"ollama runner died", "ollama", `{"message":{"content":"The disk is"},"done":false}` + "\n" + `{"error":"llama runner process has terminated"}` + "\n", "llama runner process has terminated", "", false},
		{"ollama cut", "ollama", `{"message":{"content":"The disk is"},"done":false}` + "\n", "stream ended before completion marker", "", false},
		{"gemini cut", "gemini", "data: " + geminiPartial + "}]}\n\n", "stream ended before completion marker", "", false},
		{"gemini finished without final newline", "gemini", "data: " + geminiPartial + `,"finishReason":"STOP"}]}`, "", "end_turn", false},
		{"gemini safety", "gemini", "data: " + geminiPartial + `,"finishReason":"SAFETY"}]}` + "\n\n", "SAFETY", "", true},
		{"gemini prompt blocked", "gemini", `data: {"promptFeedback":{"blockReason":"OTHER"}}` + "\n\n", "prompt blocked", "", true},
		{"gemini malformed call", "gemini", `data: {"candidates":[{"content":{},"finishReason":"MALFORMED_FUNCTION_CALL"}]}` + "\n\n", "MALFORMED_FUNCTION_CALL", "", false},
		{"openai gateway error", "openai", `data: {"error":{"code":502,"message":"Provider disconnected"}}` + "\n\ndata: [DONE]\n\n", "Provider disconnected", "", false},
		{"openai content filter", "openai", `data: {"choices":[{"delta":{"content":"The"},"finish_reason":"content_filter"}]}` + "\n\ndata: [DONE]\n\n", "content filter", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tc.payload)
			}))
			defer srv.Close()
			var client StreamingProvider
			switch tc.provider {
			case "anthropic":
				client = NewAnthropicClientWithBaseURL("test-key", "m", srv.URL, 5*time.Second)
			case "gemini":
				client = NewGeminiClient("test-key", "m", srv.URL, 5*time.Second)
			case "openai":
				client = NewOpenAIClient("test-key", "m", srv.URL, 5*time.Second)
			default:
				ollama, err := NewOllamaClient("m", srv.URL, "", "", 5*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				client = ollama
			}
			stop := ""
			err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "check"}}}, func(ev StreamEvent) {
				if done, ok := ev.Data.(DoneEvent); ok {
					stop = done.StopReason
				}
			})
			if stop != tc.wantStop {
				t.Fatalf("stop reason = %q, want %q (err %v)", stop, tc.wantStop, err)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
			if errors.Is(err, ErrProviderRequestRefused) != tc.wantRefused {
				t.Fatalf("refused = %v, want %v (err %v)", !tc.wantRefused, tc.wantRefused, err)
			}
		})
	}
}
