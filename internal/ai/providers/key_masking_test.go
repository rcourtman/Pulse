package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProviderErrorsDoNotRepeatTheKey(t *testing.T) {
	const key = "unusual-provider-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "denied %s %v", r.URL.Path, r.Header)
	}))
	defer server.Close()

	ollama, err := NewOllamaClient("m", server.URL, "user", key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for name, provider := range map[string]Provider{
		"anthropic": NewAnthropicClientWithBaseURL(key, "m", server.URL, time.Second),
		"gemini":    NewGeminiClient(key, "m", server.URL, time.Second),
		"openai":    NewOpenAIClient(key, "m", server.URL, time.Second),
		"ollama":    ollama,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := provider.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), "denied") || !strings.Contains(err.Error(), "[REDACTED]") {
				t.Fatalf("error lost its explanation: %v", err)
			}
			if strings.Contains(err.Error(), key) {
				t.Fatalf("error repeats the key: %v", err)
			}
		})
	}
}

func TestDummyProviderKeyLeavesErrorsReadable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "max_tokens is too large", http.StatusBadRequest)
	}))
	defer server.Close()

	_, err := NewAnthropicClientWithBaseURL("x", "m", server.URL, time.Second).
		Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "max_tokens is too large") {
		t.Fatalf("error = %v", err)
	}
}
