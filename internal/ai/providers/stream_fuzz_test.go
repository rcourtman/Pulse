package providers

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

type fixedReply struct{ body []byte }

func (r fixedReply) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(bytes.NewReader(r.body)), Request: req}, nil
}

// A damaged or hostile reply may fail the turn, but must neither panic nor hang.
func FuzzChatStreamReplies(f *testing.F) {
	for _, body := range []string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"a\",\"name\":\"b\"}}\n\ndata: {\"type\":\"content_block_delta\",\"index\":9,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\"}}\n\ndata: {\"type\":\"content_block_stop\",\"index\":-1}\n\ndata: {\"type\":\"message_stop\"}\n\n",
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"x\",\"reasoning_content\":\"y\",\"tool_calls\":[{\"index\":5,\"id\":\"a\",\"function\":{\"name\":\"b\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"stop\"}],\"usage\":{}}\n\ndata: [DONE]\n\n",
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"x\"},{\"functionCall\":{\"name\":\"f\",\"args\":{}}},{\"text\":\"t\",\"thought\":true}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{}}\n\n",
		"{\"message\":{\"content\":\"x\",\"tool_calls\":[{\"function\":{\"name\":\"f\",\"arguments\":{}}}]},\"done\":true,\"done_reason\":\"stop\"}\n",
		"data: {\"choices\":[null]}\n\ndata: null\n\ndata:\n\n: ping\n\n{}\nnull\n",
	} {
		f.Add([]byte(body))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		client := &http.Client{Transport: fixedReply{body}}
		anthropic := NewAnthropicClient("key", "claude-sonnet-4", time.Minute)
		anthropic.client = client
		openai := NewOpenAIClient("key", "gpt-4o", "", time.Minute)
		openai.client = client
		gemini := NewGeminiClient("key", "gemini-2.5-flash", "", time.Minute)
		gemini.client = client
		ollama, err := NewOllamaClient("llama3", "http://127.0.0.1:11434", "", "", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		ollama.streamClient = client
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, provider := range []StreamingProvider{anthropic, openai, gemini, ollama} {
			_ = provider.ChatStream(ctx, ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, func(StreamEvent) {})
		}
		if ctx.Err() != nil {
			t.Fatal("reply did not end the stream")
		}
	})
}
