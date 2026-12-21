package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestExecutePatrolStream_BoundsSessionMessagesAcrossRepeatedFailures(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	service := &Service{
		started:  true,
		sessions: store,
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		cfg:      &config.AIConfig{PatrolModel: "mock:model"},
	}
	service.providerFactory = func(modelStr string) (providers.StreamingProvider, error) {
		return &mockStreamingProvider{
			chatStreamFunc: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				return errors.New("401 unauthorized: invalid api key")
			},
		}, nil
	}

	const totalRuns = 230
	for i := 0; i < totalRuns; i++ {
		_, runErr := service.ExecutePatrolStream(context.Background(), PatrolRequest{
			SessionID: "patrol-main",
			Prompt:    fmt.Sprintf("patrol run %d", i),
			MaxTurns:  1,
		}, func(StreamEvent) {})
		if runErr == nil {
			t.Fatalf("run %d: expected provider error", i)
		}
	}

	msgs, err := store.GetMessages("patrol-main")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(msgs) != 200 {
		t.Fatalf("expected patrol-main capped at 200 messages after %d failed runs, got %d", totalRuns, len(msgs))
	}
	if wantLast := fmt.Sprintf("patrol run %d", totalRuns-1); msgs[len(msgs)-1].Content != wantLast {
		t.Fatalf("last retained message = %q, want %q", msgs[len(msgs)-1].Content, wantLast)
	}
}

func TestSessionStore_AppendMessagesAndTrim(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	if _, err := store.EnsureSession("batch-test"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}

	batch := []Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "second"},
		{Role: "user", Content: "third"},
		{Role: "assistant", Content: "fourth"},
	}
	if err := store.AppendMessagesAndTrim("batch-test", batch, 2); err != nil {
		t.Fatalf("AppendMessagesAndTrim: %v", err)
	}
	msgs, err := store.GetMessages("batch-test")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[0].Content != "third" || msgs[1].Content != "fourth" {
		t.Fatalf("unexpected retained messages: %+v", msgs)
	}
}
