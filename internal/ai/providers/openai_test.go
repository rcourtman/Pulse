package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type readOnceEOFBody struct {
	payload []byte
	read    bool
}

func (b *readOnceEOFBody) Read(p []byte) (int, error) {
	if b.read {
		return 0, io.EOF
	}
	b.read = true
	n := copy(p, b.payload)
	return n, io.EOF
}

func (b *readOnceEOFBody) Close() error {
	return nil
}

type blockingReadCloser struct {
	closed chan struct{}
	once   sync.Once
}

func newBlockingReadCloser() *blockingReadCloser {
	return &blockingReadCloser{closed: make(chan struct{})}
}

func (b *blockingReadCloser) Read([]byte) (int, error) {
	<-b.closed
	return 0, io.ErrClosedPipe
}

func (b *blockingReadCloser) Close() error {
	b.once.Do(func() {
		close(b.closed)
	})
	return nil
}

type readOnceThenBlockBody struct {
	payload []byte
	read    bool
	closed  chan struct{}
	once    sync.Once
}

func newReadOnceThenBlockBody(payload string) *readOnceThenBlockBody {
	return &readOnceThenBlockBody{
		payload: []byte(payload),
		closed:  make(chan struct{}),
	}
}

func (b *readOnceThenBlockBody) Read(p []byte) (int, error) {
	if !b.read {
		b.read = true
		return copy(p, b.payload), nil
	}
	<-b.closed
	return 0, io.ErrClosedPipe
}

func (b *readOnceThenBlockBody) Close() error {
	b.once.Do(func() {
		close(b.closed)
	})
	return nil
}

func TestOpenAIClient_ChatStream_Success(t *testing.T) {
	// Mock OpenAI SSE stream
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		// Send SSE events
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			`{"id":"chatcmpl-1","choices":[{"delta":{"content":"Hello"}}],"object":"chat.completion.chunk"}`,
			`{"id":"chatcmpl-1","choices":[{"delta":{"content":" World"}}],"object":"chat.completion.chunk"}`,
			`[DONE]`,
		}

		for _, event := range events {
			if event == "[DONE]" {
				fmt.Fprintf(w, "data: %s\n\n", event)
			} else {
				fmt.Fprintf(w, "data: %s\n\n", event)
			}
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)

	var receivedContent string
	var doneCalled bool

	callback := func(event StreamEvent) {
		switch event.Type {
		case "content":
			if data, ok := event.Data.(ContentEvent); ok {
				receivedContent += data.Text
			}
		case "done":
			doneCalled = true
		}
	}

	req := ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}

	err := client.ChatStream(context.Background(), req, callback)
	require.NoError(t, err)
	assert.Equal(t, "Hello World", receivedContent)
	assert.True(t, doneCalled)
}

func TestOpenAIClient_ChatStream_RetriesTransientStartupError(t *testing.T) {
	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", 0)
	attempts := 0
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n" +
						"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	var content string
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		if event.Type == "content" {
			content += event.Data.(ContentEvent).Text
		}
	})

	require.NoError(t, err)
	assert.Equal(t, 2, attempts)
	assert.Equal(t, "ok", content)
}

// The OpenCode gateway answers Go plan completions that carry no session ID
// with HTTP 400 MissingSessionID (#7409).
func TestOpenAIClient_OpenCodeGatewayGetsSessionID(t *testing.T) {
	const goPlanURL = "https://opencode.ai/inference/go/openai/v1"
	var sessions []string
	gateway := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		session := r.Header.Get("x-opencode-session")
		sessions = append(sessions, session)
		assert.Equal(t, "Pulse", r.Header.Get("User-Agent"))
		status, contentType := http.StatusOK, "application/json"
		body := `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`
		if session == "" {
			status = http.StatusBadRequest
			body = `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing x-opencode-session"}}`
		} else if r.Header.Get("Accept") == "text/event-stream" {
			contentType = "text/event-stream"
			body = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n" +
				"data: [DONE]\n"
		}
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{contentType}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	client := NewOpenAIClient("sk-test", "openai:m", goPlanURL, 0)
	client.client, client.streamClient = gateway, gateway

	request := ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}
	_, err := client.Chat(context.Background(), request)
	require.NoError(t, err)
	require.NoError(t, client.ChatStream(context.Background(), request, func(StreamEvent) {}))
	require.Len(t, sessions, 2)
	assert.Equal(t, sessions[0], sessions[1], "one client keeps one session")
	assert.NotEqual(t, sessions[0], NewOpenAIClient("sk-test", "openai:m", goPlanURL, 0).gatewaySessionID)

	for _, target := range []string{
		openaiAPIURL,
		"https://openrouter.ai/api/v1/chat/completions",
		"http://localhost:8080/v1/chat/completions",
		"https://opencode.ai.example.com/v1/chat/completions",
		"https://example.com/opencode.ai/v1/chat/completions",
	} {
		req := httptest.NewRequest(http.MethodPost, target, nil)
		NewOpenAIClient("sk-test", "openai:m", target, 0).applyProviderHeaders(req)
		assert.Empty(t, req.Header.Get("x-opencode-session"), target)
		assert.Empty(t, req.Header.Get("User-Agent"), target)
	}
}

func TestNewOpenAIClient_StreamTimeouts(t *testing.T) {
	// The waits for the stream to start (response headers, first chunk) honor
	// the configured request timeout: local backends hold headers during model
	// load and can spend minutes on prompt processing. Only the inter-chunk
	// gap keeps the short stall bound.
	client := NewOpenAIClient("sk-test", "gpt-4", "https://api.openai.com/v1", 0)
	require.NotNil(t, client.streamClient.Transport)
	assert.Equal(t, openaiStreamChunkTimeout, client.streamChunkTimeout)
	assert.Equal(t, 300*time.Second, client.streamFirstChunkTimeout)

	shortTimeoutClient := NewOpenAIClient("sk-test", "gpt-4", "https://api.openai.com/v1", 2*time.Second)
	require.NotNil(t, shortTimeoutClient.streamClient.Transport)
	assert.Equal(t, 2*time.Second, shortTimeoutClient.streamChunkTimeout)
	assert.Equal(t, 2*time.Second, shortTimeoutClient.streamFirstChunkTimeout)
}

// TestOpenAIClient_ChatStream_ReasoningPhaseOutlivesRequestTimeout guards the
// thinking-model path (#1576). qwen3 served via Ollama's OpenAI-compatible
// endpoint streams per-token "reasoning" deltas with empty content for most of
// the turn; that live activity must not be killed by a wall-clock cap at the
// configured request timeout. Here the stream stays busy well past the 150ms
// request timeout and must still complete.
func TestOpenAIClient_ChatStream_ReasoningPhaseOutlivesRequestTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		for i := 0; i < 20; i++ {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"\",\"reasoning\":\"think%d \"}}]}\n\n", i)
			flusher.Flush()
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 150*time.Millisecond)

	var thinkingChunks int
	var content string
	var doneCalled bool
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		switch event.Type {
		case "thinking":
			thinkingChunks++
		case "content":
			content += event.Data.(ContentEvent).Text
		case "done":
			doneCalled = true
		}
	})

	require.NoError(t, err)
	assert.Equal(t, 20, thinkingChunks)
	assert.Equal(t, "answer", content)
	assert.True(t, doneCalled)
}

