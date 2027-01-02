package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

// longChat fills more than one screen with numbered messages.
func longChat(u *uiTest, messages int) {
	entries := make([]transcriptEntry, messages)
	for i := range entries {
		entries[i] = transcriptEntry{kind: entryAssistant, content: fmt.Sprintf("message %03d.", i)}
	}
	u.m.replaceTranscript(entries)
	u.send(nil)
}

func TestTheInterfaceFillsTheScreen(t *testing.T) {
	for _, size := range [][2]int{{20, 6}, {44, 14}, {80, 24}, {156, 60}} {
		u := newUITest(t, size[0], size[1])
		open := map[string]func(){
			"empty chat": func() {},
			"short chat": func() { longChat(u, 1) },
			"long chat":  func() { longChat(u, 100) },
			"running":    func() { u.startRun(); u.text("```\n" + strings.Repeat("wide ", 100)) },
			"help":       func() { u.m.openSurface(surfaceHelp) },
			"approval": func() {
				u.m.closeSurface()
				data, _ := json.Marshal(api.ApprovalRequestData{Tool: "execute_command", Arguments: json.RawMessage(`{"command":"ls"}`)})
				u.m.openInteraction(api.Interaction{ID: "i", Kind: "approval", Data: data})
			},
		}
		for _, name := range []string{"empty chat", "short chat", "long chat", "running", "help", "approval"} {
			open[name]()
			u.send(nil)
			view := u.m.View()
			if !view.AltScreen || view.MouseMode != tea.MouseModeCellMotion {
				t.Fatalf("%v %s: not a full-screen view", size, name)
			}
			rows := u.rows()
			if len(rows) != size[1] {
				t.Fatalf("%v %s: %d rows, want %d:\n%s", size, name, len(rows), size[1], u.view())
			}
			for _, row := range rows {
				if got := ansi.StringWidth(row); got > size[0] {
					t.Fatalf("%v %s: row is %d cells: %q", size, name, got, row)
				}
			}
			if name == "long chat" && size[1] > 10 && !strings.Contains(u.view(), "message 099.") {
				t.Fatalf("%v: the newest message is not shown:\n%s", size, u.view())
			}
		}
	}
}

func TestEntriesAppearOnceAndInOrder(t *testing.T) {
	u := newUITest(t, 100, 40)
	u.m.appendEntry(entryUser, "check the code")
	u.startRun()
	u.think("consider the options")
	u.text("I'll read two files.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: "I'll read two files."})
	u.event(api.EventToolCall, api.ToolCall{Tool: "read_file", CallID: "a", Arguments: `{"path":"a.go"}`})
	u.event(api.EventToolCall, api.ToolCall{Tool: "read_file", CallID: "b", Arguments: `{"path":"b.go"}`})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "b", ToolName: "read_file", Content: "b.go"})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "a", ToolName: "read_file", Content: "a.go"})
	u.text("All good.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: "All good."})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	last := -1
	for _, part := range []string{"❯ check the code", "● I'll read two files.", "✓ Read 2 files · a.go, b.go", "● All good."} {
		at := strings.Index(u.chat(), part)
		if strings.Count(u.chat(), part) != 1 || at < last {
			t.Fatalf("%q is missing, repeated, or out of order:\n%s", part, u.chat())
		}
		last = at
	}
}

