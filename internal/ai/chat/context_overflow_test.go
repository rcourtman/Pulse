package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/stretchr/testify/require"
)

func TestAgenticLoopKeepsToolsForLargeWindowGPT41(t *testing.T) {
	provider := &stubStreamingProvider{}
	loop := NewAgenticLoop(provider, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "system")
	loop.SetProviderInfo("openai", "gpt-4.1-mini")

	// About 10K tokens: more than the original GPT-4 holds, far less than GPT-4.1.
	offered := []providers.Tool{{Name: "pulse_query", Description: strings.Repeat("word ", 8_000)}}
	_, err := loop.ExecuteWithTools(context.Background(), "gpt41", []Message{{Role: "user", Content: "Is anything wrong?"}}, offered, func(StreamEvent) {})
	require.NoError(t, err)
	require.Len(t, provider.lastRequest.Tools, 1, "the model must be offered the tools")
}