func TestNewOpenAICompatibleClient_NormalizesProviderBasePaths(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		baseURL  string
		wantURL  string
	}{
		{
			name:     "host only appends openai v1 chat path",
			provider: "openai",
			baseURL:  "https://api.example.com",
			wantURL:  "https://api.example.com/v1/chat/completions",
		},
		{
			name:     "v1 path appends chat completions",
			provider: "groq",
			baseURL:  "https://api.groq.com/openai/v1",
			wantURL:  "https://api.groq.com/openai/v1/chat/completions",
		},
		{
			name:     "v4 provider path keeps provider path",
			provider: "zai",
			baseURL:  "https://api.z.ai/api/paas/v4",
			wantURL:  "https://api.z.ai/api/paas/v4/chat/completions",
		},
		{
			name:     "inference path keeps provider path",
			provider: "fireworks",
			baseURL:  "https://api.fireworks.ai/inference/v1",
			wantURL:  "https://api.fireworks.ai/inference/v1/chat/completions",
		},
		{
			name:     "completion endpoint becomes chat completions",
			provider: "mistral",
			baseURL:  "https://api.mistral.ai/v1/completions",
			wantURL:  "https://api.mistral.ai/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewOpenAICompatibleClient(tt.provider, "sk-test", tt.provider+":model-id", tt.baseURL, 0)
			assert.Equal(t, tt.provider, client.Name())
			assert.Equal(t, tt.wantURL, client.baseURL)
			assert.Equal(t, "model-id", client.model)
		})
	}
}

func TestOpenAIClient_ChatStream_TimesOutWaitingForFirstStreamChunk(t *testing.T) {
	body := newBlockingReadCloser()
	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", time.Second)
	// The wait for first bytes honors the full request timeout (local backends
	// can spend minutes on prompt processing), not the inter-chunk gap bound.
	client.streamFirstChunkTimeout = 10 * time.Millisecond
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       body,
			}, nil
		}),
	}

	started := time.Now()
	var eventCount int
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(StreamEvent) {
		eventCount++
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream chunk timed out")
	assert.Less(t, time.Since(started), 200*time.Millisecond)
	assert.Equal(t, 0, eventCount)
}

func TestOpenAIClient_ChatStream_TimesOutWaitingForLaterStreamChunk(t *testing.T) {
	body := newReadOnceThenBlockBody(`data: {"choices":[{"delta":{"content":"first"}}]}` + "\n\n")
	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", time.Second)
	client.streamChunkTimeout = 10 * time.Millisecond
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       body,
			}, nil
		}),
	}

	started := time.Now()
	var content string
	var doneCalled bool
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		switch event.Type {
		case "content":
			content += event.Data.(ContentEvent).Text
		case "done":
			doneCalled = true
		}
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream chunk timed out")
	assert.Less(t, time.Since(started), 200*time.Millisecond)
	assert.Equal(t, "first", content)
	assert.False(t, doneCalled)
}

func TestOpenAIClient_ChatStream_RequestIdleTimeoutExtendsLaterChunkWait(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"first\"}}]}\n\n")
		flusher.Flush()
		time.Sleep(40 * time.Millisecond)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, time.Second)
	client.streamChunkTimeout = 10 * time.Millisecond
	var content string
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages:          []Message{{Role: "user", Content: "Hi"}},
		StreamIdleTimeout: 100 * time.Millisecond,
	}, func(event StreamEvent) {
		if event.Type == "content" {
			content += event.Data.(ContentEvent).Text
		}
	})

	require.NoError(t, err)
	assert.Equal(t, "first", content)
}

func TestStreamChunkTimeoutForRequestHonorsConfiguredLimit(t *testing.T) {
	assert.Equal(t, 12*time.Second, streamChunkTimeoutForRequest(12*time.Second, 5*time.Minute, 0))
	assert.Equal(t, time.Minute, streamChunkTimeoutForRequest(12*time.Second, 5*time.Minute, time.Minute))
	assert.Equal(t, 30*time.Second, streamChunkTimeoutForRequest(12*time.Second, 30*time.Second, time.Minute))
}

