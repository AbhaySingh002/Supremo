package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
)

// answerFrom runs one provider against a server that sends body as its stream.
func answerFrom(t *testing.T, kind, body string, prompt *models.Prompt) (completion *Completion, request string, err error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		request = string(data)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	var provider interface {
		Stream(context.Context, *models.Prompt, func(StreamEvent) error) error
	}
	switch kind {
	case "anthropic":
		provider, err = NewAnthropicProvider(context.Background(), "key", "claude-opus-5-6", server.URL)
	case "gemini":
		provider, err = NewGeminiProvider(context.Background(), "key", "gemini-4-neon", server.URL)
	case "responses":
		provider, err = NewOpenAIResponsesProvider(context.Background(), "key", "gpt", server.URL)
	default:
		provider, err = NewOpenAICompatibleProvider(context.Background(), "key", "model", server.URL)
	}
	if err != nil {
		t.Fatal(err)
	}
	assembler := NewAssistantAssembler(prompt.ActiveTools, nil)
	if err := provider.Stream(context.Background(), prompt, assembler.Feed); err != nil {
		return nil, request, err
	}
	completion, err = assembler.Assemble()
	return completion, request, err
}

func events(lines ...string) string { return "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n" }

func TestAStreamThatStopsHalfwayIsRetriedNotAccepted(t *testing.T) {
	prompt := &models.Prompt{Messages: []models.Message{{Role: models.RoleUser, Content: "hi"}}}
	for _, tc := range []struct {
		name, kind, body string
		retry            bool
	}{
		{"compatible, half a text", "compatible", events(`{"choices":[{"delta":{"content":"The fix is"}}]}`), true},
		{"compatible, half a call", "compatible", events(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"write_file","arguments":"{\"pa"}}]}}]}`), true},
		{"compatible, error inside", "compatible", events(`{"error":{"code":502,"message":"upstream"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}`), true},
		{"claude, half a text", "anthropic", events(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"The fix is"}}`), true},
		{"claude, overloaded", "anthropic", events(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`), true},
		{"claude, bad request", "anthropic", events(`{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`), false},
		{"gemini, half a text", "gemini", events(`{"candidates":[{"content":{"parts":[{"text":"The fix is"}]}}]}`), true},
		{"openai, half a text", "responses", events(`{"type":"response.output_text.delta","delta":"The fix is"}`), true},
		{"openai, rate limit", "responses", events(`{"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"slow down"}}}`), true},
		{"openai, error event", "responses", events(`{"type":"error","code":"invalid_prompt","message":"no"}`), false},
	} {
		completion, _, err := answerFrom(t, tc.kind, tc.body, prompt)
		if err == nil || IsTransient(err) != tc.retry {
			t.Errorf("%s: answer %+v, error %v, retried %t", tc.name, completion, err, IsTransient(err))
		}
	}
	completion, request, err := answerFrom(t, "anthropic", events(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"half"}}`, `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`), prompt)
	if err != nil || !completion.Truncated() || !strings.Contains(request, `"max_tokens":64000`) {
		t.Fatalf("cut answer: %+v, %v, request %s", completion, err, request)
	}
}

func TestGeminiGetsItsSignatureBack(t *testing.T) {
	ask := models.Message{Role: models.RoleUser, Content: "read it"}
	completion, request, err := answerFrom(t, "gemini", events(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"functionCall":{"name":"read_file","args":{"path":"a"}},"thoughtSignature":"c2lnbmF0dXJl"}]}}]}`), &models.Prompt{Messages: []models.Message{ask}})
	if err != nil || len(completion.ToolCalls) != 1 {
		t.Fatalf("%+v, %v", completion, err)
	}
	if !strings.Contains(strings.ToLower(request), `"thinkinglevel":"high"`) {
		t.Fatalf("Gemini 4 was not told how much to think: %s", request)
	}
	// What the session stores and reads back.
	stored, _ := json.Marshal(completion.ToolCalls)
	var calls []models.ToolCall
	if err := json.Unmarshal(stored, &calls); err != nil {
		t.Fatal(err)
	}
	_, request, err = answerFrom(t, "gemini", events(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"done"}]}}]}`), &models.Prompt{Messages: []models.Message{
		ask, {Role: models.RoleAssistant, ToolCalls: calls}, {Role: models.RoleTool, ToolCallID: calls[0].ID, ToolName: "read_file", Content: "text"},
	}})
	if err != nil || !strings.Contains(request, `"thoughtSignature":"c2lnbmF0dXJl"`) {
		t.Fatalf("the signature is missing: %v, %s", err, request)
	}
}

func TestOpenAIResponsesRoundTrip(t *testing.T) {
	prompt := &models.Prompt{
		System: "be brief", ActiveTools: []string{"read_file"},
		ToolDefinitions: []models.ToolDefinition{{Name: "read_file", Description: "Reads", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Messages: []models.Message{
			{Role: models.RoleUser, Content: "read a"},
			{Role: models.RoleAssistant, Content: "Reading.", ToolCalls: []models.ToolCall{{ID: "call_1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a"}`)}}},
			{Role: models.RoleTool, ToolCallID: "call_1", Content: "text of a"},
		},
	}
	completion, request, err := answerFrom(t, "responses", events(
		`{"type":"response.created"}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning"}}`,
		`{"type":"response.output_text.delta","output_index":1,"delta":"Now b."}`,
		`{"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","call_id":"call_2","name":"read_file"}}`,
		`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"path\":"}`,
		`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"\"b\"}"}`,
		`{"type":"response.completed","response":{"usage":{"input_tokens":90,"output_tokens":7,"input_tokens_details":{"cached_tokens":64}}}}`,
	), prompt)
	if err != nil {
		t.Fatal(err)
	}
	if completion.Text != "Now b." || completion.FinishReason != "tool_calls" || len(completion.ToolCalls) != 1 || completion.ToolCalls[0].ID != "call_2" ||
		string(completion.ToolCalls[0].Arguments) != `{"path":"b"}` || completion.Usage.InputTokens != 90 || completion.Usage.CacheReadTokens != 64 {
		t.Fatalf("completion = %+v", completion)
	}
	for _, want := range []string{
		`"instructions":"be brief"`, `"store":false`, `"strict":false`, `"name":"read_file"`, `{"content":"read a","role":"user"}`, `{"content":"Reading.","role":"assistant"}`,
		`{"arguments":"{\"path\":\"a\"}","call_id":"call_1","name":"read_file","type":"function_call"}`, `{"call_id":"call_1","output":"text of a","type":"function_call_output"}`,
	} {
		if !strings.Contains(request, want) {
			t.Errorf("request lacks %s:\n%s", want, request)
		}
	}
	cut, _, err := answerFrom(t, "responses", events(`{"type":"response.output_text.delta","delta":"half"}`, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`), prompt)
	if err != nil || !cut.Truncated() {
		t.Fatalf("cut answer = %+v, %v", cut, err)
	}
}

func TestOnlyOpenAIItselfUsesResponses(t *testing.T) {
	registry := NewRegistry()
	if err := RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	for endpoint, want := range map[string]bool{"": true, "https://api.openai.com/v1/": true, "https://proxy.example/v1": false} {
		for _, registration := range registry.Registrations() {
			if registration.Type != "openai" {
				continue
			}
			provider, err := registration.Factory(context.Background(), "key", "gpt", endpoint)
			if _, responses := provider.(*OpenAIResponsesProvider); err != nil || responses != want {
				t.Errorf("endpoint %q: Responses %t, %v", endpoint, responses, err)
			}
		}
	}
}

type silentUntilDone struct{}

func (p *silentUntilDone) Chat(context.Context, *models.Prompt) (*Completion, error) {
	return nil, fmt.Errorf("a long answer would run into the time limit")
}

func (p *silentUntilDone) Stream(_ context.Context, _ *models.Prompt, receive func(StreamEvent) error) error {
	return receive(StreamEvent{Type: StreamEventTextDelta, TextDelta: "summary"})
}

func TestAWholeAnswerIsReadFromTheStream(t *testing.T) {
	completion, err := Answer(context.Background(), &silentUntilDone{}, &models.Prompt{})
	if err != nil || completion.Text != "summary" {
		t.Fatalf("%+v, %v", completion, err)
	}
}
