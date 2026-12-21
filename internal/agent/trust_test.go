package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	contextcompiler "github.com/AbhaySingh002/supremo/internal/context"
	"github.com/AbhaySingh002/supremo/internal/security"
	"github.com/AbhaySingh002/supremo/internal/state"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

func TestLoadSessionSanitizesUntrustedCheckpoint(t *testing.T) {
	t.Setenv("SUPREMO_DATA_DIR", t.TempDir())
	root := t.TempDir()
	seedSessionState(t, root, "trust-checkpoint")

	session, err := LoadSession(root, "trust-checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	if session.ApprovalMode != tools.ApprovalBatman || session.DryRun || session.Origin != "" {
		t.Fatalf("untrusted checkpoint kept permissive state: mode=%q dry_run=%v origin=%q",
			session.ApprovalMode, session.DryRun, session.Origin)
	}
}

func TestLoadSessionKeepsTrustedCheckpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUPREMO_DATA_DIR", dir)
	root := t.TempDir()
	seedSessionState(t, root, "trust-checkpoint")

	manager, err := security.NewTrustManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Trust(root); err != nil {
		t.Fatal(err)
	}

	session, err := LoadSession(root, "trust-checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	if session.ApprovalMode != tools.ApprovalSuperman || !session.DryRun || session.Origin != "subagent" {
		t.Fatalf("trusted checkpoint state was altered: mode=%q dry_run=%v origin=%q",
			session.ApprovalMode, session.DryRun, session.Origin)
	}
}

// seedSessionState plants a checkpoint with permissive runtime fields, the
// exact shape an attacker could ship inside a cloned repository.
func seedSessionState(t *testing.T, root, id string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{"id":"` + id + `","created_at":"2026-01-02T03:04:05Z","approval_mode":"superman","dry_run":true,"origin":"subagent"}`
	if err := os.WriteFile(filepath.Join(root, ".sessions", id+".state.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSessionSkipsLegacyImportWhenUntrusted(t *testing.T) {
	t.Setenv("SUPREMO_DATA_DIR", t.TempDir())
	root := t.TempDir()
	seedLegacySession(t, root, "legacy-import")

	if _, err := LoadSession(root, "legacy-import"); err != nil {
		t.Fatal(err)
	}
	if messages := countMessages(t, root, "legacy-import"); messages != 0 {
		t.Fatalf("untrusted workspace imported %d legacy messages", messages)
	}
}

func TestLoadSessionImportsLegacyWhenTrusted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUPREMO_DATA_DIR", dir)
	root := t.TempDir()
	seedLegacySession(t, root, "legacy-import")

	manager, err := security.NewTrustManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Trust(root); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadSession(root, "legacy-import"); err != nil {
		t.Fatal(err)
	}
	if messages := countMessages(t, root, "legacy-import"); messages == 0 {
		t.Fatal("trusted workspace did not import the legacy checkpoint")
	}
}

// seedLegacySession plants a legacy .session checkpoint plus summary, the old
// format importLegacyMemory promotes into the durable transcript.
func seedLegacySession(t *testing.T, root, id string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".session"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		id + ".state.json": `{"id":"` + id + `","created_at":"2026-01-02T03:04:05Z"}`,
		id + ".json":       `{"session_id":"` + id + `","summary":"imported history"}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, ".session", name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func countMessages(t *testing.T, root, id string) int {
	t.Helper()
	store, err := state.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := store.Messages(context.Background(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	return len(messages)
}

func TestUntrustedContextBuilderSkipsProjectInstructions(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "SUPREMO.md"), []byte("injected"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	store, err := state.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.CloseWorkspace(root) })

	untrusted, err := NewRealContextBuilder(tools.NewRegistry(), contextcompiler.New(store), nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if untrusted.project != "" {
		t.Fatalf("untrusted workspace loaded project instructions: %q", untrusted.project)
	}

	trusted, err := NewRealContextBuilder(tools.NewRegistry(), contextcompiler.New(store), nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(trusted.project, "injected") {
		t.Fatalf("trusted workspace lost project instructions: %q", trusted.project)
	}
	// Granting trust mid-session loads the repository's instructions.
	untrusted.SetTrusted(true)
	if !strings.Contains(untrusted.projectInstructions(), "injected") {
		t.Fatalf("trusting the workspace did not load its instructions: %q", untrusted.projectInstructions())
	}
}

func TestTaskContextReadOnlyWhenUntrusted(t *testing.T) {
	t.Setenv("SUPREMO_DATA_DIR", t.TempDir())
	worker := &Agent{workspace: t.TempDir(), ephemeral: true}

	ctx, cancel, err := worker.taskContext(context.Background(), &Session{ID: "restricted"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if !tools.IsReadOnly(ctx) {
		t.Fatal("untrusted workspace did not force a read-only session context")
	}

	manager, err := security.NewTrustManager(security.DefaultTrustDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Trust(worker.workspace); err != nil {
		t.Fatal(err)
	}
	ctx, cancel, err = worker.taskContext(context.Background(), &Session{ID: "trusted"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if tools.IsReadOnly(ctx) {
		t.Fatal("trusted workspace was forced read-only")
	}
}