// TestOpenAIClient_ChatStream_OpenRouterReasoning guards the OpenRouter reasoning
// path. OpenRouter (and other OpenAI-compatible gateways) stream chain-of-thought
// in the "reasoning" delta field rather than DeepSeek's "reasoning_content". A
// reasoning model routed via OpenRouter must surface those tokens as live thinking
// events; previously they were dropped, leaving the user with a long dead pause.
func TestOpenAIClient_ChatStream_OpenRouterReasoning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			`{"id":"gen-1","choices":[{"delta":{"reasoning":"Let me "}}]}`,
			`{"id":"gen-1","choices":[{"delta":{"reasoning":"think."}}]}`,
			`{"id":"gen-1","choices":[{"delta":{"content":"Answer"}}]}`,
			`{"id":"gen-1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`[DONE]`,
		}
		for _, event := range events {
			fmt.Fprintf(w, "data: %s\n\n", event)
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "deepseek/deepseek-v4-pro", server.URL, 0)

	var thinking, content string
	var doneCalled bool
	callback := func(event StreamEvent) {
		switch event.Type {
		case "thinking":
			if data, ok := event.Data.(ThinkingEvent); ok {
				thinking += data.Text
			}
		case "content":
			if data, ok := event.Data.(ContentEvent); ok {
				content += data.Text
			}
		case "done":
			doneCalled = true
		}
	}

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}, callback)
	require.NoError(t, err)
	assert.Equal(t, "Let me think.", thinking, "OpenRouter 'reasoning' deltas should surface as thinking events")
	assert.Equal(t, "Answer", content)
	assert.True(t, doneCalled)
}

func TestOpenAIClient_ChatStream_OpenRouterDefaultsCompletionBudget(t *testing.T) {
	var captured openaiStreamRequest
	client := NewOpenAIClient("sk-test", "openrouter:deepseek/deepseek-v4-pro", "https://openrouter.ai/api/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n" +
						"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(StreamEvent) {})

	require.NoError(t, err)
	assert.Equal(t, openrouterDefaultMaxCompletionTokens, captured.MaxCompletionTokens)
	assert.Zero(t, captured.MaxTokens)
}

func TestOpenAIClient_ChatStream_OpenRouterSerializesReasoningEffort(t *testing.T) {
	var captured openaiStreamRequest
	client := NewOpenAICompatibleClient("openrouter", "sk-test", "openrouter:qwen/qwen3.5-plus", "https://openrouter.ai/api/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Propose the observer."}},
		ReasoningEffort: ReasoningEffortLow,
	}, func(StreamEvent) {})

	require.NoError(t, err)
	require.NotNil(t, captured.Reasoning)
	assert.Equal(t, ReasoningEffortLow, captured.Reasoning.Effort)
}

func TestOpenAIClient_ChatStream_OpenAIDoesNotDefaultCompletionBudget(t *testing.T) {
	var captured openaiStreamRequest
	client := NewOpenAIClient("sk-test", "gpt-4", "https://api.openai.com/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n" +
						"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	}, func(StreamEvent) {})

	require.NoError(t, err)
	assert.Zero(t, captured.MaxCompletionTokens)
	assert.Zero(t, captured.MaxTokens)
}

func TestOpenAIClient_Chat_OpenRouterDefaultsCompletionBudget(t *testing.T) {
	var captured openaiRequest
	client := NewOpenAIClient("sk-test", "openrouter:deepseek/deepseek-v4-pro", "https://openrouter.ai/api/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-1","model":"deepseek/deepseek-v4-pro","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
				)),
			}, nil
		}),
	}

	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	})

	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, openrouterDefaultMaxCompletionTokens, captured.MaxCompletionTokens)
	assert.Zero(t, captured.MaxTokens)
}

func TestOpenAIClient_Chat_OpenRouterSerializesReasoningEffort(t *testing.T) {
	var captured openaiRequest
	client := NewOpenAICompatibleClient("openrouter", "sk-test", "openrouter:qwen/qwen3.5-plus", "https://openrouter.ai/api/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-1","model":"qwen/qwen3.5-plus","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
				)),
			}, nil
		}),
	}

	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Propose the observer."}},
		ReasoningEffort: ReasoningEffortLow,
	})

	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	require.NotNil(t, captured.Reasoning)
	assert.Equal(t, ReasoningEffortLow, captured.Reasoning.Effort)
}

func TestOpenAIClient_Chat_NonOpenRouterOmitsReasoningEffort(t *testing.T) {
	var captured openaiRequest
	client := NewOpenAIClient("sk-test", "gpt-4", "https://api.openai.com/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-1","model":"gpt-4","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
				)),
			}, nil
		}),
	}

	_, err := client.Chat(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Hi"}},
		ReasoningEffort: ReasoningEffortLow,
	})

	require.NoError(t, err)
	assert.Nil(t, captured.Reasoning)
	assert.Empty(t, captured.ReasoningEffort)
}

func TestOpenAIClient_ChatAndStream_CustomEndpointForwardsReasoningEffort(t *testing.T) {
	var chatCaptured openaiRequest
	client := NewOpenAIClient("sk-test", "qwen3-35b-a3b", "http://127.0.0.1:8080/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&chatCaptured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-1","model":"qwen3-35b-a3b","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
				)),
			}, nil
		}),
	}

	_, err := client.Chat(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Check cluster"}},
		ReasoningEffort: ReasoningEffortNone,
	})
	require.NoError(t, err)
	assert.Nil(t, chatCaptured.Reasoning)
	assert.Equal(t, ReasoningEffortNone, chatCaptured.ReasoningEffort)

	var streamCaptured openaiStreamRequest
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&streamCaptured); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	err = client.ChatStream(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Check cluster"}},
		ReasoningEffort: ReasoningEffortNone,
	}, func(StreamEvent) {})
	require.NoError(t, err)
	assert.Nil(t, streamCaptured.Reasoning)
	assert.Equal(t, ReasoningEffortNone, streamCaptured.ReasoningEffort)
}

func TestOpenAIClient_Chat_OfficialReasoningModelForwardsReasoningEffortAndDeepSeekOmits(t *testing.T) {
	official := NewOpenAIClient("sk-test", "gpt-5-mini", "https://api.openai.com/v1", 0)
	assert.Equal(t, ReasoningEffortLow, official.openAICompatibleReasoningEffort("gpt-5-mini", ReasoningEffortLow))
	assert.Equal(t, ReasoningEffortNone, official.openAICompatibleReasoningEffort("gpt-5-mini", ReasoningEffortNone))
	assert.Empty(t, official.openAICompatibleReasoningEffort("gpt-4o", ReasoningEffortLow))

	deepseek := NewOpenAICompatibleClient("deepseek", "sk-test", "deepseek-chat", "https://api.deepseek.com", 0)
	assert.Empty(t, deepseek.openAICompatibleReasoningEffort("deepseek-chat", ReasoningEffortLow))

	openrouter := NewOpenAICompatibleClient("openrouter", "sk-test", "qwen/qwen3.5-plus", "https://openrouter.ai/api/v1", 0)
	assert.Empty(t, openrouter.openAICompatibleReasoningEffort("qwen/qwen3.5-plus", ReasoningEffortNone))
	require.NotNil(t, openrouter.openRouterReasoning(ReasoningEffortNone))
	assert.Equal(t, ReasoningEffortNone, openrouter.openRouterReasoning(ReasoningEffortNone).Effort)
}

func TestOpenAIClient_Chat_DropsReasoningEffortWhenEndpointRejectsIt(t *testing.T) {
	var requests []openaiRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req openaiRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		requests = append(requests, req)
		if req.ReasoningEffort != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: reasoning_effort","type":"invalid_request_error"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-1",
			Model: req.Model,
			Choices: []openaiChoice{{
				Message:      openaiRespMsg{Role: "assistant", Content: "ok"},
				FinishReason: "stop",
			}},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("key", "qwen3-8b", server.URL, 0)
	req := ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Hi"}},
		ReasoningEffort: ReasoningEffortNone,
	}
	resp, err := client.Chat(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	require.Len(t, requests, 2)
	assert.Equal(t, ReasoningEffortNone, requests[0].ReasoningEffort)
	assert.Empty(t, requests[1].ReasoningEffort)
	assert.True(t, client.reasoningEffortUnsupported.Load())

	// Subsequent calls on the same client omit reasoning_effort proactively.
	_, err = client.Chat(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, requests, 3)
	assert.Empty(t, requests[2].ReasoningEffort)
}

func TestOpenAIClient_ChatStream_DropsReasoningEffortWhenEndpointRejectsIt(t *testing.T) {
	var requests []openaiStreamRequest
	client := NewOpenAIClient("key", "qwen3-8b", "https://gateway.example.com/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var req openaiStreamRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			requests = append(requests, req)
			if req.ReasoningEffort != "" {
				return &http.Response{
					StatusCode: http.StatusUnprocessableEntity,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Extra inputs are not permitted: reasoning_effort"}}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	var content strings.Builder
	err := client.ChatStream(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Hi"}},
		ReasoningEffort: ReasoningEffortNone,
	}, func(event StreamEvent) {
		if event.Type == "content" {
			content.WriteString(event.Data.(ContentEvent).Text)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", content.String())
	require.Len(t, requests, 2)
	assert.Equal(t, ReasoningEffortNone, requests[0].ReasoningEffort)
	assert.Empty(t, requests[1].ReasoningEffort)
	assert.True(t, client.reasoningEffortUnsupported.Load())

	// Second streamed call omits reasoning_effort directly.
	err = client.ChatStream(context.Background(), ChatRequest{
		Messages:        []Message{{Role: "user", Content: "Hi again"}},
		ReasoningEffort: ReasoningEffortLow,
	}, func(StreamEvent) {})
	require.NoError(t, err)
	require.Len(t, requests, 3)
	assert.Empty(t, requests[2].ReasoningEffort)
}

func TestOpenAIClient_Chat_ComposesMaxCompletionTokensAndReasoningEffortFallback(t *testing.T) {
	var requests []openaiRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req openaiRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		requests = append(requests, req)
		if req.MaxTokens > 0 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(maxTokensRejection())
			return
		}
		if req.ReasoningEffort != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'reasoning_effort' is not supported with this model."}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-1",
			Model: req.Model,
			Choices: []openaiChoice{{
				Message:      openaiRespMsg{Role: "assistant", Content: "ok"},
				FinishReason: "stop",
			}},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("key", "opaque-model", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		MaxTokens:       512,
		ReasoningEffort: ReasoningEffortNone,
		Messages:        []Message{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	require.Len(t, requests, 3)
	assert.Equal(t, 512, requests[0].MaxTokens)
	assert.Equal(t, ReasoningEffortNone, requests[0].ReasoningEffort)
	assert.Equal(t, 512, requests[1].MaxCompletionTokens)
	assert.Equal(t, ReasoningEffortNone, requests[1].ReasoningEffort)
	assert.Equal(t, 512, requests[2].MaxCompletionTokens)
	assert.Empty(t, requests[2].ReasoningEffort)
	assert.True(t, client.completionBudgetLearned.Load())
	assert.True(t, client.reasoningEffortUnsupported.Load())
}

func TestOpenAIClient_OpenRouterOmitsInvalidReasoningEffort(t *testing.T) {
	client := NewOpenAICompatibleClient("openrouter", "sk-test", "qwen/qwen3.5-plus", "https://openrouter.ai/api/v1", 0)
	assert.Nil(t, client.openRouterReasoning(ReasoningEffort("unbounded")))
}

func TestOpenAIClient_Chat_KeepsReasoningOutOfVisibleContent(t *testing.T) {
	client := NewOpenAIClient("sk-test", "openrouter:deepseek/deepseek-v4-pro", "https://openrouter.ai/api/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-1","model":"deepseek/deepseek-v4-pro","choices":[{"message":{"role":"assistant","reasoning":"We need to inspect the prompt before answering."},"finish_reason":"stop"}]}`,
				)),
			}, nil
		}),
	}

	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
	})

	require.NoError(t, err)
	assert.Empty(t, resp.Content)
	assert.Equal(t, "We need to inspect the prompt before answering.", resp.ReasoningContent)
}

