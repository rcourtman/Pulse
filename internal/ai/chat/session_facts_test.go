package chat

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

// newVMLookupService returns a service whose model looks up the VM named by
// nextVMID once per chat message and then answers. systems receives the system
// prompt of every request.
func newVMLookupService(t *testing.T, vmCount int, nextVMID *int, systems *[]string) (*Service, *SessionStore) {
	t.Helper()
	store, err := NewSessionStore(t.TempDir())
	require.NoError(t, err)

	state := models.StateSnapshot{}
	for i := 0; i < vmCount; i++ {
		state.VMs = append(state.VMs, models.VM{
			ID: fmt.Sprintf("vm-%d", 100+i), VMID: 100 + i, Name: fmt.Sprintf("guest-%d", i),
			Node: "node1", Status: "running", CPUs: 2,
		})
	}
	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{StateProvider: &mockStateProvider{state: state}})

	provider := &stubServiceProvider{streamFn: func(_ context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
		*systems = append(*systems, req.System)
		if req.Messages[len(req.Messages)-1].ToolResult != nil {
			callback(providers.StreamEvent{Type: "content", Data: providers.ContentEvent{Text: "It is running."}})
			callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
			return nil
		}
		callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{ToolCalls: []providers.ToolCall{{
			ID:   fmt.Sprintf("call_%d", len(*systems)),
			Name: "pulse_query",
			Input: map[string]interface{}{
				"action": "get", "resource_type": "vm", "resource_id": fmt.Sprintf("%d", *nextVMID),
			},
		}}}})
		return nil
	}}

	return &Service{
		cfg:         &config.AIConfig{ChatModel: "openai:gpt-4o"},
		sessions:    store,
		executor:    executor,
		agenticLoop: NewAgenticLoop(provider, executor, "system"),
		provider:    provider,
		started:     true,
	}, store
}

func TestExecuteStreamLabelsOldReadingsAsOutOfDate(t *testing.T) {
	vmID := 100
	var systems []string
	svc, store := newVMLookupService(t, 1, &vmID, &systems)
	ask := func() {
		require.NoError(t, svc.ExecuteStream(context.Background(), ExecuteRequest{SessionID: "s1", Prompt: "check the guest status"}, func(StreamEvent) {}))
	}

	ask()
	require.Len(t, systems, 2)
	require.Contains(t, systems[1], "do NOT re-query", "a reading from this message is current")

	// The user comes back two hours later.
	ka := store.GetKnowledgeAccumulator("s1")
	ka.mu.Lock()
	require.NotEmpty(t, ka.facts)
	for _, fact := range ka.facts {
		fact.ObservedAt = time.Now().Add(-2 * time.Hour)
	}
	ka.mu.Unlock()

	ask()
	require.Len(t, systems, 4)
	require.Contains(t, systems[2], "vm:node1:100:status")
	require.NotContains(t, systems[2], "do NOT re-query", "a two-hour-old reading must not be presented as current")
	require.Contains(t, systems[2], "2h0m ago")
	require.Contains(t, systems[3], "do NOT re-query", "the repeated lookup is current again")
	require.NotContains(t, systems[3], "ago)")
}

func TestExecuteStreamBoundsFactsAcrossShortMessages(t *testing.T) {
	vmID := 0
	var systems []string
	svc, store := newVMLookupService(t, 40, &vmID, &systems)

	for i := 0; i < 40; i++ {
		vmID = 100 + i
		require.NoError(t, svc.ExecuteStream(context.Background(), ExecuteRequest{SessionID: "s1", Prompt: "check the guest status"}, func(StreamEvent) {}))
	}

	ka := store.GetKnowledgeAccumulator("s1")
	require.LessOrEqual(t, ka.Len(), defaultMaxEntries)
	require.LessOrEqual(t, ka.TotalChars(), defaultMaxChars)
	_, found := ka.Lookup("vm:node1:139:status")
	require.True(t, found, "the newest reading is kept")
}
