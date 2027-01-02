package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

var ollamaToolCallSeq atomic.Uint64

func nextOllamaToolCallID(name string) string {
	return fmt.Sprintf("ollama_%s_%d", name, ollamaToolCallSeq.Add(1))
}

const defaultOllamaBaseURL = "http://localhost:11434"

var ollamaOutboundHTTPOptions = securityutil.RestrictedOutboundHTTPOptions{
	AllowedSchemes:  []string{"http", "https"},
	AllowPrivateIPs: true,
	AllowLoopback:   true,
}

// OllamaClient implements the Provider interface for Ollama's local API
type OllamaClient struct {
	model                   string
	baseURL                 string
	username                string
	password                string
	keepAlive               string
	client                  *http.Client // For non-streaming requests (has overall timeout)
	streamClient            *http.Client // For streaming requests (no overall timeout — relies on context and chunk timeouts)
	streamFirstChunkTimeout time.Duration
	streamChunkTimeout      time.Duration
}

// NewOllamaClient creates a new Ollama API client
// timeout is optional - pass 0 to use the default 5 minute timeout
func NewOllamaClient(model, baseURL, username, password string, timeout time.Duration) (*OllamaClient, error) {
	return NewOllamaClientWithKeepAlive(model, baseURL, username, password, config.DefaultOllamaKeepAlive, timeout)
}

// NewOllamaClientWithKeepAlive creates a new Ollama API client with an
// explicit keep_alive request value. Pass an empty keepAlive string to omit
// keep_alive from requests and let the Ollama server default apply.
func NewOllamaClientWithKeepAlive(model, baseURL, username, password, keepAlive string, timeout time.Duration) (*OllamaClient, error) {
	normalizedBaseURL, err := normalizeOllamaBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	normalizedKeepAlive, err := config.NormalizeOllamaKeepAlive(keepAlive)
	if err != nil {
		return nil, fmt.Errorf("normalize Ollama keep_alive: %w", err)
	}
	if timeout <= 0 {
		timeout = 300 * time.Second // Default 5 minutes
	}
	return &OllamaClient{
		model:                   model,
		baseURL:                 normalizedBaseURL,
		username:                username,
		password:                password,
		keepAlive:               normalizedKeepAlive,
		client:                  newOllamaHTTPClient(timeout, false),
		streamClient:            newOllamaHTTPClient(timeout, true),
		streamFirstChunkTimeout: timeout,
		streamChunkTimeout:      boundedOpenAIStreamChunkTimeout(timeout),
	}, nil
}

func normalizeOllamaBaseURL(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		raw = defaultOllamaBaseURL
	}

	baseURL, err := securityutil.NormalizeHTTPBaseURL(raw, "")
	if err != nil {
		return "", fmt.Errorf("normalize Ollama base URL: %w", err)
	}

	baseURL.Path = strings.TrimSuffix(baseURL.Path, "/")
	baseURL.Path = strings.TrimSuffix(baseURL.Path, "/api")
	baseURL.Path = strings.TrimSuffix(baseURL.Path, "/")
	baseURL.RawPath = ""

	return baseURL.String(), nil
}

func newOllamaHTTPClient(timeout time.Duration, streaming bool) *http.Client {
	clientTimeout := timeout
	options := ollamaOutboundHTTPOptions
	if streaming {
		clientTimeout = 0
		options.ResponseHeaderTimeout = timeout
	}

	return maskKeysInErrors(securityutil.NewRestrictedOutboundHTTPClient(clientTimeout, options))
}

func (c *OllamaClient) applyAuth(req *http.Request) {
	if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
}

// Name returns the provider name
func (c *OllamaClient) Name() string {
	return "ollama"
}

// ollamaRequest is the request body for the Ollama API
type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	// Think is separate from sampling options in Ollama's native API. Leave it
	// absent when callers do not express a reasoning-effort preference so the
	// selected model keeps its own default behavior.
	Think   any            `json:"think,omitempty"`
	Options *ollamaOptions `json:"options,omitempty"`
	Tools   []ollamaTool   `json:"tools,omitempty"` // Tool definitions for function calling
	// KeepAlive controls how long Ollama keeps the model loaded after the
	// request completes. Ollama's default is 5 minutes; without this field
	// every Pulse Chat call refreshes that 5-minute window, so a single
	// call from Patrol or alert analysis can keep the model warm in RAM
	// indefinitely if any other Ollama traffic happens within 5 minutes
	// (#1425). Pulse passes a short value so the model unloads shortly
	// after a Patrol burst or one-shot analysis ends. Accepts duration
	// strings like "30s", "5m", or "0" for immediate unload.
	KeepAlive any `json:"keep_alive,omitempty"`
}

