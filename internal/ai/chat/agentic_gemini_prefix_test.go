package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedGeminiWireRequest struct {
	SystemInstruction json.RawMessage   `json:"systemInstruction"`
	Tools             json.RawMessage   `json:"tools"`
	Contents          []json.RawMessage `json:"contents"`
}

func TestAgenticLoop_GeminiPrefixStabilityWithKnowledgeAccumulator(t *testing.T) {
	state := models.StateSnapshot{
		VMs: []models.VM{
			{
				ID:     "vm-100",
				VMID:   100,
				Name:   "vm-one",
				Node:   "node1",
				Status: "running",
				Tags:   []string{"database"},
				CPU:    0.5,
				CPUs:   4,
				Memory: models.Memory{
					Usage: 0.42,
					Used:  4 * 1024 * 1024 * 1024,
					Total: 8 * 1024 * 1024 * 1024,
				},
			},
			{
				ID:     "vm-101",
				VMID:   101,
				Name:   "vm-two",
				Node:   "node1",
				Status: "running",
				Tags:   []string{"web"},
				CPU:    0.25,
				CPUs:   2,
				Memory: models.Memory{
					Usage: 0.30,
					Used:  2 * 1024 * 1024 * 1024,
					Total: 8 * 1024 * 1024 * 1024,
				},
			},
		},
	}

	t.Run("patrol detection keeps systemInstruction, tools, and contents prefix byte-identical across Turn 1..3 with active KnowledgeAccumulator", func(t *testing.T) {
		var mu sync.Mutex
		var captured []capturedGeminiWireRequest
		turn := 0

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var wire capturedGeminiWireRequest
			if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
				t.Errorf("decode Gemini request: %v", err)
			}
			mu.Lock()
			captured = append(captured, wire)
			turn++
			curTurn := turn
			mu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			switch curTurn {
			case 1:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"call_1","name":"pulse_query","args":{"action":"get","resource_type":"vm","resource_id":"100"}}}]},"finishReason":"STOP"}]}` + "\n\n"))
			case 2:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"call_2","name":"pulse_query","args":{"action":"get","resource_type":"vm","resource_id":"101"}}}]},"finishReason":"STOP"}]}` + "\n\n"))
			default:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"text":"Patrol complete."}]},"finishReason":"STOP"}]}` + "\n\n"))
			}
		}))
		defer server.Close()

		executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{
			StateProvider: &mockStateProvider{state: state},
		})
		executor.ApplyExecutionProfile(tools.ProfilePatrolDetection)
		creator := &repairTestPatrolFindingCreator{}
		creator.GetActiveFindings("", "")
		executor.SetPatrolFindingCreator(creator)

		geminiClient := providers.NewGeminiClient("test-key", "gemini-4-neon", server.URL, 10*time.Second)
		loop := NewAgenticLoop(geminiClient, executor, "You are Pulse Patrol.")
		loop.SetExecutionProfile(tools.ProfilePatrolDetection)
		loop.SetMaxTurns(5)
		ka := NewKnowledgeAccumulator()
		loop.SetKnowledgeAccumulator(ka)

		toolList := []providers.Tool{
			{
				Name:        "pulse_query",
				Description: "Query infrastructure state",
				InputSchema: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"action":        map[string]interface{}{"type": "string"},
						"resource_type": map[string]interface{}{"type": "string"},
						"resource_id":   map[string]interface{}{"type": "string"},
					},
				},
			},
		}

		_, err := loop.ExecuteWithTools(context.Background(), "patrol-gemini-cache", []Message{
			{Role: "user", Content: "Patrol seed snapshot"},
		}, toolList, func(StreamEvent) {})
		require.NoError(t, err)
		require.Len(t, captured, 3, "expected 3 Gemini turns")
		require.Greater(t, ka.Len(), 0, "KnowledgeAccumulator must extract facts during tool turns")

		for i := 1; i < len(captured); i++ {
			assert.True(t, bytes.Equal(captured[0].SystemInstruction, captured[i].SystemInstruction),
				"turn %d systemInstruction mutated:\nturn 1: %s\nturn %d: %s",
				i+1, string(captured[0].SystemInstruction), i+1, string(captured[i].SystemInstruction))
			assert.True(t, bytes.Equal(captured[0].Tools, captured[i].Tools),
				"turn %d tools mutated:\nturn 1: %s\nturn %d: %s",
				i+1, string(captured[0].Tools), i+1, string(captured[i].Tools))
			assert.NotContains(t, string(captured[i].SystemInstruction), "## Known Facts",
				"non-interactive Patrol systemInstruction must not inject growing Known Facts")
		}

		// Contents must grow as a strict byte-identical prefix across turns 1 -> 2 -> 3.
		require.Len(t, captured[0].Contents, 1)
		require.Len(t, captured[1].Contents, 3)
		require.Len(t, captured[2].Contents, 5)
		assert.Equal(t, string(captured[0].Contents[0]), string(captured[1].Contents[0]))
		for idx := 0; idx < 3; idx++ {
			assert.Equal(t, string(captured[1].Contents[idx]), string(captured[2].Contents[idx]),
				"turn 3 contents[%d] diverged from turn 2 prefix", idx)
		}
	})

	t.Run("patrol investigation keeps systemInstruction and tools byte-identical across Turn 1..3 with KnowledgeAccumulator and evidence counter active", func(t *testing.T) {
		var mu sync.Mutex
		var captured []capturedGeminiWireRequest
		turn := 0

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var wire capturedGeminiWireRequest
			if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
				t.Errorf("decode Gemini request: %v", err)
			}
			mu.Lock()
			captured = append(captured, wire)
			turn++
			curTurn := turn
			mu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			switch curTurn {
			case 1:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"inv_1","name":"pulse_query","args":{"action":"get","resource_type":"vm","resource_id":"100"}}}]},"finishReason":"STOP"}]}` + "\n\n"))
			case 2:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"inv_2","name":"pulse_query","args":{"action":"get","resource_type":"vm","resource_id":"101"}}}]},"finishReason":"STOP"}]}` + "\n\n"))
			default:
				_, _ = w.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"text":"Investigation concluded."}]},"finishReason":"STOP"}]}` + "\n\n"))
			}
		}))
		defer server.Close()

		executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{
			StateProvider: &mockStateProvider{state: state},
		})
		executor.ApplyExecutionProfile(tools.ProfilePatrolInvestigation)

		geminiClient := providers.NewGeminiClient("test-key", "gemini-4-neon", server.URL, 10*time.Second)
		loop := NewAgenticLoop(geminiClient, executor, "You are Pulse Investigator.")
		loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)
		loop.SetMaxEvidenceCalls(5)
		loop.SetMaxTurns(5)
		ka := NewKnowledgeAccumulator()
		loop.SetKnowledgeAccumulator(ka)

		toolList := []providers.Tool{
			{
				Name:        "pulse_query",
				Description: "Query infrastructure state",
				InputSchema: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"action":        map[string]interface{}{"type": "string"},
						"resource_type": map[string]interface{}{"type": "string"},
						"resource_id":   map[string]interface{}{"type": "string"},
					},
				},
			},
		}

		_, err := loop.ExecuteWithTools(context.Background(), "investigation-gemini-cache", []Message{
			{Role: "user", Content: "Investigate finding vm-100"},
		}, toolList, func(StreamEvent) {})
		require.NoError(t, err)
		require.Len(t, captured, 3, "expected 3 Gemini investigation turns")
		require.Greater(t, ka.Len(), 0, "KnowledgeAccumulator must extract facts during investigation turns")

		for i := 1; i < len(captured); i++ {
			assert.True(t, bytes.Equal(captured[0].SystemInstruction, captured[i].SystemInstruction),
				"turn %d systemInstruction mutated:\nturn 1: %s\nturn %d: %s",
				i+1, string(captured[0].SystemInstruction), i+1, string(captured[i].SystemInstruction))
			assert.True(t, bytes.Equal(captured[0].Tools, captured[i].Tools),
				"turn %d tools mutated:\nturn 1: %s\nturn %d: %s",
				i+1, string(captured[0].Tools), i+1, string(captured[i].Tools))
			assert.Contains(t, string(captured[i].SystemInstruction), "Configured evidence-tool call limit for this run: 5.",
				"invariant evidence limit must live inside stable systemInstruction")
			assert.NotContains(t, string(captured[i].SystemInstruction), "Evidence-tool calls remaining",
				"decrementing investigation counter must not mutate systemInstruction while budget remains")
		}

		// Contents must grow as a strict byte-identical prefix with strict user/model alternation
		// (never appending a second consecutive role="user" turn after functionResponse).
		require.Len(t, captured[0].Contents, 1)
		require.Len(t, captured[1].Contents, 3)
		require.Len(t, captured[2].Contents, 5)
		assert.Equal(t, string(captured[0].Contents[0]), string(captured[1].Contents[0]))
		for idx := 0; idx < 3; idx++ {
			assert.Equal(t, string(captured[1].Contents[idx]), string(captured[2].Contents[idx]),
				"turn 3 contents[%d] diverged from turn 2 prefix", idx)
		}
		for turnIdx := 1; turnIdx < len(captured); turnIdx++ {
			lastContent := string(captured[turnIdx].Contents[len(captured[turnIdx].Contents)-1])
			assert.Contains(t, lastContent, `"functionResponse"`, "turn %d must end on the functionResponse turn", turnIdx+1)
		}
	})
}

