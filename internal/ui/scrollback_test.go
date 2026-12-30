package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

func TestInterfaceStaysOutOfTheTerminalsWay(t *testing.T) {
	u := newUITest(t, 100, 30)
	view := u.m.View()
	if view.AltScreen || view.MouseMode != tea.MouseModeNone || view.BackgroundColor != nil || view.ForegroundColor != nil {
		t.Fatalf("inline view takes over the terminal: %#v", view)
	}
	if view.ProgressBar != nil {
		t.Fatal("an idle session should not show a progress bar")
	}
	u.key("ctrl+o")
	if view := u.m.View(); !view.AltScreen || view.MouseMode != tea.MouseModeNone {
		t.Fatalf("transcript should use the alternate screen without capturing the mouse: %#v", view)
	}
	u.key("ctrl+o")
	if u.m.View().AltScreen {
		t.Fatal("ctrl+o should return to the inline view")
	}
}

func TestEntriesReachScrollbackOnceAndInOrder(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.m.appendEntry(entryUser, "check the code")
	u.startRun()
	u.think("consider the options")
	u.text("I'll read two files.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: "I'll read two files."})
	u.event(api.EventToolCall, api.ToolCall{Tool: "read_file", CallID: "a", Arguments: `{"path":"a.go"}`})
	u.event(api.EventToolCall, api.ToolCall{Tool: "read_file", CallID: "b", Arguments: `{"path":"b.go"}`})
	// The second call finishes first; it must wait for the first.
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "b", ToolName: "read_file", Content: "b.go"})
	u.reject("scrollback", u.printed(), "b.go", "a.go")
	u.want("live area", u.view(), "Read a.go", "Read b.go")
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "a", ToolName: "read_file", Content: "a.go"})
	u.text("All good.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: "All good."})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})

	got := u.printed()
	last := -1
	for _, part := range []string{"❯ check the code", "✻ Thought", "● I'll read two files.", "✓ Read a.go", "✓ Read b.go", "● All good."} {
		if n := strings.Count(got, part); n != 1 {
			t.Fatalf("%q printed %d times:\n%s", part, n, got)
		}
		if at := strings.Index(got, part); at < last {
			t.Fatalf("%q printed out of order:\n%s", part, got)
		} else {
			last = at
		}
	}
	u.reject("live area", u.view(), "All good", "Read a.go")
	u.want("rows of one step stack", got, "✓ Read a.go\n✓ Read b.go")
}

func TestStreamedAnswerPrintsEachBlockOnce(t *testing.T) {
	answer := "Intro paragraph.\n\n## Heading\n\n- one\n- two\n\n- three after a gap\n\n```go\nfunc a() {}\n\nfunc b() {}\n```\n\nClosing words."
	u := newUITest(t, 100, 40)
	u.startRun()
	for i := 0; i < len(answer); i += 3 {
		u.text(answer[i:min(len(answer), i+3)])
		if strings.HasSuffix(strings.TrimRight(u.printed(), "\n"), "func a() {}") {
			t.Fatal("a code block was split at a blank line")
		}
	}
	if !strings.Contains(u.printed(), "Intro paragraph.") {
		t.Fatal("finished blocks should reach the scrollback while the answer streams")
	}
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: answer})
	for _, part := range []string{"Intro paragraph.", "Heading", "one", "three after a gap", "func a()", "func b()", "Closing words."} {
		if n := strings.Count(u.printed(), part); n != 1 {
			t.Fatalf("%q printed %d times:\n%s", part, n, u.printed())
		}
	}
	if n := strings.Count(u.printed(), "●"); n != 1 {
		t.Fatalf("answer has %d markers, want 1:\n%s", n, u.printed())
	}
}

