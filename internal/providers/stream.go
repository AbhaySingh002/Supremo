package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
)

// StreamEventType defines the standard semantic event taxonomy for all provider streams.
type StreamEventType string

const (
	StreamEventTextDelta      StreamEventType = "text_delta"
	StreamEventReasoningDelta StreamEventType = "reasoning_delta"
	StreamEventToolCallDelta  StreamEventType = "tool_call_delta"
	StreamEventUsage          StreamEventType = "usage"
	StreamEventFinish         StreamEventType = "finish"
	StreamEventError          StreamEventType = "error"
)

// ToolCallDelta contains incremental or complete fragments of a streaming tool call.
type ToolCallDelta struct {
	Index          int    `json:"index"`
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	ArgumentsDelta string `json:"arguments_delta,omitempty"`
	// ProviderMetadata goes back to the provider with the call; see
	// models.ToolCall.
	ProviderMetadata json.RawMessage `json:"provider_metadata,omitempty"`
}

// maxStreamBytes bounds a whole stream. Each token arrives in a few hundred
// bytes of JSON, so a long answer is far larger than its text.
const maxStreamBytes = 256 << 20

// errUnfinished is for a stream that ended without saying that the answer is
// complete. What arrived must not pass for an answer, so the request is retried.
func errUnfinished() error {
	return &ProviderFailure{Code: FailureTransport, Message: "the connection closed before the answer was complete"}
}

// eachEvent hands every data line of a server-sent event stream to handle,
// which sets finished when the provider says that the answer is complete.
func eachEvent(body io.Reader, finished *bool, handle func(data string) error) error {
	scanner := bufio.NewScanner(io.LimitReader(body, maxStreamBytes))
	scanner.Buffer(make([]byte, 4096), maxResponseBytes)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		data = strings.TrimSpace(data)
		if !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			*finished = true // some hosts send no finish reason
			continue
		}
		if err := handle(data); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return readError(err)
	}
	if !*finished {
		return errUnfinished()
	}
	return nil
}

// readError classifies an error in the middle of a stream.
func readError(err error) error {
	var failure *ProviderFailure
	if errors.As(err, &failure) || errors.Is(err, bufio.ErrTooLong) {
		return err
	}
	return &ProviderFailure{Code: FailureTransport, Message: err.Error(), Err: err}
}

// StreamEvent represents a single normalized event emitted by any provider stream adapter.
type StreamEvent struct {
	Type           StreamEventType `json:"type"`
	TextDelta      string          `json:"text_delta,omitempty"`
	ReasoningDelta string          `json:"reasoning_delta,omitempty"`
	ToolCall       *ToolCallDelta  `json:"tool_call,omitempty"`
	Usage          *Usage          `json:"usage,omitempty"`
	FinishReason   FinishReason    `json:"finish_reason,omitempty"`
	Err            error           `json:"-"`
}

type rawToolCallAccumulator struct {
	index     int
	id        string
	name      string
	arguments strings.Builder
	metadata  json.RawMessage
}

// AssistantAssembler is the canonical assembler that accumulates normalized stream events
// into exactly one valid assistant Completion.
type AssistantAssembler struct {
	activeTools       []string
	listener          func(string)
	reasoningListener func(string)

	textBuilder      strings.Builder
	reasoningBuilder strings.Builder
	toolCalls        map[int]*rawToolCallAccumulator
	orderedIndices   []int
	usage            Usage
	finishReason     FinishReason
	err              error
}

// NewAssistantAssembler constructs a new stream assembler.
func NewAssistantAssembler(activeTools []string, listener func(string)) *AssistantAssembler {
	return NewAssistantAssemblerWithReasoning(activeTools, listener, nil)
}

// NewAssistantAssemblerWithReasoning constructs a new stream assembler with an optional reasoning listener.
func NewAssistantAssemblerWithReasoning(activeTools []string, listener func(string), reasoningListener func(string)) *AssistantAssembler {
	return &AssistantAssembler{
		activeTools:       activeTools,
		listener:          listener,
		reasoningListener: reasoningListener,
		toolCalls:         make(map[int]*rawToolCallAccumulator),
	}
}