func TestOpenAIClient_ChatStream_ToolCall(t *testing.T) {
	// Mock tool call stream
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")

		events := []string{
			`{"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_123","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
			`{"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"loc"}}]}}]}`,
			`{"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"NYC\"}"}}]}}]}`,
			`[DONE]`,
		}

		for _, event := range events {
			fmt.Fprintf(w, "data: %s\n\n", event)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)

	var toolCalls []ToolCall
	var toolStartIndex int
	var toolProgressEvents []ToolProgressEvent

	callback := func(event StreamEvent) {
		t.Logf("Received event type: %s", event.Type)
		if event.Type == "tool_start" {
			toolStartIndex++
		}
		if event.Type == "tool_progress" {
			if data, ok := event.Data.(ToolProgressEvent); ok {
				toolProgressEvents = append(toolProgressEvents, data)
			}
		}
		if event.Type == "done" {
			if data, ok := event.Data.(DoneEvent); ok {
				t.Logf("Received DONE event with %d tool calls", len(data.ToolCalls))
				toolCalls = data.ToolCalls
			} else {
				t.Logf("Received DONE event but type assertion to DoneEvent failed. Actual type: %T", event.Data)
			}
		}
	}

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user"}}}, callback)
	require.NoError(t, err)

	// Check that we got a tool_start event
	assert.Equal(t, 1, toolStartIndex, "Should have received 1 tool_start event")
	require.Len(t, toolProgressEvents, 2, "tool argument deltas should stream as progress events")
	assert.Equal(t, "call_123", toolProgressEvents[0].ID)
	assert.Equal(t, "get_weather", toolProgressEvents[0].Name)
	assert.Equal(t, "pending", toolProgressEvents[0].Phase)
	assert.Equal(t, "Receiving tool input.", toolProgressEvents[0].Message)
	assert.Equal(t, `{"loc`, toolProgressEvents[0].RawInput)
	assert.Nil(t, toolProgressEvents[0].Input)
	assert.Equal(t, "Prepared tool input.", toolProgressEvents[1].Message)
	assert.Equal(t, map[string]interface{}{"location": "NYC"}, toolProgressEvents[1].Input)

	// Check accumulated tool calls in done event
	require.Len(t, toolCalls, 1)
	assert.Equal(t, "call_123", toolCalls[0].ID)
	assert.Equal(t, "get_weather", toolCalls[0].Name)
	assert.Equal(t, map[string]interface{}{"location": "NYC"}, toolCalls[0].Input)
}

func TestOpenAIClient_ChatStream_ToolCallEOFWithBufferedDone(t *testing.T) {
	payload := strings.Join([]string{
		`data: {"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_123","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
		``,
		`data: {"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"loc"}}]}}]}`,
		``,
		`data: {"id":"chatcmpl-2","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"NYC\"}"}}]}}]}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &readOnceEOFBody{payload: []byte(payload)},
			}, nil
		}),
	}

	var toolStarts int
	var doneEvent DoneEvent
	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}, func(event StreamEvent) {
		switch event.Type {
		case "tool_start":
			toolStarts++
		case "done":
			doneCalled = true
			doneEvent = event.Data.(DoneEvent)
		}
	})
	require.NoError(t, err)
	require.True(t, doneCalled)
	assert.Equal(t, 1, toolStarts)
	require.Len(t, doneEvent.ToolCalls, 1)
	assert.Equal(t, "tool_use", doneEvent.StopReason)
	assert.Equal(t, "call_123", doneEvent.ToolCalls[0].ID)
	assert.Equal(t, "get_weather", doneEvent.ToolCalls[0].Name)
	assert.Equal(t, map[string]interface{}{"location": "NYC"}, doneEvent.ToolCalls[0].Input)
}

func TestOpenAIClient_ChatStream_EOFWithoutDoneFinalizesToolCalls(t *testing.T) {
	payload := strings.Join([]string{
		`data: {"id":"chatcmpl-3","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_999","type":"function","function":{"name":"lookup_host","arguments":"{\"host\":\"nas01\"}"}}]}}]}`,
		``,
		`data: {"id":"chatcmpl-3","choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":12,"completion_tokens":8}}`,
		``,
	}, "\n")

	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &readOnceEOFBody{payload: []byte(payload)},
			}, nil
		}),
	}

	var doneEvent DoneEvent
	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}, func(event StreamEvent) {
		if event.Type == "done" {
			doneCalled = true
			doneEvent = event.Data.(DoneEvent)
		}
	})
	require.NoError(t, err)
	require.True(t, doneCalled)
	require.Len(t, doneEvent.ToolCalls, 1)
	assert.Equal(t, "tool_use", doneEvent.StopReason)
	assert.Equal(t, 12, doneEvent.InputTokens)
	assert.Equal(t, 8, doneEvent.OutputTokens)
	assert.Equal(t, "call_999", doneEvent.ToolCalls[0].ID)
	assert.Equal(t, "lookup_host", doneEvent.ToolCalls[0].Name)
	assert.Equal(t, map[string]interface{}{"host": "nas01"}, doneEvent.ToolCalls[0].Input)
}

func TestOpenAIClient_ChatStream_EOFWithoutDoneRejectsIncompleteToolCall(t *testing.T) {
	payload := strings.Join([]string{
		`data: {"id":"chatcmpl-4","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_incomplete","type":"function","function":{"name":"lookup_host","arguments":"{\"host\""}}]}}]}`,
		``,
	}, "\n")

	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &readOnceEOFBody{payload: []byte(payload)},
			}, nil
		}),
	}

	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}, func(event StreamEvent) {
		if event.Type == "done" {
			doneCalled = true
		}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream ended before tool call completion")
	assert.False(t, doneCalled)
}

func TestOpenAIClient_ChatStream_EOFWithoutDoneFinalizesStopResponse(t *testing.T) {
	payload := strings.Join([]string{
		`data: {"id":"chatcmpl-5","choices":[{"delta":{"content":"Done"}}]}`,
		``,
		`data: {"id":"chatcmpl-5","choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`,
		``,
	}, "\n")

	client := NewOpenAIClient("sk-test", "gpt-4", "https://example.invalid/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &readOnceEOFBody{payload: []byte(payload)},
			}, nil
		}),
	}

	var content string
	var doneEvent DoneEvent
	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "Hi"}}}, func(event StreamEvent) {
		switch event.Type {
		case "content":
			content += event.Data.(ContentEvent).Text
		case "done":
			doneCalled = true
			doneEvent = event.Data.(DoneEvent)
		}
	})
	require.NoError(t, err)
	require.True(t, doneCalled)
	assert.Equal(t, "Done", content)
	assert.Equal(t, "end_turn", doneEvent.StopReason)
	assert.Equal(t, 7, doneEvent.InputTokens)
	assert.Equal(t, 3, doneEvent.OutputTokens)
	assert.Empty(t, doneEvent.ToolCalls)
}

