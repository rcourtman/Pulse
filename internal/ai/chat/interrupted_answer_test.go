package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

// What the user already read stays in the chat when they press Stop or the
// connection drops.
func TestInterruptedAnswerKeepsTheTextAlreadyShown(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(cancel context.CancelFunc) error
	}{
		{"stopped by the user", func(cancel context.CancelFunc) error { cancel(); return context.Canceled }},
		{"stream dropped", func(context.CancelFunc) error { return errors.New("connection reset by peer") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := NewSessionStore(t.TempDir())
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			provider := &stubServiceProvider{streamFn: func(_ context.Context, _ providers.ChatRequest, callback providers.StreamCallback) error {
				callback(providers.StreamEvent{Type: "content", Data: providers.ContentEvent{Text: "The first disk is healthy."}})
				return tc.fail(cancel)
			}}
			executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
			svc := &Service{
				cfg: &config.AIConfig{ChatModel: "openai:gpt-4"}, sessions: store, executor: executor,
				agenticLoop: NewAgenticLoop(provider, executor, "system"), provider: provider, started: true,
			}
			require.Error(t, svc.ExecuteStream(ctx, ExecuteRequest{SessionID: "s1", Prompt: "Check the disks"}, func(StreamEvent) {}))

			messages, err := store.GetMessages("s1")
			require.NoError(t, err)
			require.Len(t, messages, 2)
			require.Equal(t, "assistant", messages[1].Role)
			require.Equal(t, "The first disk is healthy.", messages[1].Content)
			require.Empty(t, messages[1].ToolCalls)
		})
	}
}
