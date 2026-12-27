package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// wirePatrolChatService runs Patrol through the real chat service, as the API
// adapter does, so a test can script the provider at the HTTP level.
type wirePatrolChatService struct {
	mockChatService
	svc *chat.Service
}

func (w *wirePatrolChatService) GetExecutor() *tools.PulseToolExecutor { return w.svc.GetExecutor() }

func (w *wirePatrolChatService) ExecutePatrolStream(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
	resp, err := w.svc.ExecutePatrolStream(ctx, chat.PatrolRequest{
		Prompt: req.Prompt, SystemPrompt: req.SystemPrompt, SessionID: req.SessionID, ExecutionID: req.ExecutionID,
		UseCase: req.UseCase, MaxTurns: req.MaxTurns, AllowedToolNames: req.AllowedToolNames, FindingDecisionPrompt: req.FindingDecisionPrompt,
	}, func(e chat.StreamEvent) { callback(ChatStreamEvent{Type: e.Type, Data: e.Data}) })
	if resp == nil {
		return nil, err
	}
	return &PatrolStreamResponse{Content: resp.Content, InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens}, err
}

// newWirePatrol returns a Patrol service whose model is a real provider client
// talking to handler. handler receives the 1-based request number.
func newWirePatrol(t *testing.T, provider string, handler func(n int, body string, w http.ResponseWriter, r *http.Request)) (*PatrolService, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		handler(int(calls.Add(1)), string(body), w, r)
	}))
	t.Cleanup(server.Close)

	cfg := &config.AIConfig{Enabled: true, Model: provider + ":test-model", PatrolModel: provider + ":test-model", OpenAIAPIKey: "sk-test", OllamaBaseURL: server.URL, AnthropicAPIKey: "sk-test", GeminiAPIKey: "sk-test"}
	chatSvc := chat.NewService(chat.Config{AIConfig: cfg, DataDir: t.TempDir()})
	chatSvc.SetPatrolProviderFactory(func(string) (providers.StreamingProvider, error) {
		switch provider {
		case "anthropic":
			return providers.NewAnthropicClientWithBaseURL("sk-test", "test-model", server.URL, 5*time.Second), nil
		case "ollama":
			return providers.NewOllamaClient("test-model", server.URL, "", "", 5*time.Second)
		case "gemini":
			return providers.NewGeminiClient("sk-test", "test-model", server.URL, 5*time.Second), nil
		default:
			return providers.NewOpenAIClient("sk-test", "test-model", server.URL, 5*time.Second), nil
		}
	})
	if err := chatSvc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chatSvc.Stop(context.Background()) })

	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = cfg
	svc.provider = &mockProvider{}
	svc.SetChatService(&wirePatrolChatService{svc: chatSvc})
	ps := NewPatrolService(svc, &mockStateProvider{state: models.StateSnapshot{
		Nodes: []models.Node{{ID: "node/pve-1", Name: "pve-1", Status: "online"}},
	}})
	ps.SetConfig(PatrolConfig{Enabled: true, AnalyzeNodes: true})
	return ps, calls
}

func wireSSE(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range events {
		fmt.Fprintf(w, "data: %s\n\n", event)
	}
}

func wireText(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

func anthropicWireText(text, stopReason string) []string {
	return []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":900}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + wireText(text) + `}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"` + stopReason + `"},"usage":{"output_tokens":2048}}`,
		`{"type":"message_stop"}`,
	}
}

