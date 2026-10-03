package security

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestTrustManagerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	workspace := t.TempDir()

	manager, err := NewTrustManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if manager.IsTrusted(workspace) {
		t.Fatal("fresh store reports the workspace as trusted")
	}
	if err := manager.Trust(workspace); err != nil {
		t.Fatal(err)
	}
	if !manager.IsTrusted(workspace) {
		t.Fatal("trusted workspace not reported as trusted")
	}

	reloaded, err := NewTrustManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.IsTrusted(workspace) {
		t.Fatal("trust decision did not persist")
	}
	if err := reloaded.Distrust(workspace); err != nil {
		t.Fatal(err)
	}
	if reloaded.IsTrusted(workspace) {
		t.Fatal("distrusted workspace still trusted")
	}
	again, err := NewTrustManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.IsTrusted(workspace) {
		t.Fatal("distrust decision did not persist")
	}
}

func TestTrustManagerMissingFileFailsClosed(t *testing.T) {
	manager, err := NewTrustManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if manager.IsTrusted(t.TempDir()) {
		t.Fatal("empty store reported a trusted workspace")
	}
}

func TestTrustManagerCorruptFileErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, trustFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewTrustManager(dir); err == nil {
		t.Fatal("corrupt trust file did not error; must fail closed")
	}
}

func TestTrustManagerCreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "trust")
	if _, err := NewTrustManager(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("trust directory not created: %v", err)
	}
}

func TestWorkspaceTrustContext(t *testing.T) {
	ctx := context.Background()
	if IsWorkspaceTrusted(ctx) {
		t.Fatal("absent trust decision must fail closed")
	}
	if !IsWorkspaceTrusted(WithWorkspaceTrust(ctx, true)) {
		t.Fatal("trusted decision lost")
	}
	if IsWorkspaceTrusted(WithWorkspaceTrust(ctx, false)) {
		t.Fatal("restricted decision lost")
	}
}

func TestPromptWorkspaceTrustNonTTY(t *testing.T) {
	t.Setenv("TERM", "dumb")
	trusted, err := PromptWorkspaceTrust(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if trusted {
		t.Fatal("non-interactive context must stay restricted")
	}
}

func TestTrustDialogKeys(t *testing.T) {
	// Enter alone takes the safe default (focused on Restricted Mode).
	dialog := newTrustDialog("/tmp/demo")
	if dialog.option != 1 {
		t.Fatalf("default focus must be Restricted Mode, got %d", dialog.option)
	}
	model, _ := dialog.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.(*trustDialog).trusted {
		t.Fatal("enter on the default focus must stay restricted")
	}

	// Moving to Trust Folder with Up or Down and committing enables full access.
	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if model.(*trustDialog).option != 0 {
		t.Fatalf("up must move focus to Trust Folder, got %d", model.(*trustDialog).option)
	}
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.(*trustDialog).trusted {
		t.Fatal("enter on Trust Folder must enable full access")
	}

	// Down from Option 1 wraps or toggles back to Option 0 in 2-option dialog.
	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.(*trustDialog).trusted {
		t.Fatal("down from Restricted Mode must navigate to Trust Folder")
	}

	// Number keys commit directly.
	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: '1', Text: "1"})
	if !model.(*trustDialog).trusted {
		t.Fatal("option 1 must enable full access")
	}

	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if model.(*trustDialog).trusted {
		t.Fatal("option 2 must stay restricted")
	}

	// Esc stays restricted and persists nothing.
	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.(*trustDialog).trusted || model.(*trustDialog).canceled {
		t.Fatal("esc must stay restricted and not cancel startup")
	}

	// Ctrl+C cancels startup.
	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !model.(*trustDialog).canceled {
		t.Fatal("ctrl+c must mark dialog canceled")
	}

	dialog = newTrustDialog("/tmp/demo")
	model, _ = dialog.Update(tea.InterruptMsg{})
	if !model.(*trustDialog).canceled {
		t.Fatal("InterruptMsg must mark dialog canceled")
	}
}

func TestTrustDialogViewRendersAndAligns(t *testing.T) {
	view := newTrustDialog("/tmp/demo-workspace").View()
	if !view.AltScreen {
		t.Fatal("trust dialog view must request AltScreen")
	}
	content := view.Content
	if !strings.Contains(content, "/tmp/demo-workspace") || !strings.Contains(content, "Supremo is opening a workspace you haven't trusted yet.") {
		t.Fatal("dialog is missing the workspace path or warning text")
	}
	if !strings.Contains(content, "SECURITY") || !strings.Contains(content, "Workspace Trust") {
		t.Fatal("dialog is missing the security badge or title")
	}
	if !strings.Contains(content, "Trust this folder") || !strings.Contains(content, "Continue in Restricted Mode") {
		t.Fatal("dialog is missing choice titles")
	}
	if !strings.Contains(content, "●") || !strings.Contains(content, "○") {
		t.Fatal("dialog must display radio indicators (● and ○)")
	}
	if !strings.Contains(content, "[1]") || !strings.Contains(content, "[2]") {
		t.Fatal("dialog must display option index brackets [1] and [2]")
	}

	width := -1
	for _, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lineWidth := lipgloss.Width(line)
		if width == -1 {
			width = lineWidth
			continue
		}
		if lineWidth != width {
			t.Fatalf("warning box is ragged (width %d after %d): %q", lineWidth, width, line)
		}
	}
}