// Feed consumes a normalized stream event.
func (a *AssistantAssembler) Feed(event StreamEvent) error {
	if event.Err != nil {
		a.err = event.Err
		return event.Err
	}
	switch event.Type {
	case StreamEventTextDelta:
		if event.TextDelta != "" {
			a.textBuilder.WriteString(event.TextDelta)
			if a.listener != nil {
				a.listener(event.TextDelta)
			}
		}
	case StreamEventReasoningDelta:
		if event.ReasoningDelta != "" {
			a.reasoningBuilder.WriteString(event.ReasoningDelta)
			if a.reasoningListener != nil {
				a.reasoningListener(event.ReasoningDelta)
			}
		}
	case StreamEventToolCallDelta:
		if event.ToolCall != nil {
			tc, ok := a.toolCalls[event.ToolCall.Index]
			if !ok {
				tc = &rawToolCallAccumulator{index: event.ToolCall.Index}
				a.toolCalls[event.ToolCall.Index] = tc
				a.orderedIndices = append(a.orderedIndices, event.ToolCall.Index)
			}
			if event.ToolCall.ID != "" {
				tc.id = event.ToolCall.ID
			}
			if event.ToolCall.Name != "" {
				tc.name = event.ToolCall.Name
			}
			if len(event.ToolCall.ProviderMetadata) > 0 {
				tc.metadata = event.ToolCall.ProviderMetadata
			}
			if event.ToolCall.ArgumentsDelta != "" {
				tc.arguments.WriteString(event.ToolCall.ArgumentsDelta)
			}
		}
	case StreamEventUsage:
		if event.Usage != nil {
			if event.Usage.InputTokens > 0 {
				a.usage.InputTokens = event.Usage.InputTokens
			}
			if event.Usage.OutputTokens > 0 {
				a.usage.OutputTokens = event.Usage.OutputTokens
			}
			if event.Usage.CostUSD != nil {
				a.usage.CostUSD = event.Usage.CostUSD
			}
			if event.Usage.CacheReadTokens > 0 || event.Usage.CacheWriteTokens > 0 {
				a.usage.CacheReadTokens = event.Usage.CacheReadTokens
				a.usage.CacheWriteTokens = event.Usage.CacheWriteTokens
			}
		}
	case StreamEventFinish:
		if event.FinishReason != "" {
			a.finishReason = event.FinishReason
		}
	case StreamEventError:
		if event.Err != nil {
			a.err = event.Err
			return event.Err
		}
	}
	return nil
}

// Assemble constructs the canonical Completion after stream termination.
func (a *AssistantAssembler) Assemble() (*Completion, error) {
	if a.err != nil {
		return nil, a.err
	}

	finish := a.finishReason
	if finish == "" {
		if len(a.toolCalls) > 0 {
			finish = FinishToolCalls
		} else {
			finish = FinishStop
		}
	}

	completion := &Completion{
		Text:         a.textBuilder.String(),
		FinishReason: string(finish),
		Usage:        a.usage,
	}

	// Assemble tool calls in emitted order
	for _, idx := range a.orderedIndices {
		raw := a.toolCalls[idx]
		if raw == nil {
			continue
		}
		rawArgs := raw.arguments.String()
		if strings.TrimSpace(rawArgs) == "" {
			rawArgs = "{}"
		}
		argsBytes := []byte(rawArgs)

		// A truncated call may end in the middle of JSON. Do not execute it;
		// complete calls remain raw until the tool runtime parses them.
		if finish == FinishMaxTokens && !isCompleteJSON(argsBytes) {
			continue
		}

		id, synthetic := normalizeToolCallID(raw.id)
		name := canonicalToolName(raw.name, a.activeTools)

		completion.ToolCalls = append(completion.ToolCalls, models.ToolCall{
			ID:               id,
			Name:             name,
			Arguments:        json.RawMessage(argsBytes),
			Synthetic:        synthetic,
			ProviderMetadata: raw.metadata,
		})
	}

	// Check for genuine empty completion.
	// Hard Invariant: If len(completion.ToolCalls) > 0, it is NOT empty!
	if len(completion.ToolCalls) == 0 && strings.TrimSpace(completion.Text) == "" {
		return nil, &ProviderFailure{
			Code:    FailureEmptyResponse,
			Message: fmt.Sprintf("provider returned empty response (finish_reason=%s)", finish),
		}
	}

	return completion, nil
}

func isCompleteJSON(raw []byte) bool {
	var value any
	return json.Unmarshal(raw, &value) == nil
}

// Answer returns a whole answer. It reads the stream when there is one: a
// request without streaming stays silent until the answer is complete, and a
// long one would run into the time limit for a response.
func Answer(ctx context.Context, provider Provider, prompt *models.Prompt) (*Completion, error) {
	streamer, ok := provider.(StreamProvider)
	if !ok {
		return provider.Chat(ctx, prompt)
	}
	assembler := NewAssistantAssembler(prompt.ActiveTools, nil)
	if err := streamer.Stream(ctx, prompt, assembler.Feed); err != nil {
		return nil, err
	}
	return assembler.Assemble()
}

// EmitCompletion makes a non-streaming provider completion travel through the
// same canonical event path as a streamed response. Assembly remains owned by
// the caller (the agent), never by a provider adapter.
func EmitCompletion(completion *Completion, receive func(StreamEvent) error) error {
	if completion == nil {
		return &ProviderFailure{Code: FailureEmptyResponse, Message: "provider returned no completion"}
	}
	emit := func(event StreamEvent) error {
		if receive == nil {
			return nil
		}
		return receive(event)
	}
	if completion.Text != "" {
		if err := emit(StreamEvent{Type: StreamEventTextDelta, TextDelta: completion.Text}); err != nil {
			return err
		}
	}
	for index, call := range completion.ToolCalls {
		if err := emit(StreamEvent{Type: StreamEventToolCallDelta, ToolCall: &ToolCallDelta{
			Index: index, ID: call.ID, Name: call.Name, ArgumentsDelta: string(call.Arguments), ProviderMetadata: call.ProviderMetadata,
		}}); err != nil {
			return err
		}
	}
	if completion.Usage.InputTokens != 0 || completion.Usage.OutputTokens != 0 || completion.Usage.CostUSD != nil {
		usage := completion.Usage
		if err := emit(StreamEvent{Type: StreamEventUsage, Usage: &usage}); err != nil {
			return err
		}
	}
	return emit(StreamEvent{Type: StreamEventFinish, FinishReason: NormalizeFinishReason(completion.FinishReason)})
}