// However an answer arrives, the pane must end up as if it had been rendered
// from scratch.
func TestStreamedAnswerMatchesAFreshRender(t *testing.T) {
	answer := "Intro paragraph.\n\n## Heading\n\n- one\n- two\n\n- three after a gap\n\n```go\nfunc a() {}\n\nfunc b() {}\n```\n\nClosing words."
	u := newUITest(t, 100, 40)
	u.startRun()
	for i := 0; i < len(answer); i += 3 {
		u.text(answer[i:min(len(answer), i+3)])
	}
	if len(u.m.feed.lines) == 0 {
		t.Fatal("finished blocks should be kept while the answer streams")
	}
	u.event(api.EventAssistantMessage, api.CompletedMessage{Role: "assistant", Content: answer})
	streamed := u.chat()
	u.m.resetFeed()
	u.send(nil)
	if fresh := u.chat(); streamed != fresh {
		t.Fatalf("streamed:\n%s\n\nfresh:\n%s", streamed, fresh)
	}
	if strings.Count(streamed, "●") != 1 {
		t.Fatalf("an answer needs one marker:\n%s", streamed)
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

func TestReadingOlderMessagesHoldsStillUntilYouReturn(t *testing.T) {
	u := newUITest(t, 100, 30)
	longChat(u, 300)
	if u.m.feed.first == 0 {
		t.Fatal("opening a long chat should not render all of it")
	}
	u.key("pgup")
	before := u.rows()[u.chatTop()]
	u.startRun()
	u.text("new output")
	if u.rows()[u.chatTop()] != before || strings.Contains(u.view(), "new output") {
		t.Fatalf("new output moved the page being read:\n%s", u.view())
	}
	u.want("screen", u.view(), "more line")
	u.m.endTask()
	u.key("esc")
	u.want("screen", u.view(), "new output")
	u.reject("screen", u.view(), "more line")

	u.key("home")
	u.want("oldest", u.view(), "message 000.")
	u.key("hello")
	u.want("typing keeps the place", u.view(), "message 000.", "hello")
	u.send(sizeMsg(70, 30))
	u.want("resizing keeps the place", u.view(), "message 000.")
	u.key("enter")
	u.want("sending returns to the end", u.view(), "❯ hello")

	// Scrolling back one notch at a time passes every message in order.
	for range 2000 {
		u.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	if got := strings.Count(u.chat(), "message "); got != 300 || !strings.HasPrefix(u.chat(), "● message 000.") {
		t.Fatalf("scrolling back rendered %d of 300 messages", got)
	}
}

func TestDraggingCopiesWhatIsSelected(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.m.appendEntry(entryAssistant, "first 你好 line\n\nsecond line")
	u.send(nil)
	left, top := u.m.gutter(), u.chatTop()
	u.send(tea.MouseClickMsg{X: left + 2, Y: top, Button: tea.MouseLeft}, tea.MouseMotionMsg{X: left + 8, Y: top + 2, Button: tea.MouseLeft})
	if got, want := u.m.selectedText(), "first 你好 line\n\n  second"; got != want {
		t.Fatalf("selected %q, want %q", got, want)
	}
	// The command writes the real clipboard, so it is not run here.
	m, cmd := u.m.update(tea.MouseReleaseMsg{X: left + 8, Y: top + 2, Button: tea.MouseLeft})
	if u.m = m; cmd == nil {
		t.Fatal("releasing the button did not copy")
	}
	u.want("status line", u.view(), "Copied 3 lines")
	u.key("x")
	if u.m.feed.selection != nil {
		t.Fatal("typing should clear the selection")
	}
}

func (u *uiTest) click(text string) {
	u.Helper()
	for y, row := range u.rows() {
		if strings.Contains(row, text) {
			u.send(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{X: 10, Y: y, Button: tea.MouseLeft})
			return
		}
	}
	u.Fatalf("%q is not on screen:\n%s", text, u.view())
}

func TestClickingAStepShowsItsOutput(t *testing.T) {
	u := newUITest(t, 100, 40)
	u.m.appendEntry(entryUser, "look")
	for _, name := range []string{"one", "two"} {
		entry := newToolEntry("glob", name, `{"pattern":"`+name+`"}`)
		finishTool(&entry, "completed", "1 files match "+name+"\n\nfiles:\n"+name+".go")
		u.m.addEntry(entry)
	}
	u.m.appendEntry(entryAssistant, "Found both.")
	u.send(nil)
	folded := u.chat()
	u.want("chat", folded, `✓ Searched 2 times · "one", "two"`)
	u.click("Searched 2 times")
	u.want("opened step", u.chat(), `✓ Searched "one"`, `✓ Searched "two"`, "Found both.")
	u.reject("opened step", u.chat(), "one.go")
	u.click(`Searched "one"`)
	u.want("opened row", u.chat(), "one.go")
	u.reject("opened row", u.chat(), "two.go")
	u.click(`Searched "one"`)
	u.click("Searched 2 times")
	if u.chat() != folded {
		t.Fatalf("closing the step changed the chat:\n%s", u.chat())
	}
}

func TestClickingThePromptMovesTheCursor(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.key("hello world")
	end := *u.m.View().Cursor
	u.send(tea.MouseClickMsg{X: end.X - 5, Y: end.Y, Button: tea.MouseLeft})
	u.key("big ")
	if got := u.m.input.Value(); got != "hello big world" {
		t.Fatalf("prompt = %q", got)
	}
}

func TestSessionReloadKeepsStreamedText(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.text("STREAMED PREFIX")
	u.send(snapshotRefreshMsg{snapshot: api.SessionSnapshot{Session: api.Session{ID: "chat", Name: "renamed", Revision: 7}}})
	u.want("screen", u.view(), "STREAMED PREFIX")
	if u.m.session.Name != "renamed" || u.m.session.Revision != 7 {
		t.Fatalf("reload did not update the session: %#v", u.m.session)
	}
}

func TestResyncShowsEachMessageOnce(t *testing.T) {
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
		if n := strings.Count(u.chat(), part); n != 1 {
			t.Fatalf("%q appears %d times after a resync:\n%s", part, n, u.chat())
		}
	}
}

func TestLongLinesFitTheScreen(t *testing.T) {
	u := newUITest(t, 50, 24)
	long := strings.Repeat("x", 180)
	u.m.appendEntry(entryUser, "你好 👋 "+long)
	u.m.appendEntry(entryAssistant, "```go\n\tif a {\n\t\t"+long+"\n\t}\n```\n\n| a | b |\n|---|---|\n| "+long+" | 1 |")
	u.m.appendEntry(entryError, long)
	entry := newToolEntry("local_shell", "", `{"command":"`+long+`"}`)
	finishTool(&entry, "completed", "\ttabbed\t"+long)
	u.m.addEntry(entry)
	u.send(nil)
	u.m.scrollToOldest()
	for i := range u.m.feed.len() {
		line := u.m.feed.line(i).text
		if got := ansi.StringWidth(line); got > u.m.textWidth() || strings.Contains(line, "\t") {
			t.Fatalf("line is %d cells or holds a tab: %q", got, ansi.Strip(line))
		}
	}
}

func TestFrameCostDoesNotGrowWithHistory(t *testing.T) {
	cost := func(turns int) float64 {
		m, _ := benchModel(turns)
		cursor := int64(10)
		root := startBenchRun(m, &cursor).(Model)
		return testing.AllocsPerRun(20, func() {
			updated, _ := root.Update(root.spinner.Tick())
			root = updated.(Model)
			_ = root.View()
		})
	}
	if short, long := cost(20), cost(400); long > short*1.5+50 {
		t.Fatalf("a frame costs %.0f allocations after 20 turns but %.0f after 400", short, long)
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

func TestOpeningASingleLookShowsItOnce(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.m.entries = []transcriptEntry{
		{kind: entryUser, content: "how many files?"},
		{kind: entryThought, content: "I should count them.", duration: 2 * time.Second},
		{kind: entryTool, tool: "glob", arguments: `{"pattern":"**/*"}`, toolStatus: "completed", summary: "692 files", details: "692 files match **/*\nby_type: .go 274"},
		{kind: entryThought},
		{kind: entryAssistant, content: "692 files."},
	}
	for _, opened := range []bool{false, true} {
		u.m.entries[1].opened = opened
		var rows []string
		for _, line := range u.m.stepLines(1, 4) {
			rows = append(rows, ansi.Strip(line.text))
		}
		text := strings.Join(rows, "\n")
		if strings.Count(text, "Search") != 1 || strings.Contains(text, "by_type") != opened || strings.Count(text, "Thought") != map[bool]int{true: 1}[opened] {
			t.Fatalf("opened=%t:\n%s", opened, text)
		}
	}
}