func TestOpenAIClient_Chat_ToolChoiceNone_DropsTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))

		if tools, ok := got["tools"]; ok {
			toolList, isList := tools.([]interface{})
			require.True(t, isList, "tools field should be a JSON array when present")
			assert.Len(t, toolList, 0, "tools should be omitted or empty when tool_choice is none")
		}
		_, hasToolChoice := got["tool_choice"]
		assert.False(t, hasToolChoice, "tool_choice should be omitted when tools are dropped")

		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-none-tools",
			Model: "gpt-4",
			Choices: []openaiChoice{
				{
					Message:      openaiRespMsg{Role: "assistant", Content: "No tools"},
					FinishReason: "stop",
				},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]interface{}{"type": "object"},
			},
		},
		ToolChoice: &ToolChoice{Type: ToolChoiceNone},
	})
	require.NoError(t, err)
	assert.Equal(t, "No tools", resp.Content)
}

func TestOpenAIClient_Chat_ToolChoiceRequired_KeepsToolsAndRequiresCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))

		assert.Equal(t, "required", got["tool_choice"])
		tools, ok := got["tools"].([]interface{})
		require.True(t, ok, "tools field should be present when tool_choice is required")
		require.Len(t, tools, 1)
		tool, ok := tools[0].(map[string]interface{})
		require.True(t, ok, "tool should be an object")
		assert.Equal(t, "function", tool["type"])
		fn, ok := tool["function"].(map[string]interface{})
		require.True(t, ok, "function definition should be an object")
		assert.Equal(t, "get_time", fn["name"])

		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-required-tools",
			Model: "gpt-4",
			Choices: []openaiChoice{
				{
					Message: openaiRespMsg{
						Role: "assistant",
						ToolCalls: []openaiToolCall{
							{
								ID:   "call_1",
								Type: "function",
								Function: openaiToolFunction{
									Name:      "get_time",
									Arguments: `{"tz":"UTC"}`,
								},
							},
						},
					},
					FinishReason: "tool_calls",
				},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]interface{}{"type": "object"},
			},
		},
		ToolChoice: &ToolChoice{Type: ToolChoiceRequired},
	})
	require.NoError(t, err)
	require.Len(t, resp.ToolCalls, 1)
	assert.Equal(t, "call_1", resp.ToolCalls[0].ID)
	assert.Equal(t, "get_time", resp.ToolCalls[0].Name)
	assert.Equal(t, "UTC", resp.ToolCalls[0].Input["tz"])
}

func TestOpenAIClient_ChatStream_ToolChoiceNone_DropsTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]interface{}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))

		if tools, ok := got["tools"]; ok {
			toolList, isList := tools.([]interface{})
			require.True(t, isList, "tools field should be a JSON array when present")
			assert.Len(t, toolList, 0, "tools should be omitted or empty when tool_choice is none")
		}
		_, hasToolChoice := got["tool_choice"]
		assert.False(t, hasToolChoice, "tool_choice should be omitted when tools are dropped")

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		events := []string{
			`{"id":"chatcmpl-1","choices":[{"delta":{"content":"Hello"}}],"object":"chat.completion.chunk"}`,
			`[DONE]`,
		}
		for _, event := range events {
			fmt.Fprintf(w, "data: %s\n\n", event)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)
	var content string
	var doneCalled bool

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]interface{}{"type": "object"},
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
	require.NoError(t, err)
	assert.Equal(t, "Hello", content)
	assert.True(t, doneCalled)
}

func TestOpenAIClient_Chat_DeepSeekPreservesReasoningContentForToolTurns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got openaiRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		require.Len(t, got.Messages, 3)
		assert.Equal(t, "assistant", got.Messages[1].Role)
		assert.Equal(t, "I need current state first.", got.Messages[1].ReasoningContent)
		require.Len(t, got.Messages[1].ToolCalls, 1)
		assert.Equal(t, "tool", got.Messages[2].Role)
		assert.Equal(t, "call-1", got.Messages[2].ToolCallID)
		assert.Equal(t, "healthy", got.Messages[2].Content)

		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-deepseek-reasoning",
			Model: "deepseek-v4-flash",
			Choices: []openaiChoice{
				{
					Message:      openaiRespMsg{Role: "assistant", Content: "ok"},
					FinishReason: "stop",
				},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "deepseek-v4-flash", server.URL, 0)
	client.baseURL = strings.TrimSuffix(server.URL, "/") + "/v1/chat/completions#deepseek.com"

	_, err := client.Chat(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "Check status"},
			{
				Role:             "assistant",
				ReasoningContent: "I need current state first.",
				ToolCalls: []ToolCall{
					{ID: "call-1", Name: "pulse_read", Input: map[string]interface{}{"action": "status"}},
				},
			},
			{Role: "tool", ToolResult: &ToolResult{ToolUseID: "call-1", Content: "healthy"}},
		},
	})
	require.NoError(t, err)
}

