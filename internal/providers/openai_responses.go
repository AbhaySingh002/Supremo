package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
)

// OpenAIResponsesProvider talks to OpenAI itself. Its newer models take tools
// together with reasoning only through the Responses API; compatible hosts
// keep Chat Completions.
type OpenAIResponsesProvider struct{ *OpenAIProvider }

func NewOpenAIResponsesProvider(_ context.Context, apiKey, model, endpoint string) (*OpenAIResponsesProvider, error) {
	return &OpenAIResponsesProvider{newOpenAIProvider(apiKey, model, endpoint)}, nil
}

// responsesRequest is stateless: OpenAI stores nothing, and each request
// carries the whole conversation.
// shortcut: reasoning items are not sent back, because the per-step reminder
// changes the history and OpenAI then drops them; keep them once the history
// is append-only.
type responsesRequest struct {
	Model        string          `json:"model"`
	Instructions string          `json:"instructions,omitempty"`
	Input        []any           `json:"input"`
	Tools        []responsesTool `json:"tools,omitempty"`
	Store        bool            `json:"store"`
	Stream       bool            `json:"stream"`
}

type responsesTool struct {
	Type string `json:"type"`
	openAIFunction
	Strict bool `json:"strict"` // left out, OpenAI would rewrite the schema as strict
}

func (p *OpenAIResponsesProvider) request(prompt *models.Prompt) responsesRequest {
	request := responsesRequest{Model: p.model, Instructions: prompt.System, Stream: true}
	for _, message := range providerMessages(prompt) {
		if message.Role == models.RoleTool {
			request.Input = append(request.Input, map[string]any{"type": "function_call_output", "call_id": message.ToolCallID, "output": message.Content})
			continue
		}
		role := "user"
		if message.Role == models.RoleAssistant {
			role = "assistant"
		}
		if message.Content != "" {
			request.Input = append(request.Input, map[string]any{"role": role, "content": message.Content})
		}
		for _, call := range openAIHistoryToolCalls(message.ToolCalls) {
			request.Input = append(request.Input, map[string]any{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
		}
	}
	for _, tool := range openAITools(prompt.ToolDefinitions) {
		request.Tools = append(request.Tools, responsesTool{Type: "function", openAIFunction: tool.Function})
	}
	return request
}

// Chat reads the same stream to its end.
func (p *OpenAIResponsesProvider) Chat(ctx context.Context, prompt *models.Prompt) (*Completion, error) {
	assembler := NewAssistantAssembler(prompt.ActiveTools, nil)
	if err := p.Stream(ctx, prompt, assembler.Feed); err != nil {
		return nil, err
	}
	return assembler.Assemble()
}

type responsesError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e responsesError) failure() error {
	status := map[string]int{"rate_limit_exceeded": http.StatusTooManyRequests, "server_error": http.StatusInternalServerError, "insufficient_quota": http.StatusPaymentRequired}[e.Code]
	if status == 0 {
		status = http.StatusBadRequest
	}
	return (&httpStatusError{code: status, status: e.Code, body: e.Message}).AsProviderFailure()
}

// Stream translates Responses events into canonical events.
func (p *OpenAIResponsesProvider) Stream(ctx context.Context, prompt *models.Prompt, receive func(StreamEvent) error) error {
	body, _, err := doJSONStream(ctx, p.client, apiURL(p.endpoint, "responses"), p.apiKey, "text/event-stream", p.request(prompt))
	if err != nil {
		return fmt.Errorf("openai streaming execution: %w", err)
	}
	defer body.Close()
	finished, called := false, false
	err = eachEvent(body, &finished, func(data string) error {
		var event struct {
			Type        string `json:"type"`
			OutputIndex int    `json:"output_index"`
			Delta       string `json:"delta"`
			Item        struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Name   string `json:"name"`
			} `json:"item"`
			Response struct {
				Error      responsesError `json:"error"`
				Incomplete struct {
					Reason string `json:"reason"`
				} `json:"incomplete_details"`
				Usage struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
					InputDetails struct {
						CachedTokens int `json:"cached_tokens"`
					} `json:"input_tokens_details"`
				} `json:"usage"`
			} `json:"response"`
			responsesError // an "error" event carries it at the top
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return fmt.Errorf("decode openai stream event: %w", err)
		}
		switch event.Type {
		case "response.output_text.delta", "response.refusal.delta":
			return receive(StreamEvent{Type: StreamEventTextDelta, TextDelta: event.Delta})
		case "response.output_item.added":
			if event.Item.Type != "function_call" {
				return nil
			}
			called = true
			return receive(StreamEvent{Type: StreamEventToolCallDelta, ToolCall: &ToolCallDelta{Index: event.OutputIndex, ID: event.Item.CallID, Name: event.Item.Name}})
		case "response.function_call_arguments.delta":
			return receive(StreamEvent{Type: StreamEventToolCallDelta, ToolCall: &ToolCallDelta{Index: event.OutputIndex, ArgumentsDelta: event.Delta}})
		case "response.failed":
			return event.Response.Error.failure()
		case "error":
			return event.failure()
		case "response.completed", "response.incomplete":
			finished = true
			usage := event.Response.Usage
			if err := receive(StreamEvent{Type: StreamEventUsage, Usage: &Usage{InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, CacheReadTokens: usage.InputDetails.CachedTokens}}); err != nil {
				return err
			}
			reason := NormalizeFinishReason(event.Response.Incomplete.Reason)
			if called && reason == FinishStop {
				reason = FinishToolCalls
			}
			return receive(StreamEvent{Type: StreamEventFinish, FinishReason: reason})
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("openai stream: %w", err)
	}
	return nil
}
