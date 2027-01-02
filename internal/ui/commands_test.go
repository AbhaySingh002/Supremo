package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/commands"
)

func (u *uiTest) command(input string) {
	u.Helper()
	u.m.input.SetValue(input)
	u.key("enter")
}

func longAnswer() string {
	var answer strings.Builder
	for i := range 60 {
		fmt.Fprintf(&answer, "line %02d\n\n", i)
	}
	return answer.String()
}

func TestSidePanelStandsBesideTheChat(t *testing.T) {
	u := newUITest(t, 150, 34)
	u.startRun()
	u.text("Working on it")
	u.command("/btw what is next?")
	u.want("while asking", u.view(), "Working on it", "│ By the way", "❯ what is next?", "Answering", "tab chat")
	u.text(" and still going")
	u.want("the chat goes on", u.view(), "Working on it and still going")
	u.send(sideAnswerMsg{question: "an older one", answer: "stale"})
	u.reject("a stale answer", u.view(), "stale")
	u.send(sideAnswerMsg{question: "what is next?", answer: longAnswer()})
	u.want("answer", u.view(), "line 00", " of 119", "Working on it")
	for range 30 {
		u.key("pgdown")
	}
	u.want("scrolled to the end", u.view(), "line 59", "❯ what is next?", "119 of 119")
	for _, row := range u.rows() {
		if got := ansi.StringWidth(row); got > 150 {
			t.Fatalf("a row is %d cells wide: %q", got, row)
		}
	}
	if rows := len(u.rows()); rows != 34 {
		t.Fatalf("%d rows on a 34 row screen", rows)
	}

	u.key("tab") // back to the chat; the answer stays in view
	u.m.input.SetValue("typed in the chat")
	u.want("both", u.view(), "typed in the chat", "line 59", "tab to ask here")
	u.key("tab")
	if u.m.surface != surfaceSideQuestion {
		t.Fatal("tab did not return to the panel")
	}
	u.key("esc")
	if u.m.side.open || u.m.active == nil || u.m.input.Value() != "typed in the chat" {
		t.Fatal("closing the panel stopped the run or lost the prompt")
	}
	u.reject("chat", u.chat(), "what is next?", "line 59")
	u.m.input.SetValue("")
	u.command("/btw")
	u.want("opened again", u.view(), "❯ what is next?", "line 00")
}

func TestSidePanelOnANarrowTerminal(t *testing.T) {
	u := newUITest(t, 80, 30)
	u.startRun()
	u.text("Working on it")
	u.command("/btw what is next?")
	u.send(sideAnswerMsg{question: "what is next?", answer: longAnswer()})
	u.want("stacked", u.view(), "Working on it", "By the way", "line 00", "enter ask · esc close")
	if rows := len(u.rows()); rows != 30 {
		t.Fatalf("%d rows on a 30 row screen", rows)
	}
	u.send(tea.WindowSizeMsg{Width: 150, Height: 34})
	u.want("made wider", u.view(), "│ By the way", "line 00", "tab chat")
	u.key("tab")
	u.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	u.reject("made narrow while typing in the chat", u.view(), "By the way")
}

func TestSidePanelTakesTheMouse(t *testing.T) {
	u := newUITest(t, 150, 34)
	u.command("/btw q")
	u.send(sideAnswerMsg{question: "q", answer: longAnswer()})
	u.send(tea.MouseWheelMsg{X: 130, Y: 15, Button: tea.MouseWheelDown})
	if u.m.side.scroll != wheelLines {
		t.Fatalf("the wheel over the panel moved it by %d", u.m.side.scroll)
	}
	u.send(tea.MouseWheelMsg{X: 10, Y: 15, Button: tea.MouseWheelDown})
	if u.m.side.scroll != wheelLines {
		t.Fatal("the wheel over the chat moved the panel")
	}
	u.send(tea.MouseClickMsg{X: 10, Y: 32, Button: tea.MouseLeft})
	if u.m.surface != surfaceNone || !u.m.side.open {
		t.Fatal("clicking the prompt did not move the keyboard there")
	}
	u.send(tea.MouseClickMsg{X: 130, Y: 15, Button: tea.MouseLeft})
	if u.m.surface != surfaceSideQuestion {
		t.Fatal("clicking the panel did not give it the keyboard")
	}
}

func TestCommandsDuringARunLeaveItAlone(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	run := u.m.active
	u.command("and then this")
	u.send(commandResultMsg{input: "/activity", session: u.m.session, output: "No recent tool activity."})
	if u.m.active != run || len(u.m.queue) != 1 {
		t.Fatal("a command result started the queued message during the run")
	}
	u.command("/tasks")
	u.want("chat", u.chat(), "Plan Mode is off.", "waiting to be read: and then this")
	u.command("/new")
	u.want("status line", u.view(), "/new has to wait for the current run")
	u.command("/side hello")
	u.want("status line", u.view(), "There is no command /side")
}

func TestACommandDoesNotSplitAStreamingAnswer(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.text("The answer is wo")
	u.command("/tasks")
	u.text("rking fine.")
	u.want("while streaming", u.chat(), "The answer is working fine.", "Plan Mode is off.")
	u.m.finishAnswer("The answer is working fine.")
	u.m.refresh()
	if chat := u.chat(); strings.Count(chat, "The answer is") != 1 || strings.Index(chat, "The answer") > strings.Index(chat, "/tasks") {
		t.Fatalf("the answer was split or repeated:\n%s", chat)
	}
}

func TestEnterRunsACommandThatNeedsNothingMore(t *testing.T) {
	u := newUITest(t, 100, 30)
	for _, letter := range strings.Split("/tas", "") {
		u.key(letter)
	}
	u.key("enter")
	u.want("chat", u.chat(), "❯ /tasks", "No checklist")
	for _, letter := range strings.Split("/rena", "") {
		u.key(letter)
	}
	u.key("enter")
	if got := u.m.input.Value(); got != "/rename-session " {
		t.Fatalf("a command that needs a name was sent or changed: %q", got)
	}
}

func TestCommandMistakesExplainThemselves(t *testing.T) {
	registry := commands.NewRegistry()
	for input, want := range map[string]string{
		"/endpoint":                "usage: /endpoint <url>",
		"/rename-session":          "usage: /rename-session <name>",
		"/clear now":               "usage: /clear",
		"/mode fast":               "usage: /mode [strict|batman|superman]",
		"/ux rewind off":           "usage: /ux [status|checklist on|off|retry on|off]",
		"/config embeddings a b c": "usage: /config [reload]",
		"/rewind":                  "unknown command /rewind",
	} {
		if _, _, err := registry.Parse(input); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", input, err, want)
		}
	}
	if _, _, err := registry.Parse("/context"); err != nil {
		t.Errorf("/context alone: %v", err)
	}
}

func TestExportNeverOverwritesAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "README.md")
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := api.SessionSnapshot{Messages: []api.Message{{Role: "user", Parts: []api.MessagePart{{Text: "hi"}}}}}
	text, err := exportSnapshot(snapshot, path)
	if data, _ := os.ReadFile(path); err != nil || string(data) != "mine" || !strings.Contains(text, "already exists") {
		t.Fatalf("%q, %v, file %q", text, err, data)
	}
	if text, err := exportSnapshot(snapshot, strings.TrimSuffix(path, "README.md")+"chat"); err != nil || !strings.Contains(text, "exported") {
		t.Fatalf("%q, %v", text, err)
	}
}