func TestAgenticLoop_SystemPromptPartsAt(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, time.December, 28, 14, 0, 0, 0, time.UTC)

	t.Run("non-interactive profile puts run-start clock inside stablePrefix and omits Known Facts", func(t *testing.T) {
		loop := NewAgenticLoop(&MockProvider{}, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "BASE")
		loop.SetExecutionProfile(tools.ProfilePatrolDetection)
		ka := NewKnowledgeAccumulator()
		ka.AddFact(FactCategoryResource, "vm:100:status", "running")
		loop.SetKnowledgeAccumulator(ka)

		stable, full := loop.systemPromptPartsAt(fixed)
		assert.Equal(t, stable, full)
		assert.Contains(t, stable, "CURRENT TIME: Mon, 28 Dec 2026 14:00:00 UTC")
		assert.NotContains(t, full, "## Known Facts")
	})

	t.Run("interactive profile keeps clock and Known Facts outside stablePrefix", func(t *testing.T) {
		loop := NewAgenticLoop(&MockProvider{}, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "BASE")
		ka := NewKnowledgeAccumulator()
		ka.AddFact(FactCategoryResource, "vm:100:status", "running")
		loop.SetKnowledgeAccumulator(ka)

		stable, full := loop.systemPromptPartsAt(fixed)
		assert.True(t, strings.HasPrefix(full, stable))
		assert.NotContains(t, stable, "CURRENT TIME:")
		assert.Contains(t, full, "CURRENT TIME: Mon, 28 Dec 2026 14:00:00 UTC")
		assert.Contains(t, full, "## Known Facts")
	})
}