// ollamaThinkingForRequest translates Pulse's provider-neutral reasoning hint
// into Ollama's native think control. For hybrid-thinking models, none and low
// effort are the explicit fast/non-thinking path; medium and high retain
// thinking. GPT-OSS is the exception documented by Ollama: it accepts named
// effort levels and does not support disabling thinking entirely, so none maps
// to low there.
func ollamaThinkingForRequest(model string, effort ReasoningEffort) any {
	if !effort.Valid() || effort == "" {
		return nil
	}
	if strings.Contains(strings.ToLower(model), "gpt-oss") {
		if effort == ReasoningEffortNone {
			return string(ReasoningEffortLow)
		}
		return string(effort)
	}
	if effort == ReasoningEffortNone || effort == ReasoningEffortLow {
		return false
	}
	return true
}

func ollamaKeepAliveRequestValue(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if seconds, err := strconv.ParseFloat(value, 64); err == nil {
		return seconds
	}
	return value
}

type ollamaMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	Thinking  string           `json:"thinking,omitempty"`   // Prior-turn reasoning for assistant messages
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"` // For assistant messages with tool calls
	ToolName  string           `json:"tool_name,omitempty"`  // Tool name for role "tool" results
}

type ollamaToolCall struct {
	ID       string             `json:"id,omitempty"` // Ollama provides an ID for tool calls
	Function ollamaFunctionCall `json:"function"`
}

