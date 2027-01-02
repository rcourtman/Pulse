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

// Servers name a refused reasoning_effort in different places (#7280).
func TestOpenAIRetriesWhenReasoningEffortIsRefusedIndirectly(t *testing.T) {
	for name, refusal := range map[string]string{
		"param only":         `{"error":{"message":"Unrecognized request argument","param":"reasoning_effort"}}`,
		"validation path":    `{"detail":[{"type":"extra_forbidden","loc":["body","reasoning_effort"]}]}`,
		"ollama no thinking": `{"error":{"message":"\"llama3.1:8b\" does not support thinking","type":"invalid_request_error"}}`,
		"ollama think level": `{"error":{"message":"think value \"low\" is not supported for this model"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var sentEffort []bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				effort := strings.Contains(string(body), `"reasoning_effort"`)
				sentEffort = append(sentEffort, effort)
				if effort {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, refusal)
					return
				}
				if strings.Contains(string(body), `"stream":true`) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()
			req := ChatRequest{ReasoningEffort: ReasoningEffortLow, Messages: []Message{{Role: "user", Content: "hi"}}}

			streaming := NewOpenAIClient("k", "m", server.URL+"/v1", time.Minute)
			for i := 0; i < 2; i++ {
				if err := streaming.ChatStream(context.Background(), req, func(StreamEvent) {}); err != nil {
					t.Fatal(err)
				}
			}
			if len(sentEffort) != 3 || !sentEffort[0] || sentEffort[1] || sentEffort[2] {
				t.Fatalf("reasoning_effort per request = %v, want [true false false]", sentEffort)
			}
			if _, err := NewOpenAIClient("k", "m", server.URL+"/v1", time.Minute).Chat(context.Background(), req); err != nil {
				t.Fatal(err)
			}
		})
	}
}