func TestOpenAIClient_ChatStream_DeepSeekPreservesReasoningContentForToolTurns(t *testing.T) {
	received := make(chan openaiStreamRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got openaiStreamRequest
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode stream request: %v", err)
		}
		received <- got

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "data: %s\n\n", `{"id":"chatcmpl-1","choices":[{"delta":{"content":"ok"}}],"object":"chat.completion.chunk"}`)
		fmt.Fprintf(w, "data: [DONE]\n\n")
		w.(http.Flusher).Flush()
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "deepseek-v4-flash", server.URL, 0)
	client.baseURL = strings.TrimSuffix(server.URL, "/") + "/v1/chat/completions#deepseek.com"

	err := client.ChatStream(context.Background(), ChatRequest{
		Messages: []Message{
			{Role: "user", Content: "Check status"},
			{
				Role:             "assistant",
				ReasoningContent: "I need current state first.",
				ToolCalls: []ToolCall{
					{ID: "call-1", Name: "pulse_read", Input: map[string]interface{}{"action": "status"}},
				},
			},
			{Role: "tool", ToolResult: &ToolResult{ToolUseID: "call-1", Content: "healthy"}},
		},
	}, func(event StreamEvent) {})
	require.NoError(t, err)

	got := <-received
	require.Len(t, got.Messages, 3)
	assert.Equal(t, "assistant", got.Messages[1].Role)
	assert.Equal(t, "I need current state first.", got.Messages[1].ReasoningContent)
	require.Len(t, got.Messages[1].ToolCalls, 1)
	assert.Equal(t, "tool", got.Messages[2].Role)
	assert.Equal(t, "call-1", got.Messages[2].ToolCallID)
	assert.Equal(t, "healthy", got.Messages[2].Content)
}

func TestOpenAIClient_ChatStream_Errors(t *testing.T) {
	t.Run("401 Unauthorized", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": map[string]string{"message": "Invalid API key"},
			})
		}))
		defer server.Close()

		client := NewOpenAIClient("bad-key", "gpt-4", server.URL, 0)
		err := client.ChatStream(context.Background(), ChatRequest{}, nil)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "401")
	})

	t.Run("Invalid Context", func(t *testing.T) {
		// No server needed if context cancelled immediately
		client := NewOpenAIClient("sk", "gpt", "http://localhost:12345", 0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := client.ChatStream(ctx, ChatRequest{}, nil)
		assert.Error(t, err)
	})
}

func TestOpenAIClient_Configuration(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		expected string
	}{
		{
			name:     "Default",
			baseURL:  "",
			expected: "https://api.openai.com/v1/chat/completions",
		},
		{
			name:     "Custom Base URL",
			baseURL:  "https://custom.api/v1",
			expected: "https://custom.api/v1/chat/completions",
		},
		{
			name:     "Custom Full URL",
			baseURL:  "https://custom.api/v1/chat/completions",
			expected: "https://custom.api/v1/chat/completions",
		},
		{
			name:     "OpenRouter Style",
			baseURL:  "https://openrouter.ai/api/v1",
			expected: "https://openrouter.ai/api/v1/chat/completions",
		},
		{
			name:     "DeepSeek Default Full URL",
			baseURL:  "https://api.deepseek.com/chat/completions",
			expected: "https://api.deepseek.com/chat/completions",
		},
		{
			name:     "Root URL",
			baseURL:  "https://my-local-llm:8080",
			expected: "https://my-local-llm:8080/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewOpenAIClient("key", "model", tt.baseURL, 0)
			assert.NotNil(t, client)
			assert.Equal(t, tt.expected, client.baseURL)
		})
	}
}

func TestNewOpenAIClient_StripsOpenRouterPrefix(t *testing.T) {
	client := NewOpenAIClient("key", "openrouter:openai/gpt-4o-mini", "https://openrouter.ai/api/v1", 0)
	assert.Equal(t, "openai/gpt-4o-mini", client.model)
}