func TestStableMarkdownKeepsOpenBlocksWhole(t *testing.T) {
	for _, test := range []struct{ name, text, stable string }{
		{"empty", "", ""},
		{"one open paragraph", "hello\nworld", ""},
		{"blank line alone does not finish", "hello\n\n", ""},
		{"next paragraph finishes the first", "hello\n\nworld", "hello\n\n"},
		{"undecided partial line", "hello\n\n1.", ""},
		{"list continues after a gap", "- a\n\n- b\n\n  more", ""},
		{"numbered list continues", "1. a\n\n2. bbbb\n", ""},
		{"paragraph ends a list", "- a\n\nparagraph", "- a\n\n"},
		{"open fence", "intro\n\n```go\na\n\nb\n", "intro\n\n"},
		{"closed fence", "```go\na\n\nb\n```\n\nafter it", "```go\na\n\nb\n```\n\n"},
	} {
		if got := test.text[:stableMarkdown(test.text)]; got != test.stable {
			t.Errorf("%s: stable = %q, want %q", test.name, got, test.stable)
		}
	}
}

// Printing more rows than are free above the live area would push a copy of
// the composer into the scrollback.
func TestLiveAreaLeavesRoomForPrints(t *testing.T) {
	for _, size := range [][2]int{{20, 4}, {44, 10}, {60, 16}, {80, 24}, {130, 32}, {198, 53}} {
		u := newUITest(t, size[0], size[1])
		u.startRun()
		var code strings.Builder
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&code, "line %d %s\n", i, strings.Repeat("wide ", 30))
		}
		u.text("```\n" + code.String())
		for _, dialog := range []func(){
			func() {},
			func() {
				data, _ := json.Marshal(api.ApprovalRequestData{Tool: "execute_command", Arguments: json.RawMessage(`{"command":"ls"}`)})
				u.m.openInteraction(api.Interaction{ID: "i", Kind: "approval", Data: data})
			},
			func() { u.m.closeSurface(); u.m.openSurface(surfaceHelp) },
		} {
			dialog()
			lines := strings.Split(u.m.View().Content, "\n")
			if len(lines)+u.m.printRows() > size[1] {
				t.Fatalf("%dx%d: live area is %d rows and prints add %d", size[0], size[1], len(lines), u.m.printRows())
			}
			for _, line := range lines {
				if got := ansi.StringWidth(line); got > size[0] {
					t.Fatalf("%dx%d: line is %d cells: %q", size[0], size[1], got, ansi.Strip(line))
				}
			}
		}
	}
}

func TestPrintedLinesFitTheTerminal(t *testing.T) {
	u := newUITest(t, 50, 24)
	long := strings.Repeat("x", 180)
	u.m.appendEntry(entryUser, "你好 👋 "+long)
	u.m.appendEntry(entryAssistant, "```go\n\tif a {\n\t\t"+long+"\n\t}\n```\n\n| a | b |\n|---|---|\n| "+long+" | 1 |")
	u.m.appendEntry(entryError, long)
	entry := newToolEntry("local_shell", "", `{"command":"`+long+`"}`)
	finishTool(&entry, "completed", "\ttabbed\t"+long)
	u.m.addEntry(entry)
	u.send(nil)
	for _, line := range u.scrollback {
		if got := ansi.StringWidth(line); got >= 50 || strings.Contains(line, "\t") {
			t.Fatalf("printed line is %d cells or holds a tab: %q", got, ansi.Strip(line))
		}
		if plain := ansi.Strip(line); strings.TrimRight(plain, " ") != plain {
			t.Fatalf("printed line has trailing spaces: %q", plain)
		}
	}
}

func TestSessionReloadKeepsStreamedText(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.text("STREAMED PREFIX")
	u.send(snapshotRefreshMsg{snapshot: api.SessionSnapshot{Session: api.Session{ID: "chat", Name: "renamed", Revision: 7}}})
	u.want("live area", u.view(), "STREAMED PREFIX")
	if u.m.session.Name != "renamed" || u.m.session.Revision != 7 {
		t.Fatalf("reload did not update the session: %#v", u.m.session)
	}
}

