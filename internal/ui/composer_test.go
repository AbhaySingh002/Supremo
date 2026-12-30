package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

func TestCursorSitsInTheComposer(t *testing.T) {
	for _, size := range [][2]int{{44, 14}, {80, 24}, {194, 49}} {
		u := newUITest(t, size[0], size[1])
		for i := 0; i < 3; i++ {
			u.m.appendEntry(entryThought, "x")
			u.m.entries[len(u.m.entries)-1].streaming = true
		}
		u.send(nil)
		for _, plan := range []bool{false, true} {
			u.m.setPlanDraft(plan)
			u.key("fix 你")
			cursor := u.m.View().Cursor
			if cursor == nil {
				t.Fatalf("%v: no cursor", size)
			}
			line := strings.Split(u.view(), "\n")[cursor.Y]
			if before, after := ansi.Cut(line, 0, cursor.X), ansi.Cut(line, cursor.X, size[0]); !strings.HasSuffix(before, "fix 你") || strings.Trim(after, " │") != "" {
				t.Fatalf("%v plan=%t: cursor at %d,%d on %q", size, plan, cursor.X, cursor.Y, line)
			}
		}
		u.send(tea.BlurMsg{})
		if u.m.View().Cursor != nil {
			t.Fatal("an unfocused terminal should not show the cursor")
		}
	}
}

func TestComposerGrowsAndScrolls(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.key("line 1")
	for i, press := range []tea.KeyPressMsg{{Code: tea.KeyEnter, Mod: tea.ModShift}, {Code: tea.KeyEnter, Mod: tea.ModAlt}, {Code: tea.KeyEnter, Mod: tea.ModCtrl}, {Code: 'j', Mod: tea.ModCtrl}} {
		u.send(press)
		if got := u.m.input.Height(); got != i+2 {
			t.Fatalf("height after %s = %d, want %d", press, got, i+2)
		}
	}
	for range 6 {
		u.key("ctrl+j")
	}
	if u.m.input.Height() != u.m.maxComposerRows() || u.m.inputOffset == 0 {
		t.Fatalf("composer height=%d offset=%d", u.m.input.Height(), u.m.inputOffset)
	}
	u.want("status line", u.view(), "line 11 of 11")
	u.key("ctrl+c")
	u.key("continued\\")
	u.key("enter")
	if u.m.input.Value() != "continued\n" || u.m.active != nil {
		t.Fatalf("backslash enter = %q", u.m.input.Value())
	}
}

func TestPasteIsOneEditWithoutControlCharacters(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.send(tea.PasteMsg{Content: "/not a command\r\n\x1b[31msecond\x1b[0m\ttab"})
	if got := u.m.input.Value(); !strings.HasPrefix(got, "/not a command\nsecond") || strings.Contains(got, "\x1b") {
		t.Fatalf("pasted %q", got)
	}
	if u.m.active != nil || u.m.paletteOpen {
		t.Fatal("pasting must not run or complete anything")
	}
}

func TestSecretsNeverReachComposerOrHistory(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.m.providers = []api.Provider{{ID: "openai", Name: "OpenAI"}}
	u.m.provider = "openai"
	u.m.input.SetValue("/auth super-secret")
	u.key("enter")
	if u.m.surface != surfaceCredential {
		t.Fatal("/auth did not open the credential form")
	}
	u.send(tea.PasteMsg{Content: "sk-pasted"})
	if u.m.credential.key.Value() != "sk-pasted" || u.m.input.Value() != "" {
		t.Fatalf("paste went to the wrong field: key=%q composer=%q", u.m.credential.key.Value(), u.m.input.Value())
	}
	u.reject("everything shown", u.view()+u.chat()+strings.Join(u.m.inputHistory, ""), "super-secret", "sk-pasted")
	u.key("ctrl+c")
	if u.m.surface != surfaceNone || u.m.credential != nil {
		t.Fatal("ctrl+c should close the form")
	}
}

func TestCommandMenu(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.key("/resu")
	u.want("menu", u.view(), "❯ /resume", "Pick up an earlier chat")
	u.key("tab")
	if u.m.input.Value() != "/resume " || u.m.paletteOpen {
		t.Fatalf("tab completed to %q", u.m.input.Value())
	}
	u.key("ctrl+c")
	u.key("/")
	u.key("esc")
	if u.m.paletteOpen || u.m.input.Value() != "/" {
		t.Fatal("esc should close the menu and keep the text")
	}
}

func TestPromptHistory(t *testing.T) {
	u := newUITest(t, 80, 24)
	for _, prompt := range []string{"alpha one", "beta two", "alpha three", "/help"} {
		u.m.rememberInput(prompt)
	}
	u.key("draft")
	u.key("up")
	u.key("up")
	if got := u.m.input.Value(); got != "beta two" {
		t.Fatalf("history = %q", got)
	}
	u.key("down")
	u.key("down")
	if got := u.m.input.Value(); got != "draft" {
		t.Fatalf("draft lost: %q", got)
	}
	u.key("ctrl+c")
	u.key("alpha")
	u.key("ctrl+r")
	u.key("ctrl+r")
	if got := u.m.input.Value(); got != "alpha one" {
		t.Fatalf("search = %q", got)
	}
	u.key("ctrl+r")
	u.want("status line", u.view(), "No earlier matching")
}

func TestKryptonNeedsTheExactWord(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.m.input.SetValue("/krypton")
	u.key("enter")
	u.key("KRYP")
	u.key("enter")
	u.want("dialog", u.view(), "exactly")
	u.key("esc")
	if u.m.surface != surfaceNone || u.m.quitting {
		t.Fatal("esc should cancel")
	}
}