// A provider reply that never became a complete answer must not be recorded as
// a healthy check, whatever the provider's way of saying so.
func TestPatrolIncompleteProviderReplyIsNotAllClear(t *testing.T) {
	const partial = "pve-1 is online, but its root filesystem is"
	cases := []struct {
		name     string
		provider string
		reply    func(n int, body string, w http.ResponseWriter, r *http.Request)
	}{
		{"anthropic output limit", "anthropic", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, anthropicWireText(partial, "max_tokens")...)
		}},
		{"anthropic refusal", "anthropic", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, anthropicWireText("I", "refusal")...)
		}},
		{"anthropic stream cut", "anthropic", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, anthropicWireText(partial, "end_turn")[:3]...)
		}},
		{"anthropic overloaded mid-stream", "anthropic", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, append(anthropicWireText(partial, "end_turn")[:3:3], `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)...)
		}},
		{"ollama runner error in stream", "ollama", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":`+wireText(partial)+`},"done":false}`)
			fmt.Fprintln(w, `{"error":"an error was encountered while running the model: unexpected EOF"}`)
		}},
		{"ollama stream cut", "ollama", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":`+wireText(partial)+`},"done":false}`)
		}},
		{"ollama output limit", "ollama", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":`+wireText(partial)+`},"done":true,"done_reason":"length"}`)
		}},
		{"gemini stream cut", "gemini", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"candidates":[{"content":{"parts":[{"text":`+wireText(partial)+`}]}}]}`)
		}},
		{"gemini prompt blocked", "gemini", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`)
		}},
		{"gemini safety stop", "gemini", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"candidates":[{"content":{"parts":[{"text":`+wireText(partial)+`}]},"finishReason":"SAFETY"}]}`)
		}},
		{"gemini output limit", "gemini", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"candidates":[{"content":{"parts":[{"text":`+wireText(partial)+`}]},"finishReason":"MAX_TOKENS"}]}`)
		}},
		{"gemini malformed function call", "gemini", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"candidates":[{"content":{},"finishReason":"MALFORMED_FUNCTION_CALL"}]}`)
		}},
		{"openai error in stream", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":`+wireText(partial)+`}}]}`, `{"error":{"code":502,"message":"Provider disconnected"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}`, `[DONE]`)
		}},
		{"openai error in stream without choices", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"error":{"code":502,"message":"Provider disconnected"}}`, `[DONE]`)
		}},
		{"openai content filter", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":`+wireText(partial)+`},"finish_reason":"content_filter"}]}`, `[DONE]`)
		}},
		{"openai output limit", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":`+wireText(partial)+`},"finish_reason":"length"}]}`, `[DONE]`)
		}},
		{"openai stream cut", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":`+wireText(partial)+`}}]}`)
		}},
		{"openai empty reply", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":""},"finish_reason":"stop"}]}`, `[DONE]`)
		}},
		{"openai thinking only", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"reasoning_content":"pve-1 looks unwell"},"finish_reason":"stop"}]}`, `[DONE]`)
		}},
		{"openai tool call written as text", "openai", func(_ int, _ string, w http.ResponseWriter, _ *http.Request) {
			wireSSE(w, `{"choices":[{"delta":{"content":`+wireText("Let me check the node first.\n<tool_call>{\"name\": \"pulse_query\", \"arguments\": {\"action\": \"list\"}}</tool_call>")+`},"finish_reason":"stop"}]}`, `[DONE]`)
		}},
		{"openai failure after empty reply", "openai", func(n int, _ string, w http.ResponseWriter, _ *http.Request) {
			if n > 1 {
				http.Error(w, `{"error":{"message":"boom"}}`, http.StatusInternalServerError)
				return
			}
			wireSSE(w, `{"choices":[{"delta":{"content":""},"finish_reason":"stop"}]}`, `[DONE]`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ps, calls := newWirePatrol(t, tc.provider, tc.reply)
			ps.runPatrol(context.Background())
			runs := ps.runHistoryStore.GetRecent(1)
			if len(runs) != 1 {
				t.Fatalf("got %d run records, want 1", len(runs))
			}
			run := runs[0]
			t.Logf("calls=%d status=%q summary=%q error=%q detail=%q analysis=%q", calls.Load(), run.Status, run.FindingsSummary, run.ErrorSummary, run.ErrorDetail, run.AIAnalysis)
			if run.Status != "error" || run.ErrorCount == 0 || strings.Contains(run.AIAnalysis, "all clear") {
				t.Fatalf("incomplete reply recorded as status %q, summary %q", run.Status, run.FindingsSummary)
			}
		})
	}
}
