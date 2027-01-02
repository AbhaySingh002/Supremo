package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/security"
)

func TestWorkspaceStatusUsesPrivateGitInspection(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	root := t.TempDir()
	if output, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SUPREMO_DATA_DIR", t.TempDir())
	status, err := (&Service{workspace: root}).WorkspaceStatus(context.Background())
	if err != nil || status.Git {
		t.Fatalf("git ran in a folder that is not trusted: %#v, %v", status, err)
	}
	trust, err := security.NewTrustManager(security.DefaultTrustDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := trust.Trust(root); err != nil {
		t.Fatal(err)
	}
	// A program named in the repository's own settings must not start.
	proof := filepath.Join(t.TempDir(), "started")
	if output, err := exec.Command("git", "-C", root, "config", "core.fsmonitor", "touch "+proof+" #").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, output)
	}
	status, err = (&Service{workspace: root}).WorkspaceStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(proof); err == nil {
		t.Fatal("git started a program that the repository names")
	}
	if !status.Git || !status.Ready || status.Changed != 1 || status.Error != "" {
		t.Fatalf("workspace status = %#v", status)
	}

	plain := t.TempDir()
	if err := trust.Trust(plain); err != nil {
		t.Fatal(err)
	}
	notGit, err := (&Service{workspace: plain}).WorkspaceStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if notGit.Git || notGit.Ready || notGit.Error != "not a git workspace" {
		t.Fatalf("non-git status = %#v", notGit)
	}
}

func TestWorkspaceChangedCountMatchesPorcelainStates(t *testing.T) {
	if got := workspaceChangedCount(" M working\nM  staged\nMM both\n?? untracked\n"); got != 5 {
		t.Fatalf("changed = %d", got)
	}
}
