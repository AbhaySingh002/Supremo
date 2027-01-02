package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// asks reports whether a call waits for the user, and answers it.
func asks(t *testing.T, manager *Manager, ctx context.Context, name string, input map[string]any, answer ApprovalResolution) bool {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = manager.Execute(ctx, name, input) }()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-done:
			return false
		case <-deadline:
			t.Fatal("the call neither ran nor asked")
		case <-time.After(time.Millisecond):
			if manager.ResolveApproval("", answer) == nil {
				<-done
				return true
			}
		}
	}
}

func reachTestManager(t *testing.T) (*Manager, context.Context) {
	t.Helper()
	registry := NewRegistry()
	for _, entry := range []struct {
		name     string
		approval bool
	}{{"execute_command", true}, {"read_file", false}, {"web_fetch", false}, {"write_file", true}} {
		if err := registry.Register(&managerTestTool{name: entry.name}, ToolMetadata{CanonicalName: entry.name, Family: "test", Access: ToolAccessRead, RequiresApproval: entry.approval}); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	for _, file := range []string{".env", "main.go"} {
		if err := os.WriteFile(filepath.Join(root, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return NewManager(registry), WithWorkspace(context.Background(), root)
}

func TestPrivateFilesAndNewSitesAsk(t *testing.T) {
	manager, ctx := reachTestManager(t)
	outside := filepath.Join(t.TempDir(), "notes")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	manager.KnowPages("see https://example.com/docs.")
	manager.knowResults(map[string]any{"results": []any{map[string]any{"url": "https://found.example/?a=1&b=2"}}})
	for _, tc := range []struct {
		tool  string
		input map[string]any
		want  bool
	}{
		{"execute_command", map[string]any{"command": "cat main.go"}, false},
		{"execute_command", map[string]any{"command": "cat .env"}, true},
		{"execute_command", map[string]any{"command": "cat " + outside}, true},
		{"read_file", map[string]any{"path": "main.go"}, false},
		{"read_file", map[string]any{"path": ".env"}, true},
		{"web_fetch", map[string]any{"url": "https://example.com/docs/"}, false},
		{"web_fetch", map[string]any{"url": "https://found.example/?a=1&b=2"}, false},
		{"web_fetch", map[string]any{"url": "https://example.com/?d=secret"}, true},
	} {
		if got := asks(t, manager, WithApprovalMode(ctx, ApprovalBatman), tc.tool, tc.input, ApprovalResolution{Decision: "denied"}); got != tc.want {
			t.Errorf("%s %v asked: %t, want %t", tc.tool, tc.input, got, tc.want)
		}
	}
	oneShot := WithDryRun(WithApprovalMode(ctx, ApprovalSuperman), true)
	if result, err := manager.Execute(oneShot, "web_fetch", map[string]any{"url": "https://other.example"}); err != nil || result.Status != ToolStatusDenied {
		t.Fatalf("a run with nobody to ask opened a new site: %#v, %v", result, err)
	}
}

func TestAllowForTheSessionCoversOnlyItsKind(t *testing.T) {
	manager, ctx := reachTestManager(t)
	ctx = WithApprovalMode(ctx, ApprovalStrict)
	command := func(line string) map[string]any { return map[string]any{"command": line} }
	for _, tc := range []struct {
		tool  string
		input map[string]any
		want  bool
	}{
		{"execute_command", command("go test ./a"), true},
		{"execute_command", command("go test ./b"), false},
		{"execute_command", command("go test ./b && rm x"), true},
		{"execute_command", command("go generate ./b"), true},
		{"execute_command", command("npm run lint"), true},
		{"execute_command", command("npm run deploy"), true},
		{"execute_command", command("rm a"), true},
		{"execute_command", command("rm a"), false},
		{"execute_command", command("rm b"), true},
		{"write_file", map[string]any{"path": "a"}, true},
		{"write_file", map[string]any{"path": "b"}, false},
		{"web_fetch", map[string]any{"url": "https://example.com/a"}, true},
		{"web_fetch", map[string]any{"url": "https://example.com/b"}, false},
		{"web_fetch", map[string]any{"url": "https://evil.example/b"}, true},
	} {
		if got := asks(t, manager, ctx, tc.tool, tc.input, ApprovalResolution{Decision: "approved", ForSession: true}); got != tc.want {
			t.Errorf("%s %v asked: %t, want %t", tc.tool, tc.input, got, tc.want)
		}
	}
	if asks(t, manager, ctx, "execute_command", command("make all"), ApprovalResolution{Decision: "approved"}); !asks(t, manager, ctx, "execute_command", command("make all"), ApprovalResolution{Decision: "approved"}) {
		t.Error("allowing once was remembered")
	}
}
