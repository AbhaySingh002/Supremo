package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
)

const anthropicEndpoint = "https://api.anthropic.com/v1"

// AnthropicProvider implements Claude's Messages API.
type AnthropicProvider struct {
	client   *http.Client
	endpoint string
	apiKey   string
	model    string
}

func NewAnthropicProvider(_ context.Context, apiKey, model, endpoint string) (*AnthropicProvider, error) {
	if endpoint == "" {
		endpoint = anthropicEndpoint
	}
	return &AnthropicProvider{client: newHTTPClient(), endpoint: endpoint, apiKey: apiKey, model: model}, nil
}

func (p *AnthropicProvider) headers() http.Header {
	headers := make(http.Header)
	headers.Set("x-api-key", p.apiKey)
	headers.Set("anthropic-version", "2023-06-01")
	return headers
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicToolDefinition struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  map[string]any         `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicCacheControl struct {
	Type string `json:"type"`
}

// anthropicUsage is the usage block of a response. With prompt caching,
// input_tokens excludes the cached part, so the full prompt size is the sum.
type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

func (u anthropicUsage) usage() Usage {
	return Usage{
		InputTokens:      u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
	}
}

// ephemeralCache marks a prompt-cache breakpoint. The request uses three of the
// four allowed: the last tool, the system prompt, and the newest message, so
// each step reads the stable prefix from cache. Explicit breakpoints are used
// instead of top-level automatic caching because some Anthropic-compatible
// endpoints reject the latter.
var ephemeralCache = &anthropicCacheControl{Type: "ephemeral"}

// claudeDefaultContextTokens is the standard Claude context window, used when
// the models API does not report one.
const claudeDefaultContextTokens = 200_000

type anthropicRequest struct {
	Model        string                    `json:"model"`
	MaxTokens    int                       `json:"max_tokens"`
	System       any                       `json:"system,omitempty"`
	Messages     []anthropicMessage        `json:"messages"`
	Tools        []anthropicToolDefinition `json:"tools,omitempty"`
	OutputConfig any                       `json:"output_config,omitempty"`
	Stream       bool                      `json:"stream,omitempty"`
}

func (p *AnthropicProvider) buildRequest(prompt *models.Prompt, stream bool) anthropicRequest {
	history := conversationMessages(prompt)
	messages := make([]anthropicMessage, 0, len(history))
	lastIsToolResults := false
	for _, msg := range history {
		if msg.Role == models.RoleTool {
			block := map[string]any{"type": "tool_result", "tool_use_id": msg.ToolCallID, "content": msg.Content}
			if msg.IsError {
				block["is_error"] = true
			}
			// Results of one parallel batch belong in a single user message;
			// separate messages teach the model to stop calling tools in parallel.
			if lastIsToolResults {
				last := &messages[len(messages)-1]
				last.Content = append(last.Content.([]map[string]any), block)
				continue
			}
			messages = append(messages, anthropicMessage{Role: "user", Content: []map[string]any{block}})
			lastIsToolResults = true
			continue
		}
		lastIsToolResults = false
		role := "user"
		if msg.Role == models.RoleAssistant {
			role = "assistant"
		}
		content := any(msg.Content)
		if len(msg.ToolCalls) > 0 {
			blocks := make([]map[string]any, 0, len(msg.ToolCalls)+1)
			if msg.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": msg.Content})
			}
			for _, call := range msg.ToolCalls {
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": call.Arguments})
			}
			content = blocks
		}
		messages = append(messages, anthropicMessage{Role: role, Content: content})
	}
	markLastMessageCacheable(messages)
	messages = appendAnthropicReminder(messages, prompt.Reminder)
	maxTokens := 8192
	if strings.HasPrefix(p.model, "claude-") {
		// Every Claude model on offer writes at least 64,000 tokens, and
		// thinking counts too. An answer without streaming has to fit the
		// wait for a response.
		maxTokens = 16_000
		if stream {
			maxTokens = 64_000
		}
	}
	maxTokens = max(prompt.OutputReserve, maxTokens)
	req := anthropicRequest{Model: p.model, MaxTokens: maxTokens, Messages: messages, Stream: stream}
	if prompt.System != "" {
		req.System = []map[string]any{{"type": "text", "text": prompt.System, "cache_control": ephemeralCache}}
	}
	for _, definition := range prompt.ToolDefinitions {
		var schema map[string]any
		if json.Unmarshal(definition.InputSchema, &schema) == nil {
			req.Tools = append(req.Tools, anthropicToolDefinition{Name: definition.Name, Description: definition.Description, InputSchema: schema})
		}
	}
	if n := len(req.Tools); n > 0 {
		req.Tools[n-1].CacheControl = ephemeralCache
	}
	return req
}

// appendAnthropicReminder adds the per-step reminder as a final text block
// after the cache breakpoint, so the cached prefix is the conversation alone
// and the next step's request extends it.
func appendAnthropicReminder(messages []anthropicMessage, reminder string) []anthropicMessage {
	if strings.TrimSpace(reminder) == "" {
		return messages
	}
	block := map[string]any{"type": "text", "text": ReminderText(reminder)}
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		switch content := messages[n-1].Content.(type) {
		case []map[string]any:
			messages[n-1].Content = append(content, block)
			return messages
		case string:
			blocks := []map[string]any{block}
			if content != "" {
				blocks = []map[string]any{{"type": "text", "text": content}, block}
			}
			messages[n-1].Content = blocks
			return messages
		}
	}
	return append(messages, anthropicMessage{Role: "user", Content: []map[string]any{block}})
}

// markLastMessageCacheable puts the moving cache breakpoint on the final block
// of the newest message, so the next step reuses everything before it.
func markLastMessageCacheable(messages []anthropicMessage) {
	if len(messages) == 0 {
		return
	}
	last := &messages[len(messages)-1]
	switch content := last.Content.(type) {
	case string:
		if content != "" {
			last.Content = []map[string]any{{"type": "text", "text": content, "cache_control": ephemeralCache}}
		}
	case []map[string]any:
		if len(content) > 0 {
			content[len(content)-1]["cache_control"] = ephemeralCache
		}
	}
}

func (p *AnthropicProvider) Chat(ctx context.Context, prompt *models.Prompt) (*Completion, error) {
	type response struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string         `json:"stop_reason"`
		Usage      anthropicUsage `json:"usage"`
	}
	req := p.buildRequest(prompt, false)
	var responseBody response
	err := doJSON(ctx, p.client, http.MethodPost, apiURL(p.endpoint, "messages"), "", p.headers(), req, &responseBody)
	if err != nil {
		return nil, fmt.Errorf("anthropic execution: %w", err)
	}
	finish := NormalizeFinishReason(responseBody.StopReason)
	completion := &Completion{FinishReason: string(finish), Usage: responseBody.Usage.usage()}
	var text strings.Builder
	for _, block := range responseBody.Content {
		if block.Type == "text" && block.Text != "" {
			text.WriteString(block.Text)
		} else if block.Type == "tool_use" {
			rawInput := block.Input
			if len(rawInput) == 0 {
				rawInput = json.RawMessage(`{}`)
			}
			id, synthetic := normalizeToolCallID(block.ID)
			completion.ToolCalls = append(completion.ToolCalls, models.ToolCall{ID: id, Name: canonicalToolName(block.Name, prompt.ActiveTools), Arguments: rawInput, Synthetic: synthetic})
		}
	}
	completion.Text = text.String()
	if len(completion.ToolCalls) > 0 {
		if completion.FinishReason == "" || completion.FinishReason == string(FinishStop) {
			completion.FinishReason = string(FinishToolCalls)
		}
		return completion, nil
	}
	if completion.Text == "" && len(completion.ToolCalls) == 0 {
		return nil, &ProviderFailure{Code: FailureEmptyResponse, Message: "anthropic returned no text or tool content"}
	}
	return completion, nil
}

// Stream translates Claude Messages API server-sent events into canonical events.
func (p *AnthropicProvider) Stream(ctx context.Context, prompt *models.Prompt, receive func(StreamEvent) error) error {
	headers := p.headers()
	headers.Set("Accept", "text/event-stream")
	req := p.buildRequest(prompt, true)
	body, _, err := doJSONStreamWithHeaders(ctx, p.client, apiURL(p.endpoint, "messages"), "", headers, req)
	if err != nil {
		return fmt.Errorf("anthropic streaming execution: %w", err)
	}
	defer body.Close()

	emit := func(event StreamEvent) error {
		if receive == nil {
			return nil
		}
		return receive(event)
	}

	var startUsage Usage
	var outputTokens int
	finished := false
	err = eachEvent(body, &finished, func(data string) error {
		var event struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message struct {
				Usage anthropicUsage `json:"usage"`
			} `json:"message"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				Thinking    string `json:"thinking"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return fmt.Errorf("decode anthropic stream event: %w", err)
		}
		if event.Error != nil {
			code := map[string]int{"overloaded_error": 529, "api_error": http.StatusInternalServerError, "timeout_error": http.StatusGatewayTimeout,
				"rate_limit_error": http.StatusTooManyRequests}[event.Error.Type]
			if code == 0 {
				code = http.StatusBadRequest
			}
			return (&httpStatusError{code: code, status: event.Error.Type, body: event.Error.Message}).AsProviderFailure()
		}
		switch event.Type {
		case "message_start":
			startUsage = event.Message.Usage.usage()
			if startUsage.OutputTokens > 0 {
				outputTokens = startUsage.OutputTokens
			}
			if startUsage.InputTokens > 0 || outputTokens > 0 {
				usage := startUsage
				usage.OutputTokens = outputTokens
				if err := emit(StreamEvent{
					Type:  StreamEventUsage,
					Usage: &usage,
				}); err != nil {
					return err
				}
			}
		case "content_block_start":
			if event.ContentBlock.Type == "tool_use" {
				id, _ := normalizeToolCallID(event.ContentBlock.ID)
				name := canonicalToolName(event.ContentBlock.Name, prompt.ActiveTools)
				if err := emit(StreamEvent{
					Type: StreamEventToolCallDelta,
					ToolCall: &ToolCallDelta{
						Index: event.Index,
						ID:    id,
						Name:  name,
					},
				}); err != nil {
					return err
				}
			}
		case "content_block_delta":
			switch event.Delta.Type {
			case "text_delta":
				if event.Delta.Text != "" {
					if err := emit(StreamEvent{
						Type:      StreamEventTextDelta,
						TextDelta: event.Delta.Text,
					}); err != nil {
						return err
					}
				}
			case "thinking_delta":
				if event.Delta.Thinking != "" {
					if err := emit(StreamEvent{
						Type:           StreamEventReasoningDelta,
						ReasoningDelta: event.Delta.Thinking,
					}); err != nil {
						return err
					}
				}
			case "input_json_delta":
				if event.Delta.PartialJSON != "" {
					if err := emit(StreamEvent{
						Type: StreamEventToolCallDelta,
						ToolCall: &ToolCallDelta{
							Index:          event.Index,
							ArgumentsDelta: event.Delta.PartialJSON,
						},
					}); err != nil {
						return err
					}
				}
			}
		case "message_delta":
			if event.Usage.OutputTokens > 0 {
				outputTokens = event.Usage.OutputTokens
				usage := startUsage
				usage.OutputTokens = outputTokens
				if err := emit(StreamEvent{
					Type:  StreamEventUsage,
					Usage: &usage,
				}); err != nil {
					return err
				}
			}
			if event.Delta.StopReason != "" {
				finished = true
				if err := emit(StreamEvent{
					Type:         StreamEventFinish,
					FinishReason: NormalizeFinishReason(event.Delta.StopReason),
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("anthropic stream: %w", err)
	}
	return nil
}

func (p *AnthropicProvider) FetchMetadata(ctx context.Context) (Metadata, error) {
	var response struct {
		Data []struct {
			ID             string `json:"id"`
			DisplayName    string `json:"display_name"`
			MaxInputTokens int    `json:"max_input_tokens"`
		} `json:"data"`
	}
	if err := doJSON(ctx, p.client, http.MethodGet, apiURL(p.endpoint, "models"), "", p.headers(), nil, &response); err != nil {
		return Metadata{}, fmt.Errorf("list models: %w", err)
	}
	metadata := Metadata{Models: make([]ModelInfo, 0, len(response.Data)), FetchedAt: time.Now().UTC()}
	for _, item := range response.Data {
		contextLength := item.MaxInputTokens
		if contextLength == 0 && strings.HasPrefix(item.ID, "claude-") {
			// Claude models have at least a 200K-token window; without this the
			// runtime falls back to a smaller generic limit and compacts early.
			contextLength = claudeDefaultContextTokens
		}
		metadata.Models = append(metadata.Models, ModelInfo{ID: item.ID, Name: item.DisplayName, ContextLength: contextLength})
	}
	return metadata, nil
}
