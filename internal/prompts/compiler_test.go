package prompts

import (
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/protocol"
)

func TestProductionProfilesCompileWithoutResponseEnvelope(t *testing.T) {
	for _, profile := range []protocol.Profile{protocol.Conversational, protocol.Execution, protocol.SideAnswer} {
		compiled, err := Compile(profile)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"final_answer", "need_context", "need_tool", "Response Protocol", "one JSON object"} {
			if strings.Contains(compiled.Control, forbidden) {
				t.Fatalf("%s still contains %q", profile, forbidden)
			}
		}
	}
}

// Models judge dates against their training cutoff unless told to search, so
// every profile must carry the current-information rule.
func TestProfilesRequireSearchForCurrentInformation(t *testing.T) {
	for _, profile := range []protocol.Profile{protocol.Conversational, protocol.Execution} {
		compiled, err := Compile(profile)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{"## Current information", "search the web", "never the future"} {
			if !strings.Contains(compiled.Control, required) {
				t.Fatalf("%s control missing %q", profile, required)
			}
		}
	}
}

func TestPlanModePolicyContainsCoreRules(t *testing.T) {
	for _, required := range []string{"Plan Mode", "ask_user_question", "exit_plan_mode", "Do not implement"} {
		if !strings.Contains(PlanModePolicy, required) {
			t.Fatalf("PlanModePolicy missing %q", required)
		}
	}
}

// Templates are static text: tool existence comes from the registry-driven
// inventory, and tool guidance lives in each tool's schema description. A
// hardcoded name here would teach the model about a tool it may not have.
func TestTemplatesCarryNoToolNames(t *testing.T) {
	for _, name := range []string{"templates/system.md", "templates/tools.md", "templates/swe.md"} {
		content, err := templateFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range []string{"execute_command", "ask_user_question", "todo_write", "web_search", "web_fetch", "replace_in_file", "write_file"} {
			if strings.Contains(string(content), tool) {
				t.Fatalf("%s hardcodes tool name %q; guidance belongs in the tool description", name, tool)
			}
		}
	}
}

// Orders to narrate every step, and to keep going by default, made the model
// spend steps and tokens on work nobody asked for.
func TestPromptAsksForTheCheapestReliablePath(t *testing.T) {
	compiled, err := Compile(protocol.Execution)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"cheapest path", "already reported is final", "Stay on the task", "Finish when the outcome is reached", "Lead with the answer"} {
		if !strings.Contains(compiled.Control, required) {
			t.Errorf("prompt is missing %q", required)
		}
	}
	for _, forbidden := range []string{"always output exactly one", "comprehensive final answer"} {
		if strings.Contains(compiled.Control, forbidden) {
			t.Errorf("prompt still demands %q", forbidden)
		}
	}
}
