package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/state"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

type failingTestTool struct {
	name string
	err  error
	// rawError makes Execute return (nil, err) instead of a pre-built failed
	// result, exercising the manager's error-encapsulation path.
	rawError bool
}

func (f *failingTestTool) Name() string                      { return f.name }
func (f *failingTestTool) Description() string               { return "failing test tool" }
func (f *failingTestTool) Schema() any                       { return map[string]any{"type": "object"} }
func (f *failingTestTool) Capabilities() tools.CapabilitySet { return 0 }
func (f *failingTestTool) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	if f.rawError {
		return nil, f.err
	}
	return tools.BuildToolResult(false, f.err.Error(), nil), nil
}

func TestToolErrorResilience_EncapsulatesFailureAsRecoverableObservation(t *testing.T) {
	root := t.TempDir()
	store, err := state.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.CloseWorkspace(root) })

	registry := tools.NewRegistry()
	netErr := errors.New(`search "test": Post "https://html.duckduckgo.com/html/": destination resolves to a non-public IP address`)
	if err := registry.Register(&failingTestTool{name: "web_search", err: netErr}); err != nil {
		t.Fatal(err)
	}

	agent := &Agent{workspace: root, toolManager: tools.NewManager(registry), transcript: newDurableMemory(store)}
	session := &Session{ID: "sess-resilience", Name: "Resilience Session"}
	if err := session.Save(root); err != nil {
		t.Fatal(err)
	}

	ctx := tools.WithLifecycleRecorder(tools.WithWorkspace(context.Background(), root), &stateRecorder{store: store, root: root, sessionID: session.ID})
	call := models.ToolCall{ID: "call_web_search_fail", Name: "web_search", Arguments: json.RawMessage(`{"query":"test"}`)}

	summary := agent.executeAll(ctx, session, []models.ToolCall{call}, ToolExecutionOptions{TaskID: "task-resilience"})

	// Tool failure must be classified as recoverable so the agent loop continues and LLM can respond
	if summary.Outcome != tools.ToolOutcomeRecoverable {
		t.Fatalf("expected outcome ToolOutcomeRecoverable, got: %v (err=%v)", summary.Outcome, summary.Err)
	}
	if len(summary.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(summary.Results))
	}
	res := summary.Results[0]
	if res.Success {
		t.Fatal("expected tool execution to report success=false")
	}
	if res.CallID != "call_web_search_fail" {
		t.Fatalf("call ID = %q, want call_web_search_fail", res.CallID)
	}

	// Verify the observation contains structured JSON for the model context
	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Output), &payload); err != nil {
		t.Fatalf("expected output to be valid JSON payload for model, got: %s (err: %v)", res.Output, err)
	}
	if payload["success"] != false {
		t.Fatalf("expected payload success=false, got: %#v", payload["success"])
	}
	if !strings.Contains(res.Output, "destination resolves to a non-public IP address") {
		t.Fatalf("expected observation output to mention the failure reason, got: %s", res.Output)
	}

	// Verify transcript received the tool result message
	messages, err := agent.ReadAllTranscript(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range messages {
		if msg.Role == models.RoleTool && msg.ToolCallID == "call_web_search_fail" {
			found = true
			if msg.ToolName != "web_search" {
				t.Errorf("msg.ToolName = %q, want web_search", msg.ToolName)
			}
			if !strings.Contains(msg.Content, "destination resolves to a non-public IP address") {
				t.Errorf("msg.Content missing error text: %s", msg.Content)
			}
		}
	}
	if !found {
		t.Fatal("expected role: tool message in transcript for model consumption")
	}
}

func TestToolErrorResilience_RawExecutionErrorStaysRecoverable(t *testing.T) {
	root := t.TempDir()
	store, err := state.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.CloseWorkspace(root) })

	// The tool returns (nil, err): the manager must encapsulate the raw
	// execution error into the observation instead of aborting the turn.
	registry := tools.NewRegistry()
	execErr := errors.New("connection reset by peer")
	if err := registry.Register(&failingTestTool{name: "web_fetch", err: execErr, rawError: true}); err != nil {
		t.Fatal(err)
	}

	agent := &Agent{workspace: root, toolManager: tools.NewManager(registry), transcript: newDurableMemory(store)}
	session := &Session{ID: "sess-resilience-raw", Name: "Resilience Raw Session"}
	if err := session.Save(root); err != nil {
		t.Fatal(err)
	}

	ctx := tools.WithLifecycleRecorder(tools.WithWorkspace(context.Background(), root), &stateRecorder{store: store, root: root, sessionID: session.ID})
	call := models.ToolCall{ID: "call_web_fetch_fail", Name: "web_fetch", Arguments: json.RawMessage(`{"url":"https://example.com"}`)}

	summary := agent.executeAll(ctx, session, []models.ToolCall{call}, ToolExecutionOptions{TaskID: "task-resilience-raw"})

	if summary.Outcome != tools.ToolOutcomeRecoverable {
		t.Fatalf("expected raw execution error to classify as recoverable, got: %v (err=%v)", summary.Outcome, summary.Err)
	}
	if len(summary.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(summary.Results))
	}
	res := summary.Results[0]
	if res.Success || res.Err != nil {
		t.Fatalf("expected encapsulated failure without propagated error, got success=%v err=%v", res.Success, res.Err)
	}
	if !strings.Contains(res.Output, "connection reset by peer") {
		t.Fatalf("expected observation output to carry the error text, got: %s", res.Output)
	}

	messages, err := agent.ReadAllTranscript(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range messages {
		if msg.Role == models.RoleTool && msg.ToolCallID == "call_web_fetch_fail" {
			found = true
			if !strings.Contains(msg.Content, "connection reset by peer") {
				t.Errorf("msg.Content missing error text: %s", msg.Content)
			}
		}
	}
	if !found {
		t.Fatal("expected role: tool message in transcript for model consumption")
	}
}
