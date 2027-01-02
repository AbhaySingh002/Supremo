package commands

import (
	"reflect"
	"testing"
)

func TestRegistryPreservesCommandSurface(t *testing.T) {
	want := []string{
		"/activity", "/approve", "/auth", "/batman", "/browser", "/btw", "/cancel", "/changes", "/clear", "/config", "/context", "/copy", "/debug", "/delete-session", "/deny", "/diff", "/doctor", "/dry-run", "/endpoint", "/exit", "/export", "/find", "/help", "/init", "/krypton", "/mode", "/model", "/models", "/new", "/plan", "/provider", "/quiet", "/rename-session", "/reset", "/resume", "/session", "/strict", "/superman", "/tasks", "/tools", "/trust", "/usage", "/ux",
	}
	items := NewRegistry().List()
	got := make([]string, len(items))
	for index, item := range items {
		got[index] = item.Name
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v", got)
	}
}

func TestRegistryParsesCanonicalIntents(t *testing.T) {
	tests := []struct {
		input string
		kind  Kind
		value string
	}{
		{"hello", "", ""},
		{"/debug", Doctor, ""},
		{"/doctor", Doctor, ""},
		{"/plan inspect state", Plan, ""},
		{"/strict", ApprovalMode, "strict"},
		{"/batman", ApprovalMode, "batman"},
		{"/superman", ApprovalMode, "superman"},
		{"/session switch abc", Session, ""},
		{"/resume", Session, ""},
		{"/trust", Trust, ""},
		{"/trust allow", Trust, ""},
	}
	registry := NewRegistry()
	for _, test := range tests {
		intent, handled, err := registry.Parse(test.input)
		if err != nil {
			t.Fatalf("Parse(%q): %v", test.input, err)
		}
		if test.kind == "" {
			if handled {
				t.Fatalf("Parse(%q) handled plain input", test.input)
			}
			continue
		}
		if !handled || intent.Kind != test.kind || intent.Value != test.value {
			t.Fatalf("Parse(%q) = %#v, %t", test.input, intent, handled)
		}
	}
}

func TestRegistryRejectsInvalidArguments(t *testing.T) {
	for _, input := range []string{"/auth visible-key", "/diff now", "/context nope", "/providers", "/unknown", "/trust invalid"} {
		if _, handled, err := NewRegistry().Parse(input); !handled || err == nil {
			t.Fatalf("Parse(%q) = handled %t, err %v", input, handled, err)
		}
	}
}

func TestRegistryParsesQuotedArguments(t *testing.T) {
	registry := NewRegistry()
	intent, handled, err := registry.Parse(`/rename-session "Feature Architecture"`)
	if err != nil || !handled {
		t.Fatalf("Parse failed: handled=%t err=%v", handled, err)
	}
	if len(intent.Args) != 1 || intent.Args[0] != "Feature Architecture" {
		t.Fatalf("expected single quoted arg, got %v", intent.Args)
	}

	intent, handled, err = registry.Parse(`/plan "refactor cache" secondary`)
	if err != nil || !handled {
		t.Fatalf("Parse failed: handled=%t err=%v", handled, err)
	}
	if len(intent.Args) != 2 || intent.Args[0] != "refactor cache" || intent.Args[1] != "secondary" {
		t.Fatalf("expected parsed quoted args, got %v", intent.Args)
	}
}
