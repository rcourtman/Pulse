package modelboundary

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type gapResources []unifiedresources.Resource

func (g gapResources) GetAll() []unifiedresources.Resource { return g }
func (g gapResources) GetByType(unifiedresources.ResourceType) []unifiedresources.Resource {
	return nil
}

var gapVault = gapResources{{
	ID: "agent/vault", Type: unifiedresources.ResourceTypeAgent, Name: "vault-host", Tags: []string{"secret"},
	Identity: unifiedresources.ResourceIdentity{Hostnames: []string{"vault-host.lan"}, IPAddresses: []string{"192.0.2.9"}},
}}

// Every text a request can carry, each holding a password and a host the
// operator marked as never leaving the network.
func gapRequest() providers.ChatRequest {
	leak := func(where string) string {
		return where + " on vault-host.lan (192.0.2.9)\nDB_PASSWORD=hunter2-" + where
	}
	return providers.ChatRequest{
		System: leak("system"),
		Messages: []providers.Message{
			{Role: "user", Content: leak("prompt")},
			{Role: "assistant", ReasoningContent: leak("reasoning"), ToolCalls: []providers.ToolCall{{
				ID: "call-1", Name: "pulse_read",
				Input: map[string]interface{}{
					"text":   leak("argument"),
					"list":   []string{leak("list")},
					"nested": []interface{}{map[string]interface{}{"labels": map[string]string{"note": leak("label")}}},
				},
			}}},
			{Role: "user", ToolResult: &providers.ToolResult{ToolUseID: "call-1", Content: leak("result")}},
		},
		Tools: []providers.Tool{{
			Name: "pulse_read", Description: leak("tool"),
			InputSchema: map[string]interface{}{"properties": map[string]interface{}{
				"host": map[string]interface{}{"type": "string", "description": leak("schema")},
			}},
		}},
	}
}

func gapJSON(t *testing.T, req providers.ChatRequest) string {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Guards against a password or a local-only machine reaching any cloud
// provider, whichever part of the conversation it is in.
func TestEveryCloudProviderRequestIsStripped(t *testing.T) {
	for _, model := range []string{
		config.AIProviderAnthropic + ":m", config.AIProviderOpenAI + ":m", config.AIProviderOpenRouter + ":m",
		config.AIProviderDeepSeek + ":m", config.AIProviderGemini + ":m", config.AIProviderZai + ":m",
		config.AIProviderGroq + ":m", config.AIProviderMistral + ":m", config.AIProviderCerebras + ":m",
		config.AIProviderTogether + ":m", config.AIProviderFireworks + ":m", config.AIProviderChatGPT + ":m",
		"claude-sonnet", "gpt-4o", " gemini-pro ",
	} {
		t.Run(model, func(t *testing.T) {
			sanitize := RequestSanitizerForModel(model, nil, gapVault)
			if sanitize == nil {
				t.Fatal("requests to this cloud model are not sanitized")
			}
			sent := gapJSON(t, sanitize(gapRequest()))
			for _, secret := range []string{"hunter2", "vault-host", "192.0.2.9"} {
				if i := strings.Index(sent, secret); i >= 0 {
					t.Errorf("%q was sent: ...%s", secret, sent[max(0, i-60):i+len(secret)])
				}
			}
		})
	}
}

// Guards against the saved conversation being overwritten with redaction
// markers: only the copy that is sent may change.
func TestStrippingARequestLeavesTheConversationUntouched(t *testing.T) {
	req := gapRequest()
	RequestSanitizerForModel("openai:gpt-4o", nil, gapVault)(req)
	if got, want := gapJSON(t, req), gapJSON(t, gapRequest()); got != want {
		t.Fatalf("conversation changed:\n got %s\nwant %s", got, want)
	}
}
