package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type usageBuckets struct{ input, output, cacheCreation, cacheRead int }

func chatUsage(t *testing.T, client Provider) usageBuckets {
	t.Helper()
	resp, err := client.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	return usageBuckets{resp.InputTokens, resp.OutputTokens, resp.CacheCreationInputTokens, resp.CacheReadInputTokens}
}

func streamUsage(t *testing.T, client StreamingProvider) usageBuckets {
	t.Helper()
	var got usageBuckets
	doneEvents := 0
	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, func(event StreamEvent) {
		if done, ok := event.Data.(DoneEvent); ok {
			doneEvents++
			got = usageBuckets{done.InputTokens, done.OutputTokens, done.CacheCreationInputTokens, done.CacheReadInputTokens}
		}
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if doneEvents != 1 {
		t.Fatalf("done events = %d, want 1", doneEvents)
	}
	return got
}

// Every OpenAI-compatible service counts cached prompt tokens inside
// prompt_tokens, while Pulse keeps cache reads apart from ordinary input.
func TestOpenAICompatibleUsageSeparatesCachedPromptTokens(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		usage string
		want  usageBuckets
	}{
		{"cached", `{"prompt_tokens":40000,"completion_tokens":500,"prompt_tokens_details":{"cached_tokens":32000},"completion_tokens_details":{"reasoning_tokens":300}}`, usageBuckets{input: 8000, output: 500, cacheRead: 32000}},
		{"top level", `{"prompt_tokens":3417,"completion_tokens":10,"cached_tokens":3327}`, usageBuckets{input: 90, output: 10, cacheRead: 3327}},
		{"both places count once", `{"prompt_tokens":100,"completion_tokens":10,"cached_tokens":60,"prompt_tokens_details":{"cached_tokens":60}}`, usageBuckets{input: 40, output: 10, cacheRead: 60}},
		{"all cached", `{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":100}}`, usageBuckets{output: 10, cacheRead: 100}},
		{"no details", `{"prompt_tokens":100,"completion_tokens":10}`, usageBuckets{input: 100, output: 10}},
		{"null details", `{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":null,"cached_tokens":null}`, usageBuckets{input: 100, output: 10}},
		{"unexpected shape", `{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":[],"cached_tokens":"many"}`, usageBuckets{input: 100, output: 10}},
		{"more cached than sent", `{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":900}}`, usageBuckets{output: 10, cacheRead: 100}},
		{"negative cached", `{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":-5}}`, usageBuckets{input: 100, output: 10}},
		{"negative counts", `{"prompt_tokens":-100,"completion_tokens":-10,"prompt_tokens_details":{"cached_tokens":5}}`, usageBuckets{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			completion := `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":` + tc.usage + `}`
			for _, provider := range []string{"openai", "openrouter", "deepseek"} {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/sse") {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n" +
							"data: {\"choices\":[],\"usage\":" + tc.usage + "}\n\ndata: [DONE]\n\n"))
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(completion))
				}))
				buffered := NewOpenAICompatibleClient(provider, "key", "model", server.URL, 5*time.Second)
				streaming := NewOpenAICompatibleClient(provider, "key", "model", server.URL, 5*time.Second)
				streaming.baseURL = server.URL + "/sse"
				if got := chatUsage(t, buffered); got != tc.want {
					t.Errorf("%s chat usage = %+v, want %+v", provider, got, tc.want)
				}
				if got := streamUsage(t, streaming); got != tc.want {
					t.Errorf("%s stream usage = %+v, want %+v", provider, got, tc.want)
				}
				// A server may answer a streaming request with one JSON body.
				if got := streamUsage(t, buffered); got != tc.want {
					t.Errorf("%s buffered stream usage = %+v, want %+v", provider, got, tc.want)
				}
				server.Close()
			}
		})
	}
}

// Gemini counts cached content inside promptTokenCount, and reports billed
// thinking beside candidatesTokenCount rather than inside it.
func TestGeminiUsageSeparatesCachedAndCountsThinkingTokens(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		usage string
		want  usageBuckets
	}{
		{"cached and thinking", `{"promptTokenCount":10000,"cachedContentTokenCount":8000,"candidatesTokenCount":200,"thoughtsTokenCount":700,"totalTokenCount":10900}`, usageBuckets{input: 2000, output: 900, cacheRead: 8000}},
		{"plain", `{"promptTokenCount":100,"candidatesTokenCount":20}`, usageBuckets{input: 100, output: 20}},
		{"thinking only", `{"promptTokenCount":100,"thoughtsTokenCount":50}`, usageBuckets{input: 100, output: 50}},
		{"more cached than sent", `{"promptTokenCount":100,"cachedContentTokenCount":900,"candidatesTokenCount":20}`, usageBuckets{output: 20, cacheRead: 100}},
		{"negative", `{"promptTokenCount":100,"cachedContentTokenCount":-1,"candidatesTokenCount":20,"thoughtsTokenCount":-7}`, usageBuckets{input: 100, output: 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":` + tc.usage + `}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "streamGenerateContent") {
					_, _ = w.Write([]byte("data: " + body + "\n\n"))
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client := NewGeminiClient("key", "gemini-3.8-flash", server.URL, 5*time.Second)
			if got := chatUsage(t, client); got != tc.want {
				t.Errorf("chat usage = %+v, want %+v", got, tc.want)
			}
			if got := streamUsage(t, client); got != tc.want {
				t.Errorf("stream usage = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestGeminiPropagatesModelVersionAndDoesNotFabricateCacheWrites(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		requestModel string
		modelVersion string
		wantModel    string
	}{
		{"auto-routed argon to carbon", "gemini-4-argon", "gemini-4-carbon", "gemini-4-carbon"},
		{"strips models prefix", "gemini-2.5-pro", "models/gemini-3.8-flash", "gemini-3.8-flash"},
		{"falls back to requested model when omitted", "gemini-4-hydrogen", "", "gemini-4-hydrogen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			versionJSON := ""
			if tc.modelVersion != "" {
				versionJSON = `,"modelVersion":"` + tc.modelVersion + `"`
			}
			body := `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]` + versionJSON + `,"usageMetadata":{"promptTokenCount":10000,"cachedContentTokenCount":2000,"candidatesTokenCount":100,"thoughtsTokenCount":50}}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "streamGenerateContent") {
					_, _ = w.Write([]byte("data: " + body + "\n\n"))
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			client := NewGeminiClient("key", tc.requestModel, server.URL, 5*time.Second)
			resp, err := client.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
			if err != nil {
				t.Fatalf("Chat: %v", err)
			}
			if resp.Model != tc.wantModel {
				t.Fatalf("Chat Model = %q, want %q", resp.Model, tc.wantModel)
			}
			if resp.CacheCreationInputTokens != 0 || resp.InputTokens != 8000 || resp.CacheReadInputTokens != 2000 || resp.OutputTokens != 150 {
				t.Fatalf("unexpected Chat usage buckets: %+v", resp)
			}

			var done DoneEvent
			err = client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, func(event StreamEvent) {
				if d, ok := event.Data.(DoneEvent); ok {
					done = d
				}
			})
			if err != nil {
				t.Fatalf("ChatStream: %v", err)
			}
			if done.Model != tc.wantModel {
				t.Fatalf("DoneEvent Model = %q, want %q", done.Model, tc.wantModel)
			}
			if done.CacheCreationInputTokens != 0 || done.InputTokens != 8000 || done.CacheReadInputTokens != 2000 || done.OutputTokens != 150 {
				t.Fatalf("unexpected DoneEvent usage buckets: %+v", done)
			}
		})
	}
}
