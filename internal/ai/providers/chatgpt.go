package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chatgptaccount"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// chatGPTBaseURL is OpenAI's public API. It is a variable only so tests can
// stand in for it.
var chatGPTBaseURL = "https://api.openai.com/v1"

const (
	chatGPTToolNamespace = "pulse"
	chatGPTUsageURL      = "https://chatgpt.com/settings/usage"
)

// ErrChatGPTSignInRequired means the ChatGPT sign-in has ended or was never
// finished. Retrying cannot help until the person signs in again.
var ErrChatGPTSignInRequired = errors.New("ChatGPT sign-in has ended. Sign in with ChatGPT again in the Provider & Models settings")

// chatGPTTokens supplies access tokens for the person's own ChatGPT plan.
type chatGPTTokens interface {
	AccessToken(ctx context.Context) (string, error)
	ReplaceAccessToken(ctx context.Context, rejected string) (string, error)
}

// ChatGPTClient runs model turns on the ChatGPT plan of the person who signed
// in. It never falls back to an API key, so it can't cause API charges.
type ChatGPTClient struct {
	tokens            chatGPTTokens
	model             string
	client            *http.Client
	firstChunkTimeout time.Duration
	chunkTimeout      time.Duration
}

// NewChatGPTClient creates a client for the ChatGPT sign-in kept in dataDir.
func NewChatGPTClient(dataDir, model string, timeout time.Duration) (*ChatGPTClient, error) {
	account, err := chatgptaccount.ForDir(dataDir)
	if err != nil {
		return nil, err
	}
	return newChatGPTClient(account, model, timeout), nil
}

func newChatGPTClient(tokens chatGPTTokens, model string, timeout time.Duration) *ChatGPTClient {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return &ChatGPTClient{
		tokens:            tokens,
		model:             model,
		client:            newOpenAIStreamHTTPClient(timeout),
		firstChunkTimeout: timeout,
		chunkTimeout:      boundedOpenAIStreamChunkTimeout(timeout),
	}
}

func (c *ChatGPTClient) Name() string { return config.AIProviderChatGPT }

func (c *ChatGPTClient) SupportsThinking(string) bool { return true }

func (c *ChatGPTClient) TestConnection(ctx context.Context) error {
	_, err := c.ListModels(ctx)
	return err
}

type chatGPTItem struct {
	Type      string `json:"type"`
	Role      string `json:"role,omitempty"`
	Content   string `json:"content,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// Output is a pointer because a tool may return nothing, and OpenAI still
	// expects the field.
	Output *string `json:"output,omitempty"`
}

type chatGPTTool struct {
	Type        string                 `json:"type"`
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
	Tools       []chatGPTTool          `json:"tools,omitempty"`
}

type chatGPTRequest struct {
	Model        string           `json:"model"`
	Instructions string           `json:"instructions,omitempty"`
	Input        []chatGPTItem    `json:"input"`
	Tools        []chatGPTTool    `json:"tools,omitempty"`
	ToolChoice   string           `json:"tool_choice,omitempty"`
	Reasoning    *openAIReasoning `json:"reasoning,omitempty"`
	Store        bool             `json:"store"`
	Stream       bool             `json:"stream"`
}

// buildRequest leaves out temperature and the output limit, which OpenAI does
// not accept on this route.
func (c *ChatGPTClient) buildRequest(req ChatRequest) (chatGPTRequest, error) {
	model := strings.TrimPrefix(strings.TrimSpace(req.Model), config.AIProviderChatGPT+":")
	if model == "" {
		model = c.model
	}
	if model == "" {
		return chatGPTRequest{}, errors.New("ChatGPT model is not selected")
	}
	out := chatGPTRequest{Model: model, Instructions: req.System, Input: []chatGPTItem{}, Stream: true}
	if req.ReasoningEffort != "" {
		out.Reasoning = &openAIReasoning{Effort: req.ReasoningEffort}
	}
	for _, message := range req.Messages {
		if message.ToolResult != nil {
			output := message.ToolResult.Content
			out.Input = append(out.Input, chatGPTItem{
				Type: "function_call_output", CallID: message.ToolResult.ToolUseID, Output: &output,
			})
			continue
		}
		if message.Content != "" {
			role := message.Role
			if role == "system" {
				role = "developer"
			}
			out.Input = append(out.Input, chatGPTItem{Type: "message", Role: role, Content: message.Content})
		}
		for _, call := range message.ToolCalls {
			arguments, err := json.Marshal(call.NormalizeCollections().Input)
			if err != nil {
				return chatGPTRequest{}, fmt.Errorf("encode tool call input for %s: %w", call.Name, err)
			}
			out.Input = append(out.Input, chatGPTItem{
				Type: "function_call", CallID: call.ID, Namespace: chatGPTToolNamespace,
				Name: call.Name, Arguments: string(arguments),
			})
		}
	}
	if req.ToolChoice != nil && req.ToolChoice.Type == ToolChoiceNone {
		return out, nil
	}
	var functions []chatGPTTool
	for _, tool := range req.Tools {
		if tool.Type == "" || tool.Type == "function" {
			functions = append(functions, chatGPTTool{
				Type: "function", Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema,
			})
		}
	}
	if len(functions) > 0 {
		out.Tools = []chatGPTTool{{
			Type: "namespace", Name: chatGPTToolNamespace,
			Description: "Tools that Pulse runs on the monitored infrastructure.", Tools: functions,
		}}
		if req.ToolChoice != nil && req.ToolChoice.Type == ToolChoiceRequired {
			out.ToolChoice = "required"
		}
	}
	return out, nil
}

// Chat collects a streamed turn, because OpenAI only streams on this route.
func (c *ChatGPTClient) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	var content, thinking strings.Builder
	var done DoneEvent
	err := c.ChatStream(ctx, req, func(event StreamEvent) {
		switch data := event.Data.(type) {
		case ContentEvent:
			content.WriteString(data.Text)
		case ThinkingEvent:
			thinking.WriteString(data.Text)
		case DoneEvent:
			done = data
		}
	})
	if err != nil {
		return nil, err
	}
	model := req.Model
	if model == "" {
		model = c.model
	}
	response := ChatResponse{
		Content: content.String(), ReasoningContent: thinking.String(), Model: model,
		StopReason: done.StopReason, ToolCalls: done.ToolCalls,
		InputTokens: done.InputTokens, OutputTokens: done.OutputTokens,
	}.NormalizeCollections()
	return &response, nil
}

type chatGPTEvent struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
	Item  struct {
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
	Response struct {
		Error             *chatGPTError `json:"error"`
		IncompleteDetails struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"response"`
	// An "error" event carries its error either nested or at the top level.
	Error *chatGPTError `json:"error"`
	chatGPTError
}

