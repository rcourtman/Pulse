package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chatgptaccount"
)

type fakeChatGPTTokens struct {
	token    string
	replaced int
	err      error
}

func (f *fakeChatGPTTokens) AccessToken(context.Context) (string, error) { return f.token, f.err }

func (f *fakeChatGPTTokens) ReplaceAccessToken(context.Context, string) (string, error) {
	f.replaced++
	f.token = "new"
	return f.token, f.err
}

func chatGPTTestClient(t *testing.T, tokens *fakeChatGPTTokens, handler http.HandlerFunc) *ChatGPTClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	original := chatGPTBaseURL
	chatGPTBaseURL = server.URL
	t.Cleanup(func() { chatGPTBaseURL = original })
	return newChatGPTClient(tokens, "gpt-test", 5*time.Second)
}

func sendEvents(w io.Writer, events ...string) {
	for _, event := range events {
		fmt.Fprintf(w, "event: x\ndata: %s\n\n", event)
	}
}

func TestChatGPTTurnWithTools(t *testing.T) {
	var sent map[string]any
	client := chatGPTTestClient(t, &fakeChatGPTTokens{token: "tok"}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("request %s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		sendEvents(w,
			`{"type":"response.created","response":{}}`,
			`{"type":"response.output_text.delta","delta":"Look"}`,
			`{"type":"response.output_text.delta","delta":"ing."}`,
			`{"type":"response.output_item.added","item":{"type":"function_call","call_id":"c2","name":"pulse_read","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","delta":"{\"id\""}`,
			`{"type":"response.output_item.done","item":{"type":"function_call","call_id":"c2","name":"pulse_read","arguments":"{\"id\":\"vm:1\"}"}}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":12,"output_tokens":3}}}`)
	})
	response, err := client.Chat(context.Background(), ChatRequest{
		Model: "chatgpt:gpt-other", System: "Be brief", MaxTokens: 100, Temperature: 0.2,
		ReasoningEffort: ReasoningEffortLow,
		Messages: []Message{
			{Role: "user", Content: "Check it"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "pulse_query"}}},
			{Role: "user", ToolResult: &ToolResult{ToolUseID: "c1", Content: ""}},
		},
		Tools: []Tool{{Name: "pulse_read", InputSchema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "Looking." || response.StopReason != "tool_use" || response.InputTokens != 12 ||
		len(response.ToolCalls) != 1 || response.ToolCalls[0].ID != "c2" || response.ToolCalls[0].Input["id"] != "vm:1" {
		t.Fatalf("response = %+v", response)
	}

	got, _ := json.Marshal(sent)
	want := `{"input":[{"content":"Check it","role":"user","type":"message"},` +
		`{"arguments":"{}","call_id":"c1","name":"pulse_query","namespace":"pulse","type":"function_call"},` +
		`{"call_id":"c1","output":"","type":"function_call_output"}],` +
		`"instructions":"Be brief","model":"gpt-other","reasoning":{"effort":"low"},"store":false,"stream":true,` +
		`"tools":[{"description":"Tools that Pulse runs on the monitored infrastructure.","name":"pulse","tools":` +
		`[{"name":"pulse_read","parameters":{"type":"object"},"type":"function"}],"type":"namespace"}]}`
	if string(got) != want {
		t.Fatalf("sent\n%s\nwant\n%s", got, want)
	}
}

func TestChatGPTUnfinishedAnswersAreErrors(t *testing.T) {
	call := `{"type":"response.output_item.done","item":{"type":"function_call","call_id":"c","name":"pulse_control","arguments":"{}"}}`
	for name, tc := range map[string]struct {
		events []string
		want   string
	}{
		"cut off":     {[]string{call}, "before the answer was complete"},
		"incomplete":  {[]string{call, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`}, "content_filter"},
		"plan limit":  {[]string{`{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}}`}, "429"},
		"error event": {[]string{`{"type":"error","code":"oops","message":"It broke"}`}, "It broke [oops]"},
		"bad input":   {[]string{strings.Replace(call, `"{}"`, `"{"`, 1)}, "unreadable input"},
	} {
		t.Run(name, func(t *testing.T) {
			client := chatGPTTestClient(t, &fakeChatGPTTokens{token: "tok"}, func(w http.ResponseWriter, _ *http.Request) {
				sendEvents(w, tc.events...)
			})
			response, err := client.Chat(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
			if err == nil || !strings.Contains(err.Error(), tc.want) || response != nil {
				t.Fatalf("Chat = %+v, %v", response, err)
			}
		})
	}
}

func TestChatGPTReplacesARejectedTokenOnce(t *testing.T) {
	tokens := &fakeChatGPTTokens{token: "old"}
	accept := "Bearer new"
	client := chatGPTTestClient(t, tokens, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != accept {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"models":[{"slug":"hidden","visibility":"hide"},{"slug":"gpt-b","display_name":"GPT B","visibility":"list"},{"slug":"gpt-a","visibility":"list"}]}`)
	})
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gpt-b" || !models[0].Notable || models[1].Name != "gpt-a" || models[1].Notable {
		t.Fatalf("models = %+v", models)
	}
	accept = "nothing"
	if _, err := client.ListModels(context.Background()); !errors.Is(err, ErrChatGPTSignInRequired) {
		t.Fatalf("rejected twice = %v", err)
	}
	if tokens.replaced != 2 {
		t.Fatalf("replaced %d times", tokens.replaced)
	}
}

func TestChatGPTRefusalsNameTheCause(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{403, `{"error":{"code":"subscription_sharing_user_not_eligible"}}`, "can't share its plan"},
		{429, `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`, "rate limit"},
		{400, `{"detail":"Unsupported thing"}`, "API error (400): Unsupported thing"},
	} {
		calls := 0
		client := chatGPTTestClient(t, &fakeChatGPTTokens{token: "tok"}, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		})
		if err := client.TestConnection(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) || calls != 1 {
			t.Errorf("%d gave %v after %d calls", tc.status, err, calls)
		}
	}
	client := newChatGPTClient(&fakeChatGPTTokens{err: chatgptaccount.ErrSignInRequired}, "m", time.Second)
	if err := client.TestConnection(context.Background()); !errors.Is(err, ErrChatGPTSignInRequired) {
		t.Errorf("signed out = %v", err)
	}
}
