package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

func TestBrowserCommandLine(t *testing.T) {
	for line, want := range map[string]string{
		"browser": "status", "browser install": "download", "browser download": "download", "browser setup": "setup", "browser on": "on", "browser update": "upgrade", "browser upgrade": "upgrade", "browser off": "off", "browser remove": "remove",
		"browser bug in the header": "", "browser compatibility": "", "fix browser": "",
	} {
		if got, ok := browserAction(strings.Fields(line)); got != want || ok != (want != "") {
			t.Errorf("supremo %s: action %q, %t", line, got, ok)
		}
	}
	manager := browser.New(t.TempDir())
	manager.Find = func() (string, error) { return "", os.ErrNotExist }
	var out bytes.Buffer
	for _, step := range []struct{ action, want string }{{"off", "Web access: off"}, {"on", "with the normal reader"}} {
		out.Reset()
		if err := manageBrowser(context.Background(), manager, step.action, &out, false); err != nil || !strings.Contains(out.String(), step.want) {
			t.Fatalf("%s: %v %q", step.action, err, out.String())
		}
	}
	if err := manager.Decline(); err != nil {
		t.Fatal(err)
	}
	if err := manageBrowser(context.Background(), manager, "setup", &out, false); err != nil {
		t.Fatalf("someone who answered was asked again: %v", err)
	}
	manager.GOOS = "plan9"
	if err := manageBrowser(context.Background(), manager, "download", &out, false); err == nil {
		t.Fatal("installing on an unsupported system succeeded")
	}
}

func TestInstallerQuestion(t *testing.T) {
	question := browserQuestion{choice: components.BrowserQuestion(false, "", 68_300_000), width: 100}
	question.choice.NoMouse = true
	view := ansi.Strip(question.View().Content)
	for _, want := range []string{"Add Obscura to Supremo?", "❯ 1. Yes, download it", "68 MB", "2. No, use the normal web reader"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "click ·") {
		t.Fatal("the installer cannot take clicks")
	}
	model, _ := question.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model, quit := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if picked := model.(browserQuestion).picked; picked != api.BrowserOff || quit == nil {
		t.Fatalf("picked %q", picked)
	}
}
