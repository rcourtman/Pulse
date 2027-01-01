package providers

import "testing"

func TestContextWindowTokens_ExactMatch(t *testing.T) {
	testCases := []struct {
		model string
		want  int
	}{
		{model: "claude-opus-4", want: 200_000},
		{model: "gpt-4", want: 8_192},
		{model: "gemini-1.5-pro", want: 2_097_152},
		{model: "deepseek-v4-flash", want: 1_000_000},
		{model: "deepseek-v4-pro", want: 1_000_000},
		{model: "deepseek-chat", want: 1_000_000},
	}

	for _, tc := range testCases {
		got := ContextWindowTokens(tc.model)
		if got != tc.want {
			t.Fatalf("ContextWindowTokens(%q) = %d, want %d", tc.model, got, tc.want)
		}
	}
}

func TestContextWindowTokens_WithProviderPrefix(t *testing.T) {
	got := ContextWindowTokens("anthropic:claude-sonnet-4-20250514")
	want := 200_000
	if got != want {
		t.Fatalf("ContextWindowTokens(with provider prefix) = %d, want %d", got, want)
	}
}

func TestContextWindowTokens_DateSuffix(t *testing.T) {
	got := ContextWindowTokens("gpt-4o-2024-08-06")
	want := 128_000
	if got != want {
		t.Fatalf("ContextWindowTokens(with date suffix) = %d, want %d", got, want)
	}
}

func TestContextWindowTokens_PrefixMatch(t *testing.T) {
	got := ContextWindowTokens("claude-3-5-sonnet-latest")
	want := 200_000
	if got != want {
		t.Fatalf("ContextWindowTokens(prefix match) = %d, want %d", got, want)
	}
}

func TestContextWindowTokens_CaseInsensitive(t *testing.T) {
	got := ContextWindowTokens("minimax-text-01")
	want := 1_000_000
	if got != want {
		t.Fatalf("ContextWindowTokens(case insensitive) = %d, want %d", got, want)
	}
}

func TestContextWindowTokens_Unknown(t *testing.T) {
	got := ContextWindowTokens("unknown:model-does-not-exist")
	want := DefaultContextWindow
	if got != want {
		t.Fatalf("ContextWindowTokens(unknown model) = %d, want %d", got, want)
	}
}

func TestRequestContextWindowTokens(t *testing.T) {
	for _, tc := range []struct {
		model     string
		requested int
		want      int
	}{
		{"ollama:qwen3:8b", 32_768, 32_768},
		{"ollama:qwen3:8b", 0, DefaultContextWindow},
		{"openai:gpt-4", 32_768, 8_192},
		{"anthropic:claude-sonnet-4", 32_768, 200_000},
	} {
		if got := RequestContextWindowTokens(tc.model, tc.requested); got != tc.want {
			t.Errorf("RequestContextWindowTokens(%q, %d) = %d, want %d", tc.model, tc.requested, got, tc.want)
		}
	}
}

func TestContextWindowTokens_LaterGPT4ModelsAreNotTheOriginal(t *testing.T) {
	for model, want := range map[string]int{
		"openai:gpt-4.1":                 1_047_576,
		"openai:gpt-4.1-mini":            1_047_576,
		"openai:gpt-4.1-nano-2025-04-14": 1_047_576,
		"openai:gpt-4.5-preview":         128_000,
		"openai:gpt-4-0125-preview":      128_000,
		"openai:gpt-4-1106-preview":      128_000,
		// Snapshots of a known model still use its window.
		"openai:gpt-4-0613":             8_192,
		"openai:gpt-4o-mini-2024-07-18": 128_000,
	} {
		if got := ContextWindowTokens(model); got != want {
			t.Errorf("ContextWindowTokens(%q) = %d, want %d", model, got, want)
		}
	}
}
