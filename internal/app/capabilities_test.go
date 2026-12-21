package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/parser/models"
	"github.com/AbhaySingh002/supremo/internal/runtime"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// The hooks as wired in production must vet shell commands in a Plan Mode
// (research-only) step. A previous guard read a field that is never stored
// and so allowed every command.
func TestRuntimeHooksVetCommandsDuringPlanResearch(t *testing.T) {
	hooks := newRuntimeHooks(t.TempDir())
	run := func(ctx context.Context, command string, args ...string) runtime.BeforeToolDecision {
		t.Helper()
		input, _ := json.Marshal(map[string]any{"command": command, "args": args})
		decision, err := hooks.RunBeforeTool(runtime.BeforeToolEvent{
			Context:    ctx,
			SessionID:  "session",
			Call:       models.ToolCall{Name: "execute_command", Arguments: input},
			Descriptor: tools.ToolDescriptor{Name: "execute_command"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return decision
	}
	plan := tools.WithResearchOnly(context.Background())

	if decision := run(plan, "rm", "-rf", "internal"); decision.Result == nil || decision.Result.Status != tools.ToolStatusDenied {
		t.Fatalf("rm -rf was not denied during plan research: %+v", decision.Result)
	}
	if decision := run(plan, "grep", "-rn", "foo", "."); decision.Result != nil {
		t.Fatalf("grep was denied during plan research: %+v", decision.Result)
	}
	if decision := run(context.Background(), "rm", "-rf", "internal"); decision.Result != nil {
		t.Fatalf("the plan guard must not act outside plan research: %+v", decision.Result)
	}
}
