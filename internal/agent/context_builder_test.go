package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	contextcompiler "github.com/AbhaySingh002/supremo/internal/context"
	"github.com/AbhaySingh002/supremo/internal/protocol"
	"github.com/AbhaySingh002/supremo/internal/state"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

func TestRealContextBuilderRequiresCompiler(t *testing.T) {
	if _, err := NewRealContextBuilder(tools.NewRegistry(), nil, nil, true, ""); err == nil {
		t.Fatal("accepted an absent Context Compiler V2")
	}
}

// Every instruction file is loaded, labelled with its source, without
// duplicates; repository files require trust, the user's own file does not.
func TestLoadProjectInstructionsCombinesSources(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	for name, content := range map[string]string{"SUPREMO.md": "supremo rules", "AGENTS.md": "agents rules", "CLAUDE.md": "agents rules"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "SUPREMO.md"), []byte("personal rules"), 0600); err != nil {
		t.Fatal(err)
	}
	got := loadProjectInstructions(root, home, true)
	for _, want := range []string{"personal rules", "From SUPREMO.md:\nsupremo rules", "From AGENTS.md:\nagents rules"} {
		if !strings.Contains(got, want) {
			t.Fatalf("instructions missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "agents rules") != 1 || strings.Contains(got, "From CLAUDE.md") {
		t.Fatalf("duplicate content must be loaded once:\n%s", got)
	}
	if untrusted := loadProjectInstructions(root, home, false); untrusted != "From your personal instructions ("+filepath.Join(home, "SUPREMO.md")+"):\npersonal rules" {
		t.Fatalf("untrusted workspace must load only the personal file: %q", untrusted)
	}
}

func TestRealContextBuilderRecordsPromptCompilerMetadata(t *testing.T) {
	root := t.TempDir()
	store, err := state.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.CloseWorkspace(root) })
	session := &Session{ID: "prompt-session", Name: "Prompt"}
	if err := session.Save(root); err != nil {
		t.Fatal(err)
	}
	builder := &RealContextBuilder{registry: tools.NewRegistry(), compiler: contextcompiler.New(store), contextLimit: func() int { return 32768 }}
	prepared, err := builder.Prepare(context.Background(), ContextRequest{Session: session, Objective: "Plan safely", Mode: tools.ToolModeSide, Profile: protocol.Execution})
	if err != nil {
		t.Fatal(err)
	}
	prompt := prepared.Prompt
	if prompt.Metadata.Profile != string(protocol.Execution) || prompt.Metadata.ProtocolVersion != "" || len(prompt.Metadata.Templates) < 2 || len(prompt.Metadata.Sections) == 0 {
		t.Fatalf("prompt metadata = %#v", prompt.Metadata)
	}
	if strings.Contains(prompt.System, "Response Protocol") || strings.Contains(prompt.System, "final_answer") || strings.Contains(prompt.System, "<tool_call>") {
		t.Fatalf("assembled prompt still has a response envelope:\n%s", prompt.System)
	}
	if err := prepared.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	manifest, err := builder.compiler.LatestManifest(context.Background(), session.ID)
	if err != nil || manifest.Prompt.Profile != string(protocol.Execution) || len(manifest.Prompt.Templates) != len(prompt.Metadata.Templates) {
		t.Fatalf("manifest prompt metadata = %#v err=%v", manifest.Prompt, err)
	}
}

func TestContextToolModeUsesExecutionAndPlanProfiles(t *testing.T) {
	session := &Session{ID: "mode-session"}
	if got := contextToolMode(ContextRequest{Session: session, Profile: protocol.Execution}); got != tools.ToolModeExecution {
		t.Fatalf("execution mode = %q", got)
	}
	if got := contextToolMode(ContextRequest{Session: session}); got != tools.ToolModeNormal {
		t.Fatalf("default mode = %q", got)
	}
	if err := session.applyEvent(SessionEvent{Type: EventPlanMode, Data: map[string]any{"active": true}}); err != nil {
		t.Fatal(err)
	}
	if got := contextToolMode(ContextRequest{Session: session, Mode: tools.ToolModeNormal, Profile: protocol.Execution}); got != tools.ToolModePlanning {
		t.Fatalf("active plan mode = %q", got)
	}
}

func TestStepContextMakesPlanModeResearchOnly(t *testing.T) {
	session := &Session{ID: "plan-safety"}
	if err := session.applyEvent(SessionEvent{Type: EventPlanMode, Data: map[string]any{"active": true}}); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{workspace: t.TempDir(), ephemeral: true}
	ctx, cancel, err := agent.taskContext(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if tools.IsResearchOnly(ctx) {
		t.Fatal("Plan Mode must be evaluated per Step, not frozen for the full turn")
	}
	if !tools.IsResearchOnly(agent.stepContext(ctx, session)) {
		t.Fatal("plan step context is not research-only")
	}
}

func TestTodoReminderMarksStatus(t *testing.T) {
	got := renderTodoReminder([]TodoItem{{Content: "read code", Status: TodoCompleted}, {Content: "fix bug", Status: TodoInProgress}, {Content: "add test", Status: TodoPending}})
	for _, want := range []string{"- [x] read code", "- [~] fix bug", "- [ ] add test"} {
		if !strings.Contains(got, want) {
			t.Fatalf("todo reminder missing %q:\n%s", want, got)
		}
	}
	if renderTodoReminder(nil) != "" {
		t.Fatal("no todos means no reminder section")
	}
}