func TestResyncPrintsOnlyWhatIsMissing(t *testing.T) {
	message := func(role, text string) api.Message {
		return api.Message{Role: role, Parts: []api.MessagePart{{Kind: "text", Text: text}}}
	}
	u := newUITest(t, 100, 30)
	u.m.appendEntry(entryUser, "first question")
	u.m.appendEntry(entryAssistant, "first answer")
	u.send(clientEventMsg{err: &api.Error{Code: api.CodeResyncRequired}})
	u.send(clientReadyMsg{epoch: u.m.sessionEpoch, snapshot: api.SessionSnapshot{Session: api.Session{ID: "chat"}, Messages: []api.Message{
		message("user", "first question"), message("assistant", "first answer"), message("user", "second question"), message("assistant", "second answer"),
	}}})
	for _, part := range []string{"first question", "first answer", "second question", "second answer"} {
		if n := strings.Count(u.printed(), part); n != 1 {
			t.Fatalf("%q printed %d times after a resync:\n%s", part, n, u.printed())
		}
	}
}

func TestResumedChatPrintsRecentHistoryAndKeepsTheRest(t *testing.T) {
	snapshot := benchSnapshot(150)
	u := newUITest(t, 100, 30)
	u.send(clientReadyMsg{snapshot: snapshot, initialize: api.InitializeResult{CredentialReady: true}})
	u.want("scrollback", u.printed(), "earlier entries", "question 149")
	u.reject("scrollback", u.printed(), "question 3 ")
	u.key("ctrl+o")
	if got := ansi.Strip(strings.Join(u.m.feedLines, "\n")); !strings.Contains(got, "question 0 ") {
		t.Fatal("the transcript should hold the whole chat")
	}
	u.key("ctrl+o")
	u.key("up")
	u.want("composer", u.m.input.Value(), "question 149")
}

func TestPrintsWaitForTheScreenToSwitchBack(t *testing.T) {
	step := func(m Model, msg tea.Msg) Model {
		updated, _ := m.Update(msg)
		return updated.(Model)
	}
	m := step(newUITest(t, 100, 30).m, releasePrintsMsg{}) // the initial resize
	m = step(m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	m.appendEntry(entryStatus, "arrived while reading")
	m = step(m, nil)
	if len(m.printQueue) != 0 || m.printing {
		t.Fatal("printed while the alternate screen was open")
	}
	m = step(m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if len(m.printQueue) == 0 || m.printing {
		t.Fatal("lines must wait until the main screen is back")
	}
	if m = step(m, releasePrintsMsg{}); len(m.printQueue) != 0 || !m.printing {
		t.Fatal("waiting lines were not printed")
	}
}

func TestFrameCostDoesNotGrowWithHistory(t *testing.T) {
	cost := func(turns int) float64 {
		m, _ := benchModel(turns)
		cursor := int64(10)
		root := startBenchRun(m, &cursor).(Model)
		root.printing = false
		return testing.AllocsPerRun(20, func() {
			updated, _ := root.Update(root.spinner.Tick())
			root = updated.(Model)
			_ = root.View()
		})
	}
	if short, long := cost(5), cost(200); long > short*1.5+50 {
		t.Fatalf("a frame costs %.0f allocations after 5 turns but %.0f after 200", short, long)
	}
}

func TestEscapeSequencesNeverLeakIntoText(t *testing.T) {
	for input, want := range map[string]string{
		"\x1b[31mred\x1b[0m ok":            "red ok",
		"\x1b]0;title\x07text":             "text",
		"\x1b]8;;http://x\x1b\\link":       "link",
		"bell\x07 \x9b31mc1 del\x7f":       "bell c1 del",
		"keep\ttabs\r\nand lines 你好 👨‍👩‍👧": "keep\ttabs\nand lines 你好 👨‍👩‍👧",
	} {
		if got := cleanText(input); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", input, got, want)
		}
	}
	if long := strings.Repeat("word ", 5000); cleanText(long) != long {
		t.Error("conversation text must not be truncated")
	}
}