func TestOpenAIClient_ListModels(t *testing.T) {
	client := NewOpenAIClient("sk-test", "gpt-4", "https://api.openai.com/v1", 0)
	client.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "https://api.openai.com/v1/models", r.URL.String())
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{
					"data": [
						{"id": "gpt-4", "object": "model", "created": 1234567890, "owned_by": "openai"},
						{"id": "gpt-3.5-turbo", "object": "model", "created": 1234567890, "owned_by": "openai"},
						{"id": "claude-3", "object": "model", "created": 1234567890, "owned_by": "anthropic"}
					]
				}`)),
				Request: r,
			}, nil
		}),
	}

	models, err := client.ListModels(context.Background())
	require.NoError(t, err)

	assert.Len(t, models, 2)
	assert.Equal(t, "gpt-4", models[0].ID)
	assert.Equal(t, "gpt-3.5-turbo", models[1].ID)
}

func TestOpenAIClient_ListModels_CustomBaseURLReturnsCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "qwen2.5-coder:32b", "name": "Qwen Coder 32B", "description": "local coding model", "created": 1234567890},
				{"id": "llama3.3:70b", "object": "model", "created": 1234567891, "owned_by": "custom-lab"},
				{"id": "gpt-4-compatible", "object": "model", "created": 1234567892},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "qwen2.5-coder:32b", server.URL, 0)

	models, err := client.ListModels(context.Background())
	require.NoError(t, err)

	require.Len(t, models, 3)
	assert.Equal(t, "qwen2.5-coder:32b", models[0].ID)
	assert.Equal(t, "Qwen Coder 32B", models[0].Name)
	assert.Equal(t, "local coding model", models[0].Description)
	assert.Equal(t, "llama3.3:70b", models[1].ID)
	assert.Equal(t, "custom-lab", models[1].Description)
	assert.Equal(t, "gpt-4-compatible", models[2].ID)
}

func TestOpenAIClient_ListModels_OpenRouterReturnsCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))
		assert.Equal(t, "https://pulserelay.pro", r.Header.Get("HTTP-Referer"))
		assert.Equal(t, "Pulse", r.Header.Get("X-Title"))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "anthropic/claude-sonnet-4.5", "name": "Claude Sonnet 4.5"},
				{"id": "openai/gpt-4o-mini", "name": "GPT-4o mini", "description": "Fast and cheap"},
				{"id": "meta-llama/llama-3.3-70b-instruct", "name": "Llama 3.3 70B Instruct"},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "openai/gpt-4o-mini", server.URL, 0)
	client.baseURL = strings.TrimSuffix(server.URL, "/") + "/api/v1/chat/completions#openrouter.ai"

	models, err := client.ListModels(context.Background())
	require.NoError(t, err)
	assert.Len(t, models, 3)
	assert.Equal(t, "anthropic/claude-sonnet-4.5", models[0].ID)
	assert.Equal(t, "Claude Sonnet 4.5", models[0].Name)
	assert.Equal(t, "Fast and cheap", models[1].Description)
	assert.Equal(t, "meta-llama/llama-3.3-70b-instruct", models[2].ID)
}

func TestOpenAIClient_TestConnection_OpenRouterValidatesCurrentKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/key", r.URL.Path)
		assert.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))
		assert.Equal(t, "https://pulserelay.pro", r.Header.Get("HTTP-Referer"))
		assert.Equal(t, "Pulse", r.Header.Get("X-Title"))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": map[string]interface{}{
				"label":           "sk-or-v1-test",
				"limit_remaining": 10,
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "openai/gpt-4o-mini", server.URL, 0)
	client.baseURL = strings.TrimSuffix(server.URL, "/") + "/api/v1/chat/completions#openrouter.ai"

	require.NoError(t, client.TestConnection(context.Background()))
}

func TestOpenAIClient_TestConnection_OpenRouterRejectsUnauthenticatedKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/key", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(openaiError{
			Error: openaiErrorDetail{
				Message: "Missing Authentication header",
				Code:    "401",
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("", "openai/gpt-4o-mini", server.URL, 0)
	client.baseURL = strings.TrimSuffix(server.URL, "/") + "/api/v1/chat/completions#openrouter.ai"

	err := client.TestConnection(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "openrouter test connection failed")
	assert.Contains(t, err.Error(), "Missing Authentication header")
}

func TestOpenAIClient_Chat_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer sk-test", r.Header.Get("Authorization"))

		var req openaiRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "gpt-4", req.Model)
		assert.Equal(t, 123, req.MaxTokens)
		assert.Zero(t, req.MaxCompletionTokens)
		assert.Equal(t, 0.7, req.Temperature)
		require.Len(t, req.Tools, 1)
		assert.Equal(t, "function", req.Tools[0].Type)
		assert.Equal(t, "get_time", req.Tools[0].Function.Name)
		assert.Nil(t, req.ToolChoice)

		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-1",
			Model: "gpt-4",
			Choices: []openaiChoice{
				{
					Message:      openaiRespMsg{Role: "assistant", Content: "Hello"},
					FinishReason: "stop",
				},
			},
			Usage: openaiUsage{PromptTokens: 2, CompletionTokens: 3},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)
	resp, err := client.Chat(context.Background(), ChatRequest{
		System:      "You are helpful",
		MaxTokens:   123,
		Temperature: 0.7,
		Messages: []Message{
			{Role: "user", Content: "Hi"},
		},
		Tools: []Tool{
			{
				Name:        "get_time",
				Description: "get time",
				InputSchema: map[string]interface{}{"type": "object"},
			},
			{
				Type: "web_search_20250305",
				Name: "web_search",
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "Hello", resp.Content)
	assert.Equal(t, 2, resp.InputTokens)
	assert.Equal(t, 3, resp.OutputTokens)
}

func TestOpenAIClient_HelperFlags(t *testing.T) {
	client := NewOpenAIClient("sk", "gpt-4", "https://api.openai.com", 0)
	assert.True(t, client.requiresMaxCompletionTokens("o1-mini"))
	assert.False(t, client.requiresMaxCompletionTokens("gpt-4"))
}

// Issue #1837: GPT-5 family models reject max_tokens on api.openai.com and on
// Azure deployments of the same models.
func TestOpenAIClient_RequiresMaxCompletionTokens_GPT5FamilyAndAzure(t *testing.T) {
	official := NewOpenAIClient("sk", "gpt-5.6-luna-2026-07-09", "https://api.openai.com/v1", 0)
	assert.True(t, official.requiresMaxCompletionTokens("gpt-5.6-luna-2026-07-09"))
	assert.True(t, official.requiresMaxCompletionTokens("GPT-5-mini"))
	assert.False(t, official.requiresMaxCompletionTokens("gpt-4o"))

	azure := NewOpenAIClient("key", "gpt-5.6-luna", "https://example.services.ai.azure.com/openai/v1/chat/completions", 0)
	assert.True(t, azure.usesAzureOpenAIEndpoint())
	assert.True(t, azure.requiresMaxCompletionTokens("gpt-5.6-luna"))
	assert.False(t, azure.requiresMaxCompletionTokens("gpt-4o"))

	compatible := NewOpenAIClient("key", "gpt-5.6-luna", "https://gateway.example.com/v1", 0)
	assert.False(t, compatible.requiresMaxCompletionTokens("gpt-5.6-luna"))
	compatible.completionBudgetLearned.Store(true)
	assert.True(t, compatible.requiresMaxCompletionTokens("anything"))
}

func maxTokensRejection() []byte {
	body, _ := json.Marshal(openaiError{Error: openaiErrorDetail{
		Message: "Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.",
		Type:    "invalid_request_error",
		Code:    "unsupported_parameter",
	}})
	return body
}

func TestOpenAIClient_Chat_ResendsWithMaxCompletionTokensWhenRejected(t *testing.T) {
	var requests []openaiRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req openaiRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		requests = append(requests, req)
		if req.MaxTokens > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(maxTokensRejection())
			return
		}
		_ = json.NewEncoder(w).Encode(openaiResponse{
			ID:    "chatcmpl-1",
			Model: req.Model,
			Choices: []openaiChoice{{
				Message:      openaiRespMsg{Role: "assistant", Content: "Hello"},
				FinishReason: "stop",
			}},
			Usage: openaiUsage{PromptTokens: 2, CompletionTokens: 3},
		})
	}))
	defer server.Close()

	// A deployment name that does not reveal the model family, as on Azure.
	client := NewOpenAIClient("key", "luna-prod", server.URL, 0)
	request := ChatRequest{
		MaxTokens:   123,
		Temperature: 0.7,
		Messages:    []Message{{Role: "user", Content: "Hi"}},
	}
	resp, err := client.Chat(context.Background(), request)
	require.NoError(t, err)
	assert.Equal(t, "Hello", resp.Content)
	require.Len(t, requests, 2)
	assert.Equal(t, 123, requests[0].MaxTokens)
	assert.Equal(t, 123, requests[1].MaxCompletionTokens)
	assert.Zero(t, requests[1].MaxTokens)
	assert.Zero(t, requests[1].Temperature)

	// The endpoint's answer is remembered: the next request goes straight out
	// in the accepted form.
	_, err = client.Chat(context.Background(), request)
	require.NoError(t, err)
	require.Len(t, requests, 3)
	assert.Equal(t, 123, requests[2].MaxCompletionTokens)
	assert.Zero(t, requests[2].MaxTokens)
}

func TestOpenAIClient_Chat_OtherBadRequestsAreNotRetried(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(openaiError{Error: openaiErrorDetail{Message: "Invalid value for 'messages'"}})
	}))
	defer server.Close()

	client := NewOpenAIClient("key", "gpt-4o", server.URL, 0)
	_, err := client.Chat(context.Background(), ChatRequest{
		MaxTokens: 5,
		Messages:  []Message{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Invalid value for 'messages'")
	assert.Equal(t, 1, calls)
	assert.False(t, client.completionBudgetLearned.Load())
}

func TestOpenAIClient_ChatStream_ResendsWithMaxCompletionTokensWhenRejected(t *testing.T) {
	var requests []openaiStreamRequest
	client := NewOpenAIClient("key", "luna-prod", "https://gateway.example.com/v1", 0)
	client.streamClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var req openaiStreamRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			requests = append(requests, req)
			if req.MaxTokens > 0 {
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(maxTokensRejection())),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader(
					"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n" +
						"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n" +
						"data: [DONE]\n",
				)),
			}, nil
		}),
	}

	var content strings.Builder
	err := client.ChatStream(context.Background(), ChatRequest{
		MaxTokens:   99,
		Temperature: 0.4,
		Messages:    []Message{{Role: "user", Content: "Hi"}},
	}, func(event StreamEvent) {
		if event.Type == "content" {
			content.WriteString(event.Data.(ContentEvent).Text)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", content.String())
	require.Len(t, requests, 2)
	assert.Equal(t, 99, requests[0].MaxTokens)
	assert.Equal(t, 99, requests[1].MaxCompletionTokens)
	assert.Zero(t, requests[1].MaxTokens)
	assert.Zero(t, requests[1].Temperature)
	assert.True(t, client.completionBudgetLearned.Load())
}

func TestOpenAIClient_SupportsThinking(t *testing.T) {
	client := NewOpenAIClient("sk", "deepseek-reasoner", "https://api.deepseek.com", 0)
	assert.True(t, client.SupportsThinking("deepseek-reasoner"))

	client = NewOpenAIClient("sk", "gpt-4", "https://api.openai.com", 0)
	assert.False(t, client.SupportsThinking("gpt-4"))
}

func TestOpenAIClient_TestConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "gpt-4", "object": "model", "created": 123, "owned_by": "openai"},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("sk-test", "gpt-4", server.URL, 0)
	err := client.TestConnection(context.Background())
	require.NoError(t, err)
}

func TestOpenAIClient_TestConnectionWithoutModelList(t *testing.T) {
	const reply = `{"model":"gw-model","choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`
	tests := []struct {
		name       string
		model      string
		listStatus int
		chatStatus int
		chatBody   string
		wantChats  int
		wantErr    string
	}{
		{"no list, chat works", "gw-model", http.StatusNotFound, http.StatusOK, reply, 1, ""},
		{"list method not allowed, chat works", "gw-model", http.StatusMethodNotAllowed, http.StatusOK, reply, 1, ""},
		{"list not implemented, chat works", "gw-model", http.StatusNotImplemented, http.StatusOK, reply, 1, ""},
		{"no list, chat refuses the key", "gw-model", http.StatusNotFound, http.StatusUnauthorized, `{"error":{"message":"bad key"}}`, 1, "API error (401): bad key"},
		{"no list, chat reply is not a completion", "gw-model", http.StatusNotFound, http.StatusOK, `{}`, 1, "openai test connection failed"},
		{"list refuses the key", "gw-model", http.StatusUnauthorized, http.StatusOK, reply, 0, "API error (401)"},
		{"list forbidden", "gw-model", http.StatusForbidden, http.StatusOK, reply, 0, "API error (403)"},
		{"no list and no model", "", http.StatusNotFound, http.StatusOK, reply, 0, "API error (404)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chats := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					http.Error(w, "no list", tt.listStatus)
					return
				}
				assert.Equal(t, "/v1/chat/completions", r.URL.Path)
				chats++
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Equal(t, "gw-model", body["model"])
				assert.EqualValues(t, connectionTestMaxTokens, body["max_tokens"])
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.chatStatus)
				_, _ = w.Write([]byte(tt.chatBody))
			}))
			defer server.Close()

			err := NewOpenAIClient("sk-test", tt.model, server.URL+"/v1", 0).TestConnection(context.Background())
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
			assert.Equal(t, tt.wantChats, chats)
		})
	}
}

