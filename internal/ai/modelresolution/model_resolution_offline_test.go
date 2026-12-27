package modelresolution

import (
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestResolveConfiguredChatModelOffline_UsesExplicitChatModel(t *testing.T) {
	t.Parallel()

	cfg := &config.AIConfig{
		OpenRouterAPIKey: "sk-or-test",
		ChatModel:        "openrouter:qwen/qwen3.7-plus",
	}

	got, err := ResolveConfiguredChatModelOffline(cfg)
	if err != nil {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = %v", err)
	}
	if want := "openrouter:qwen/qwen3.7-plus"; got != want {
		t.Fatalf("ResolveConfiguredChatModelOffline() = %q, want %q", got, want)
	}
}

func TestResolveConfiguredChatModelOffline_UsesStableProviderDefault(t *testing.T) {
	t.Parallel()

	cfg := &config.AIConfig{
		OpenRouterAPIKey: "sk-or-test",
	}

	got, err := ResolveConfiguredChatModelOffline(cfg)
	if err != nil {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = %v", err)
	}
	if want := config.DefaultModelForProvider(config.AIProviderOpenRouter); got != want {
		t.Fatalf("ResolveConfiguredChatModelOffline() = %q, want %q", got, want)
	}
}

func TestResolveConfiguredChatModelOffline_RejectsSpecializedExplicitChatModel(t *testing.T) {
	t.Parallel()

	cfg := &config.AIConfig{
		OpenAIAPIKey: "sk-test",
		ChatModel:    "openai:gpt-realtime-2",
	}

	got, err := ResolveConfiguredChatModelOffline(cfg)
	if err == nil {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = nil, got model %q", got)
	}
	if !strings.Contains(err.Error(), "selected chat model route") || !strings.Contains(err.Error(), "gpt-realtime-2") {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = %q, want selected chat model route error", err)
	}
}

func TestResolveConfiguredChatModelOffline_RejectsExplicitUnconfiguredRoute(t *testing.T) {
	t.Parallel()

	cfg := &config.AIConfig{
		OpenRouterAPIKey: "sk-or-test",
		ChatModel:        "deepseek:deepseek-v4-pro",
	}

	got, err := ResolveConfiguredChatModelOffline(cfg)
	if err == nil {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = nil, got model %q", got)
	}
	if !strings.Contains(err.Error(), "deepseek provider is not configured") {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = %q, want DeepSeek provider configuration error", err)
	}
}

func TestResolveConfiguredChatModelOffline_RejectsDetectedUnconfiguredRoute(t *testing.T) {
	t.Parallel()

	cfg := &config.AIConfig{
		OllamaBaseURL: "http://localhost:11434",
		ChatModel:     "gpt-4",
	}

	got, err := ResolveConfiguredChatModelOffline(cfg)
	if err == nil {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = nil, got model %q", got)
	}
	if !strings.Contains(err.Error(), "openai provider is not configured") {
		t.Fatalf("ResolveConfiguredChatModelOffline() error = %q, want OpenAI provider configuration error", err)
	}
}