type ollamaFunctionCall struct {
	Index     int                    `json:"index,omitempty"` // Index in the tool call array
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// ollamaTool represents a tool definition for Ollama
type ollamaTool struct {
	Type     string             `json:"type"` // "function"
	Function ollamaToolFunction `json:"function"`
}

type ollamaToolFunction struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

type ollamaOptions struct {
	// NumCtx is the runtime context window for this request. Without it
	// Ollama serves the model at its server default (typically 4096 tokens)
	// even when the model's trained window is far larger, silently dropping
	// the oldest prompt tokens (#1624).
	NumCtx     int `json:"num_ctx,omitempty"`
	NumPredict int `json:"num_predict,omitempty"`
	// Temperature is a pointer so an explicit 0 survives serialization;
	// omitempty on a plain float64 would drop it and Ollama would fall back
	// to its 0.8 default (#1624).
	Temperature *float64 `json:"temperature,omitempty"`
}

// ollamaOptionsForRequest maps provider-neutral sampling and context controls
// onto Ollama's options payload. Returns nil when the request pins nothing so
// the server defaults apply unchanged.
func ollamaOptionsForRequest(req ChatRequest) *ollamaOptions {
	sendTemperature := req.TemperatureSet || req.Temperature > 0
	if req.MaxTokens <= 0 && !sendTemperature && req.MinContextTokens <= 0 {
		return nil
	}
	options := &ollamaOptions{}
	if req.MaxTokens > 0 {
		options.NumPredict = req.MaxTokens
	}
	if sendTemperature {
		temperature := req.Temperature
		options.Temperature = &temperature
	}
	if req.MinContextTokens > 0 {
		options.NumCtx = req.MinContextTokens
	}
	return options
}

// ollamaResponse is a non-streaming response or single NDJSON stream chunk from Ollama.
type ollamaResponse struct {
	// Error is how Ollama reports a failure after the 200 status was sent, for
	// example when the model runner is killed for lack of memory.
	Error           string            `json:"error,omitempty"`
	Model           string            `json:"model"`
	CreatedAt       string            `json:"created_at"`
	Message         ollamaMessageResp `json:"message"`
	Done            bool              `json:"done"`
	DoneReason      string            `json:"done_reason,omitempty"`
	TotalDuration   int64             `json:"total_duration,omitempty"`
	LoadDuration    int64             `json:"load_duration,omitempty"`
	PromptEvalCount int               `json:"prompt_eval_count,omitempty"`
	EvalCount       int               `json:"eval_count,omitempty"`
}

// ollamaMessageResp is the response message format (can include tool_calls)
type ollamaMessageResp struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	Thinking  string           `json:"thinking,omitempty"` // Reasoning tokens from thinking models (e.g. qwen3)
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

func (c *OllamaClient) buildChatHTTPRequest(ctx context.Context, req ChatRequest, stream bool) (*http.Request, string, error) {
	messages := make([]ollamaMessage, 0, len(req.Messages)+1)
	if req.System != "" {
		messages = append(messages, ollamaMessage{Role: "system", Content: req.System})
	}

	toolNameByID := make(map[string]string)
	for _, m := range req.Messages {
		msg := ollamaMessage{
			Role:     m.Role,
			Content:  m.Content,
			Thinking: m.ReasoningContent,
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && tc.Name != "" {
				toolNameByID[tc.ID] = tc.Name
			}
			msg.ToolCalls = append(msg.ToolCalls, ollamaToolCall{
				ID: tc.ID,
				Function: ollamaFunctionCall{
					Name:      tc.Name,
					Arguments: tc.Input,
				},
			})
		}
		if m.ToolResult != nil {
			msg.Role = "tool"
			msg.Content = m.ToolResult.Content
			msg.ToolName = toolNameByID[m.ToolResult.ToolUseID]
		}
		messages = append(messages, msg)
	}

	model := normalizeOllamaModelRef(req.Model)
	if model == "" {
		model = normalizeOllamaModelRef(c.model)
	}
	if model == "" {
		return nil, "", fmt.Errorf("no model specified")
	}

	ollamaReq := ollamaRequest{
		Model:     model,
		Messages:  messages,
		Stream:    stream,
		Think:     ollamaThinkingForRequest(model, req.ReasoningEffort),
		Options:   ollamaOptionsForRequest(req),
		KeepAlive: ollamaKeepAliveRequestValue(c.keepAlive),
	}

	// Ollama does not support tool_choice; omit tools on ToolChoiceNone.
	if len(req.Tools) > 0 && (req.ToolChoice == nil || req.ToolChoice.Type != ToolChoiceNone) {
		ollamaReq.Tools = make([]ollamaTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			if t.Type != "" && t.Type != "function" {
				continue
			}
			ollamaReq.Tools = append(ollamaReq.Tools, ollamaTool{
				Type: "function",
				Function: ollamaToolFunction{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  t.InputSchema,
				},
			})
		}
	}

	body, err := json.Marshal(ollamaReq)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("failed to create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.applyAuth(httpReq)
	return httpReq, model, nil
}

// Chat sends a chat request to the Ollama API
func (c *OllamaClient) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	httpReq, _, err := c.buildChatHTTPRequest(ctx, req, false)
	if err != nil {
		return nil, err
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := readProviderResponseBody(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}

	var ollamaResp ollamaResponse
	if err := json.Unmarshal(respBody, &ollamaResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if ollamaResp.Error != "" {
		return nil, fmt.Errorf("Ollama stopped during the reply: %s", ollamaResp.Error)
	}

	chatResp := &ChatResponse{
		Content:          ollamaResp.Message.Content,
		ReasoningContent: ollamaResp.Message.Thinking,
		Model:            ollamaResp.Model,
		StopReason:       ollamaResp.DoneReason,
		InputTokens:      ollamaResp.PromptEvalCount,
		OutputTokens:     ollamaResp.EvalCount,
	}
	if len(ollamaResp.Message.ToolCalls) > 0 {
		chatResp.StopReason = "tool_use"
		for _, tc := range ollamaResp.Message.ToolCalls {
			toolCallID := tc.ID
			if toolCallID == "" {
				toolCallID = nextOllamaToolCallID(tc.Function.Name)
			}
			chatResp.ToolCalls = append(chatResp.ToolCalls, ToolCall{
				ID:    toolCallID,
				Name:  tc.Function.Name,
				Input: tc.Function.Arguments,
			})
		}
	}
	return chatResp, nil
}

// SupportsThinking returns true if the model supports extended thinking
func (c *OllamaClient) SupportsThinking(model string) bool {
	// Ollama's native /api/chat streams reasoning in message.thinking for
	// thinking models (e.g. qwen3). Whether a given model actually thinks is
	// decided by the model itself; the provider passes through whatever it emits.
	return true
}

// ChatStream sends a chat request and streams the response via callback
func (c *OllamaClient) ChatStream(ctx context.Context, req ChatRequest, callback StreamCallback) error {
	if callback == nil {
		callback = func(StreamEvent) {}
	}
	httpReq, requestedModel, err := c.buildChatHTTPRequest(ctx, req, true)
	if err != nil {
		return err
	}

	// streamClient has no overall timeout — http.Client.Timeout kills slow
	// streaming replies. Context cancellation and per-chunk idle timeouts bound it.
	resp, err := c.streamClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, readErr := readProviderResponseBody(resp)
		if readErr != nil {
			return fmt.Errorf("failed to read response: %w", readErr)
		}
		return fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}
	if err := limitProviderResponseBody(resp); err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	var toolCalls []ToolCall
	var inputTokens, outputTokens int
	var doneReason string
	responseModel := requestedModel
	completed := false

	processLine := func(line []byte) error {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			return nil
		}
		var chunk ollamaResponse
		if err := json.Unmarshal(line, &chunk); err != nil {
			return fmt.Errorf("stream decode error: %w", err)
		}
		if chunk.Error != "" {
			return fmt.Errorf("Ollama stopped during the reply: %s", chunk.Error)
		}
		if chunk.Model != "" {
			responseModel = chunk.Model
		}
		if chunk.Message.Thinking != "" {
			callback(StreamEvent{Type: "thinking", Data: ThinkingEvent{Text: chunk.Message.Thinking}})
		}
		if chunk.Message.Content != "" {
			callback(StreamEvent{Type: "content", Data: ContentEvent{Text: chunk.Message.Content}})
		}
		for _, tc := range chunk.Message.ToolCalls {
			toolCallID := tc.ID
			if toolCallID == "" {
				toolCallID = nextOllamaToolCallID(tc.Function.Name)
			}
			callback(StreamEvent{
				Type: "tool_start",
				Data: ToolStartEvent{ID: toolCallID, Name: tc.Function.Name, Input: tc.Function.Arguments},
			})
			toolCalls = append(toolCalls, ToolCall{ID: toolCallID, Name: tc.Function.Name, Input: tc.Function.Arguments})
		}
		if chunk.Done {
			inputTokens = chunk.PromptEvalCount
			outputTokens = chunk.EvalCount
			doneReason = chunk.DoneReason
			completed = true
		}
		return nil
	}

	// Parse NDJSON stream with first-chunk startup budget (for cold local model
	// loads) and bounded inter-chunk idle timeout honoring req.StreamIdleTimeout.
	buf := make([]byte, 32*1024)
	var pending []byte
	receivedFirstChunk := false
	laterChunkTimeout := streamChunkTimeoutForRequest(c.streamChunkTimeout, c.streamFirstChunkTimeout, req.StreamIdleTimeout)
	for !completed {
		timeout := laterChunkTimeout
		if !receivedFirstChunk {
			timeout = c.streamFirstChunkTimeout
		}
		n, readErr := readOpenAIStreamChunk(ctx, resp.Body, buf, timeout)
		if n > 0 {
			receivedFirstChunk = true
			pending = append(pending, buf[:n]...)
			for !completed {
				line, rest, found := bytes.Cut(pending, []byte{'\n'})
				if !found {
					break
				}
				pending = rest
				if err := processLine(line); err != nil {
					return err
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return fmt.Errorf("stream read error: %w", readErr)
		}
	}
	if !completed && len(pending) > 0 {
		if err := processLine(pending); err != nil {
			return err
		}
	}
	if !completed {
		return errStreamIncomplete
	}

	stopReason := doneReason
	if len(toolCalls) > 0 {
		stopReason = "tool_use"
	} else if stopReason == "" || stopReason == "stop" {
		stopReason = "end_turn"
	}
	callback(StreamEvent{
		Type: "done",
		Data: DoneEvent{
			Model:        responseModel,
			StopReason:   stopReason,
			ToolCalls:    toolCalls,
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
		},
	})
	return nil
}

// TestConnection validates connectivity by checking the Ollama version endpoint
// and ensuring the configured model is available from the local model registry.
func (c *OllamaClient) TestConnection(ctx context.Context) error {
	versionURL := c.baseURL + "/api/version"
	httpReq, err := http.NewRequestWithContext(ctx, "GET", versionURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	c.applyAuth(httpReq)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("failed to connect to Ollama at %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Ollama returned status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	models, err := c.ListModels(ctx)
	if err != nil {
		return fmt.Errorf("connected to Ollama version endpoint but failed to list models: %w", err)
	}
	if c.model != "" && !ollamaModelAvailable(c.model, models) {
		available := make([]string, 0, len(models))
		for _, model := range models {
			label := strings.TrimSpace(model.ID)
			if label == "" {
				label = strings.TrimSpace(model.Name)
			}
			if label != "" {
				available = append(available, label)
			}
		}
		if len(available) > 0 {
			return fmt.Errorf("connected to Ollama but model %q is not available; found: %s", normalizeOllamaModelRef(c.model), strings.Join(available, ", "))
		}
		return fmt.Errorf("connected to Ollama but model %q is not available", normalizeOllamaModelRef(c.model))
	}

	return nil
}

type ollamaShowResponse struct {
	ModifiedAt   string                 `json:"modified_at"`
	Details      ollamaShowDetails      `json:"details"`
	ModelInfo    map[string]interface{} `json:"model_info"`
	Capabilities []string               `json:"capabilities"`
}

type ollamaShowDetails struct {
	Family            string `json:"family"`
	ParameterSize     string `json:"parameter_size"`
	QuantizationLevel string `json:"quantization_level"`
}

// InspectModel reads Ollama's local model metadata. This binds readiness
// evidence to a concrete model build and replaces the unsafe generic context
// assumption for local models. It deliberately does not treat a declared
// "tools" capability as proof; the readiness advisor still runs streaming,
// multi-turn tool probes.
func (c *OllamaClient) InspectModel(ctx context.Context, model string) (*ModelDiagnostics, error) {
	model = normalizeOllamaModelRef(model)
	if model == "" {
		model = normalizeOllamaModelRef(c.model)
	}
	if model == "" {
		return nil, fmt.Errorf("no model specified")
	}

	body, err := json.Marshal(map[string]string{"model": model})
	if err != nil {
		return nil, fmt.Errorf("marshal Ollama model inspection request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/show", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create Ollama model inspection request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("inspect Ollama model: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read Ollama model inspection response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Ollama model inspection failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	var inspected ollamaShowResponse
	if err := json.Unmarshal(responseBody, &inspected); err != nil {
		return nil, fmt.Errorf("parse Ollama model inspection response: %w", err)
	}
	contextWindow := 0
	for key, value := range inspected.ModelInfo {
		if !strings.HasSuffix(strings.ToLower(key), ".context_length") {
			continue
		}
		if n, ok := value.(float64); ok && int(n) > contextWindow {
			contextWindow = int(n)
		}
	}

	capabilities := append([]string(nil), inspected.Capabilities...)
	sort.Strings(capabilities)
	fingerprintPayload, _ := json.Marshal(struct {
		Model        string                 `json:"model"`
		ModifiedAt   string                 `json:"modified_at"`
		Details      ollamaShowDetails      `json:"details"`
		ModelInfo    map[string]interface{} `json:"model_info"`
		Capabilities []string               `json:"capabilities"`
	}{model, inspected.ModifiedAt, inspected.Details, inspected.ModelInfo, capabilities})
	fingerprint := sha256.Sum256(fingerprintPayload)

	return &ModelDiagnostics{
		Fingerprint:       fmt.Sprintf("sha256:%x", fingerprint[:]),
		Family:            inspected.Details.Family,
		ParameterSize:     inspected.Details.ParameterSize,
		QuantizationLevel: inspected.Details.QuantizationLevel,
		ContextWindow:     contextWindow,
		Capabilities:      capabilities,
	}, nil
}

func normalizeOllamaModelRef(model string) string {
	model = strings.TrimSpace(model)
	if strings.HasPrefix(model, "ollama:") {
		model = strings.TrimPrefix(model, "ollama:")
	}
	return model
}

func splitOllamaModelRef(model string) (string, string) {
	model = normalizeOllamaModelRef(model)
	if model == "" {
		return "", ""
	}
	idx := strings.LastIndex(model, ":")
	if idx == -1 || idx < strings.LastIndex(model, "/") {
		return model, ""
	}
	return model[:idx], model[idx+1:]
}

func ollamaModelAvailable(model string, available []ModelInfo) bool {
	wantName, wantTag := splitOllamaModelRef(model)
	if wantName == "" {
		return len(available) > 0
	}

	for _, candidate := range available {
		ref := strings.TrimSpace(candidate.ID)
		if ref == "" {
			ref = strings.TrimSpace(candidate.Name)
		}
		haveName, haveTag := splitOllamaModelRef(ref)
		if haveName == "" {
			continue
		}
		if wantName != haveName {
			continue
		}
		if wantTag == "" || haveTag == "" || wantTag == haveTag {
			return true
		}
	}

	return false
}

// ListModels fetches available models from the local Ollama instance
func (c *OllamaClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	modelsURL := c.baseURL + "/api/tags"
	httpReq, err := http.NewRequestWithContext(ctx, "GET", modelsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	c.applyAuth(httpReq)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := readProviderResponseBody(resp)
		if readErr != nil {
			return nil, fmt.Errorf("failed to read response: %w", readErr)
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(body))
	}
	if err := limitProviderResponseBody(resp); err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result struct {
		Models []struct {
			Name       string `json:"name"`
			ModifiedAt string `json:"modified_at"`
			Size       int64  `json:"size"`
		} `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	models := make([]ModelInfo, 0, len(result.Models))
	for _, m := range result.Models {
		models = append(models, ModelInfo{
			ID:      m.Name,
			Name:    m.Name,
			Notable: true, // Ollama models are always notable - user explicitly pulled them
		})
	}

	return models, nil
}
