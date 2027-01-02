package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

func newHeaderTestProvider(t *testing.T, baseURL string) Provider {
	t.Helper()
	provider, err := NewForProvider(&config.AIConfig{
		OpenAIAPIKey:  "sk-test",
		OpenAIBaseURL: baseURL,
		OpenAIHeaders: map[string]string{"cf-aig-gateway-id": "pulse", "cf-aig-authorization": "Bearer gateway-secret"},
	}, config.AIProviderOpenAI, "router")
	require.NoError(t, err)
	return provider
}

// The gateway refuses any request without the header and has no model list.
func TestOpenAIHeadersReachGatewayWithoutModelList(t *testing.T) {
	var refused, chats atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("cf-aig-gateway-id") != "pulse" || r.Header.Get("Authorization") != "Bearer sk-test" ||
			r.URL.Path == "/v1/chat/completions" && r.Header.Get("Content-Type") != "application/json" {
			refused.Add(1)
			http.Error(w, "missing header", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		chats.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	provider := newHeaderTestProvider(t, server.URL+"/v1")
	require.NoError(t, provider.TestConnection(context.Background()))
	require.NoError(t, provider.(*OpenAIClient).ChatStream(context.Background(),
		ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, func(StreamEvent) {}))
	require.EqualValues(t, 2, chats.Load())
	require.Zero(t, refused.Load())
}

func TestOpenAIHeadersStayOnTheConfiguredOrigin(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	client := newHeaderTestProvider(t, server.URL).(*OpenAIClient)
	request := ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	_, err := client.Chat(context.Background(), request)
	require.ErrorContains(t, err, "same origin")
	require.ErrorContains(t, client.ChatStream(context.Background(), request, func(StreamEvent) {}), "same origin")
	_, err = client.ListModels(context.Background())
	require.ErrorContains(t, err, "same origin")
	require.Zero(t, leaked.Load())
}

func TestOpenAIHeaderValuesAreMaskedInErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "refused "+r.Header.Get("cf-aig-authorization")+" / gateway-secret", http.StatusForbidden)
	}))
	defer server.Close()

	err := newHeaderTestProvider(t, server.URL).TestConnection(context.Background())
	require.ErrorContains(t, err, "API error (403)")
	require.NotContains(t, err.Error(), "gateway-secret")
}

func TestOpenAIHeadersNeedACustomBaseURLAndTheOpenAIProvider(t *testing.T) {
	cfg := &config.AIConfig{OpenAIAPIKey: "sk-test", GroqAPIKey: "gsk-test", OpenAIHeaders: map[string]string{"x-a": "b"}}
	for _, name := range []string{config.AIProviderOpenAI, config.AIProviderGroq} {
		provider, err := NewForProvider(cfg, name, "model")
		require.NoError(t, err)
		require.Empty(t, provider.(*OpenAIClient).extraHeaders)
		cfg.OpenAIBaseURL = "https://gateway.example/v1"
	}
}