func TestOpenAIClient_ListModelsLocalEndpointSkipsModelsDev(t *testing.T) {
	modelsDevHits := 0
	modelsDevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelsDevHits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer modelsDevServer.Close()

	// Point global cache at our local spy and force it stale so any IsNotable
	// lookup would hit modelsDevServer.
	cache := GetNotableCache()
	cache.mu.Lock()
	origURL := cache.apiURL
	origFetched := cache.lastFetched
	cache.apiURL = modelsDevServer.URL
	cache.lastFetched = time.Time{}
	cache.mu.Unlock()
	defer func() {
		cache.mu.Lock()
		cache.apiURL = origURL
		cache.lastFetched = origFetched
		cache.mu.Unlock()
	}()

	localServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "qwen3.5-27b-instruct", "object": "model", "owned_by": "vllm"},
			},
		})
	}))
	defer localServer.Close()

	client := NewOpenAIClient("", "qwen3.5-27b-instruct", localServer.URL+"/v1", 0)
	models, err := client.ListModels(context.Background())
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, "qwen3.5-27b-instruct", models[0].ID)
	assert.True(t, models[0].Notable)
	assert.Zero(t, modelsDevHits, "local OpenAI-compatible ListModels must never contact models.dev")
}

func TestOpenAIClient_InspectModel_ReadsVLLMMaxModelLen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":            "Qwen/Qwen3.5-27B-Instruct",
					"object":        "model",
					"owned_by":      "vllm",
					"max_model_len": 32768,
				},
			},
		})
	}))
	defer server.Close()

	client := NewOpenAIClient("", "Qwen/Qwen3.5-27B-Instruct", server.URL+"/v1", 0)
	diag, err := client.InspectModel(context.Background(), "openai:Qwen/Qwen3.5-27B-Instruct")
	require.NoError(t, err)
	require.NotNil(t, diag)
	assert.Equal(t, 32768, diag.ContextWindow)
	assert.Equal(t, "vllm", diag.Family)
	assert.True(t, strings.HasPrefix(diag.Fingerprint, "sha256:"))
}

func TestOpenAIClient_InspectModel_FallsBackToLlamaCppProps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen3-14b.gguf", "object": "model", "owned_by": "llamacpp"},
				},
			})
		case "/props":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model_alias": "qwen3-14b.gguf",
				"default_generation_settings": map[string]any{
					"n_ctx": 16384,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewOpenAIClient("", "qwen3-14b.gguf", server.URL+"/v1", 0)
	diag, err := client.InspectModel(context.Background(), "qwen3-14b.gguf")
	require.NoError(t, err)
	require.NotNil(t, diag)
	assert.Equal(t, 16384, diag.ContextWindow)
	assert.Equal(t, "llamacpp", diag.Family)
	assert.True(t, strings.HasPrefix(diag.Fingerprint, "sha256:"))
}

func TestOpenAIClient_InspectModel_SkipsOfficialCloudEndpoint(t *testing.T) {
	client := NewOpenAIClient("sk-test", "gpt-4o-mini", "https://api.openai.com/v1", 0)
	diag, err := client.InspectModel(context.Background(), "gpt-4o-mini")
	require.NoError(t, err)
	assert.Nil(t, diag)
}
