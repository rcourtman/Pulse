package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Anthropic refuses a request whose history holds an empty message, so a turn
// in which the model says nothing must not be sent back on the next question.
func TestService_ExecuteStream_EmptyModelReplyDoesNotBreakTheNextQuestion(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	replies := []string{"", "The disk is fine.", "Yes, still fine."}
	calls := 0
	var rejected []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		for i, message := range req.Messages {
			var text string
			if json.Unmarshal(message.Content, &text) == nil && strings.TrimSpace(text) == "" {
				rejected = append(rejected, fmt.Sprintf("request %d, message %d (%s)", calls+1, i, message.Role))
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"all messages must have non-empty content"}}`)
				return
			}
		}
		reply := "Extra reply."
		if calls < len(replies) {
			reply = replies[calls]
		}
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":5}}}`+"\n\n")
		if reply != "" {
			_, _ = fmt.Fprintf(w, `data: {"type":"content_block_delta","delta":{"type":"text_delta","text":%q}}`+"\n\n", reply)
		}
		_, _ = fmt.Fprint(w, `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`+"\n\n"+`data: {"type":"message_stop"}`+"\n\n")
	}))
	defer server.Close()

	client := providers.NewAnthropicClientWithBaseURL("key", "test-model", server.URL, time.Minute)
	service := NewService(Config{AIConfig: &config.AIConfig{ChatModel: "anthropic:test-model"}})
	service.sessions = store
	service.provider = client
	service.providerFactory = func(string) (providers.StreamingProvider, error) { return client, nil }
	service.started = true

	for _, prompt := range []string{"How is the disk?", "Is it still fine?"} {
		if err := service.ExecuteStream(context.Background(), ExecuteRequest{SessionID: "s1", Prompt: prompt}, func(StreamEvent) {}); err != nil {
			t.Errorf("ExecuteStream(%q): %v", prompt, err)
		}
	}
	if len(rejected) > 0 {
		t.Errorf("empty messages were sent: %v", rejected)
	}
}
