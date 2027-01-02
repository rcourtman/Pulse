package providers

import (
	"encoding/json"
	"strings"
	"testing"
)

// Anthropic refuses a tool_use block without input, also for a tool that was
// called with no arguments.
func TestAnthropicToolUseAlwaysCarriesInput(t *testing.T) {
	t.Parallel()
	for name, input := range map[string]map[string]interface{}{"nil": nil, "empty": {}} {
		messages, err := convertMessagesToAnthropic([]Message{
			{Role: "user", Content: "check"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "a", Name: "pulse_query", Input: input}}},
			{Role: "user", ToolResult: &ToolResult{ToolUseID: "a", Content: "ok"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(messages)
		if !strings.Contains(string(got), `"name":"pulse_query","input":{}`) || strings.Count(string(got), `"input"`) != 1 {
			t.Fatalf("%s: %s", name, got)
		}
	}
}