type chatGPTError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ChatStream runs one turn. Tool calls are only handed over once OpenAI reports
// the whole turn as completed, so a broken stream never leads to an action.
func (c *ChatGPTClient) ChatStream(ctx context.Context, req ChatRequest, callback StreamCallback) error {
	request, err := c.buildRequest(req)
	if err != nil {
		return err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode ChatGPT request: %w", err)
	}
	resp, err := c.send(ctx, http.MethodPost, "/responses", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if callback == nil {
		callback = func(StreamEvent) {}
	}

	toolCalls := []ToolCall{}
	handle := func(event chatGPTEvent) (bool, error) {
		switch event.Type {
		case "response.output_text.delta", "response.refusal.delta":
			callback(StreamEvent{Type: "content", Data: ContentEvent{Text: event.Delta}})
		case "response.reasoning_summary_text.delta":
			callback(StreamEvent{Type: "thinking", Data: ThinkingEvent{Text: event.Delta}})
		case "response.output_item.added":
			if event.Item.Type == "function_call" {
				callback(StreamEvent{Type: "tool_start", Data: ToolStartEvent{
					ID: event.Item.CallID, Name: event.Item.Name,
				}.NormalizeCollections()})
			}
		case "response.output_item.done":
			if event.Item.Type != "function_call" {
				return false, nil
			}
			input := map[string]interface{}{}
			if strings.TrimSpace(event.Item.Arguments) != "" {
				parsed, ok := agentcapabilities.ParseProviderToolInput(event.Item.Arguments)
				if !ok {
					return false, fmt.Errorf("ChatGPT sent unreadable input for tool %q", event.Item.Name)
				}
				input = parsed
			}
			toolCalls = append(toolCalls, ToolCall{ID: event.Item.CallID, Name: event.Item.Name, Input: input})
			callback(StreamEvent{Type: "tool_progress", Data: ToolProgressEvent{
				ID: event.Item.CallID, Name: event.Item.Name, Input: input,
				RawInput: event.Item.Arguments, Phase: "pending",
			}})
		case "response.completed":
			stopReason := "end_turn"
			if len(toolCalls) > 0 {
				stopReason = "tool_use"
			}
			callback(StreamEvent{Type: "done", Data: DoneEvent{
				StopReason: stopReason, ToolCalls: toolCalls,
				InputTokens: event.Response.Usage.InputTokens, OutputTokens: event.Response.Usage.OutputTokens,
			}.NormalizeCollections()})
			return true, nil
		case "response.incomplete":
			return false, fmt.Errorf("ChatGPT stopped before finishing its answer (%s)", event.Response.IncompleteDetails.Reason)
		case "response.failed":
			return false, chatGPTFailure(0, event.Response.Error)
		case "error":
			if event.Error != nil {
				return false, chatGPTFailure(0, event.Error)
			}
			return false, chatGPTFailure(0, &event.chatGPTError)
		}
		return false, nil
	}
	return c.readEvents(ctx, resp.Body, req.StreamIdleTimeout, handle)
}

func (c *ChatGPTClient) readEvents(ctx context.Context, body io.ReadCloser, idle time.Duration, handle func(chatGPTEvent) (bool, error)) error {
	buf := make([]byte, 32*1024)
	var pending []byte
	timeout := c.firstChunkTimeout
	for {
		n, readErr := readOpenAIStreamChunk(ctx, body, buf, timeout)
		timeout = streamChunkTimeoutForRequest(c.chunkTimeout, c.firstChunkTimeout, idle)
		pending = append(pending, buf[:n]...)
		for {
			line, rest, found := bytes.Cut(pending, []byte("\n"))
			if !found {
				break
			}
			pending = rest
			data, isData := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
			if !isData {
				continue
			}
			var event chatGPTEvent
			if json.Unmarshal(data, &event) != nil {
				continue
			}
			if done, err := handle(event); done || err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return errors.New("ChatGPT stream ended before the answer was complete")
		}
		if readErr != nil {
			return fmt.Errorf("read ChatGPT stream: %w", readErr)
		}
	}
}

// ListModels returns the models the signed-in plan offers, in OpenAI's order.
func (c *ChatGPTClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	resp, err := c.send(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readProviderResponseBody(resp)
	if err != nil {
		return nil, fmt.Errorf("read ChatGPT models: %w", err)
	}
	var result struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("read ChatGPT models: %w", err)
	}
	models := []ModelInfo{}
	for _, model := range result.Models {
		if model.Slug == "" || model.Visibility != "list" {
			continue
		}
		name := model.DisplayName
		if name == "" {
			name = model.Slug
		}
		// OpenAI lists its preferred model first and gives no dates, so the
		// first one is the one Pulse recommends.
		models = append(models, ModelInfo{ID: model.Slug, Name: name, Notable: len(models) == 0})
	}
	return models, nil
}

// send makes an authorized request and returns only successful responses. It
// replaces a rejected token once and retries when OpenAI is briefly unavailable.
func (c *ChatGPTClient) send(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	token, err := c.tokens.AccessToken(ctx)
	if err != nil {
		return nil, chatGPTTokenError(err)
	}
	replaced := false
	for retries := 0; ; {
		req, err := http.NewRequestWithContext(ctx, method, chatGPTBaseURL+path, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("prepare ChatGPT request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if method == http.MethodPost {
			req.Header.Set("Accept", "text/event-stream")
		}
		resp, err := c.client.Do(req)
		retry := err != nil && isRetryableOpenAIStreamStartupError(err)
		if err != nil {
			err = fmt.Errorf("ChatGPT request failed: %w", err)
		} else if resp.StatusCode == http.StatusOK {
			return resp, nil
		} else {
			retry = isRetryableOpenAIStreamStatus(resp.StatusCode)
			reply, readErr := readProviderResponseBody(resp)
			resp.Body.Close()
			if readErr != nil {
				return nil, fmt.Errorf("read ChatGPT response: %w", readErr)
			}
			if resp.StatusCode == http.StatusUnauthorized && !replaced {
				replaced = true
				if token, err = c.tokens.ReplaceAccessToken(ctx, token); err != nil {
					return nil, chatGPTTokenError(err)
				}
				continue
			}
			err = chatGPTFailure(resp.StatusCode, decodeChatGPTError(reply))
		}
		if !retry || retries >= openaiStreamMaxRetries {
			return nil, err
		}
		timer := time.NewTimer(openaiStreamInitialBackoff << retries)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		retries++
	}
}

func chatGPTTokenError(err error) error {
	if errors.Is(err, chatgptaccount.ErrSignInRequired) {
		return ErrChatGPTSignInRequired
	}
	return err
}

// decodeChatGPTError reads {"error":{"code","message"}} and {"detail":"..."}.
func decodeChatGPTError(body []byte) *chatGPTError {
	var reply struct {
		Error  *chatGPTError `json:"error"`
		Detail string        `json:"detail"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return nil
	}
	if reply.Error != nil {
		return reply.Error
	}
	return &chatGPTError{Message: reply.Detail}
}

// chatGPTFailure explains a refusal. The wording keeps the terms that Patrol
// and Assistant use to tell limits, access and outages apart.
func chatGPTFailure(status int, failure *chatGPTError) error {
	if failure == nil {
		failure = &chatGPTError{}
	}
	switch code := failure.Code; {
	case strings.HasSuffix(code, "_usage_limit_exceeded"):
		return fmt.Errorf("ChatGPT plan rate limit reached (429). Wait for it to reset, or see %s", chatGPTUsageURL)
	case strings.HasSuffix(code, "_user_not_eligible"):
		return errors.New("this ChatGPT account can't share its plan with other apps (403)")
	case strings.HasSuffix(code, "_invalid_user"), status == http.StatusUnauthorized:
		return ErrChatGPTSignInRequired
	case strings.HasSuffix(code, "_usage_unavailable"), strings.HasSuffix(code, "_user_unavailable"):
		return errors.New("ChatGPT plan usage is unavailable right now (API error (503))")
	}
	message := failure.Message
	if message == "" {
		message = "no details given"
	}
	if len(message) > 500 {
		message = strings.ToValidUTF8(message[:500], "")
	}
	if failure.Code != "" {
		message += " [" + failure.Code + "]"
	}
	if status == 0 {
		return fmt.Errorf("ChatGPT could not finish the answer: %s", message)
	}
	return fmt.Errorf("API error (%d): %s", status, message)
}
