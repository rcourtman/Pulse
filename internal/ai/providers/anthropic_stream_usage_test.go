package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnthropicChatStream_EmitsUsageWithoutDoneWhenStreamInterrupted(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantErr bool
	}{
		{
			name: "anthropic_error_event_after_message_start",
			payload: "event: message_start\n" +
				`data: {"type":"message_start","message":{"usage":{"input_tokens":1200,"cache_creation_input_tokens":300,"cache_read_input_tokens":4500}}}` + "\n\n" +
				"event: message_delta\n" +
				`data: {"type":"message_delta","usage":{"output_tokens":75}}` + "\n\n" +
				"event: error\n" +
				`data: {"type":"error"}` + "\n\n",
			wantErr: true,
		},
		{
			name: "eof_before_message_stop",
			payload: "event: message_start\n" +
				`data: {"type":"message_start","message":{"usage":{"input_tokens":1200,"cache_creation_input_tokens":300,"cache_read_input_tokens":4500}}}` + "\n\n" +
				"event: message_delta\n" +
				`data: {"type":"message_delta","usage":{"output_tokens":75}}` + "\n\n",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tt.payload)
			}))
			defer srv.Close()

			client := NewAnthropicClientWithBaseURL("test-key", "claude-opus-5-5", srv.URL, 0)
			var usageEvents []UsageEvent
			doneCount := 0
			err := client.ChatStream(context.Background(), ChatRequest{
				Messages: []Message{{Role: "user", Content: "ping"}},
			}, func(ev StreamEvent) {
				switch ev.Type {
				case "usage":
					if u, ok := ev.Data.(UsageEvent); ok {
						usageEvents = append(usageEvents, u)
					}
				case "done":
					doneCount++
				}
			})
			if tt.wantErr && err == nil {
				t.Fatal("expected stream error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if doneCount != 0 {
				t.Fatalf("interrupted stream must not emit done, got %d", doneCount)
			}
			if len(usageEvents) != 1 {
				t.Fatalf("expected 1 usage event, got %d", len(usageEvents))
			}
			u := usageEvents[0]
			if u.InputTokens != 1200 || u.OutputTokens != 75 || u.CacheCreationInputTokens != 300 || u.CacheReadInputTokens != 4500 {
				t.Fatalf("unexpected usage event: %+v", u)
			}
		})
	}
}
