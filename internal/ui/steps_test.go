package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

// look runs one tool call with the thought that led to it.
func (u *uiTest) look(id, tool, arguments, output string) {
	u.Helper()
	u.think("what next")
	u.event(api.EventToolCall, api.ToolCall{Tool: tool, CallID: id, Arguments: arguments})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: id, ToolName: tool, Content: output})
}

func TestLookingAroundTakesOneLine(t *testing.T) {
	u := newUITest(t, 120, 40)
	u.m.appendEntry(entryUser, "how many files are there")
	u.startRun()
	for page := range 7 {
		u.look(fmt.Sprint(page), "glob", `{"pattern":"**/*"}`, "689 files match **/*; showing 1-100, call again with offset=100 for more")
	}
	u.want("running step", u.chat(), `✓ Searched 7 times · "**/*"`)
	u.think("now I know")
	u.want("running step", u.chat(), "Searched 7 times", "now I know")
	u.text("There are 689 files.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "There are 689 files."})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	if got, want := u.chat(), "❯ how many files are there\n\n✓ Searched 7 times · \"**/*\"\n\n● There are 689 files."; got != want {
		t.Fatalf("chat:\n%s\n\nwant:\n%s", got, want)
	}
	u.key("ctrl+o")
	if n := strings.Count(u.chat(), "✓ Searched "); n != 7 {
		t.Fatalf("full detail shows %d of 7 searches:\n%s", n, u.chat())
	}
}

// Whatever order rows arrive in, drawing live, from scratch, or while
// scrolling back must give the same chat.
func TestStepsLookTheSameHoweverTheyAreDrawn(t *testing.T) {
	u := newUITest(t, 100, 24)
	for turn := range 30 {
		u.m.appendEntry(entryUser, fmt.Sprintf("question %02d", turn))
		u.startRun()
		u.look("a", "read_file", `{"path":"a.go"}`, "a.go")
		u.look("b", "grep", `{"pattern":"x"}`, "3 matches in 1 files")
		u.look("c", "execute_command", `{"command":"go test ./..."}`, `{"stdout":"ok","exit_code":0}`)
		u.look("d", "read_file", `{"path":"d.go"}`, "d.go")
		u.look("e", "read_file", `{"path":"e.go"}`, "e.go")
		u.event(api.EventAssistantMessage, api.CompletedMessage{Content: fmt.Sprintf("answer %02d", turn)})
		u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	}
	u.m.scrollToOldest()
	live := u.chat()
	u.m.feed.reading = false
	u.m.resetFeed()
	u.send(nil)
	for u.m.feed.first > 0 {
		u.key("pgup")
	}
	if redrawn := u.chat(); redrawn != live {
		t.Fatalf("live:\n%s\n\nredrawn:\n%s", live, redrawn)
	}
	u.want("one turn", live, "❯ question 07\n\n✓ Searched once, read 1 file · a.go, \"x\"\n✓ Ran go test ./...\n  ⎿ ok\n✓ Read 2 files · d.go, e.go\n\n● answer 07")
}

func TestCommandsLoseTheirPlumbing(t *testing.T) {
	for command, want := range map[string]string{
		"cd /work/app && go test ./... 2>&1 | tail -40": "go test ./...",
		`cd "/my dir" && git status`:                    "git status",
		"ls -la 2>/dev/null | head -n 20":               "ls -la",
		"make build":                                    "make build",
		"grep -c x f | sort | uniq":                     "grep -c x f | sort | uniq",
		"echo a > out.txt":                              "echo a > out.txt",
		"cd app":                                        "cd app",
		"rm -rf build && make":                          "rm -rf build && make",
	} {
		if got := tidyCommand(command); got != want {
			t.Errorf("tidyCommand(%q) = %q, want %q", command, got, want)
		}
	}
}

// styledRow returns the chat line holding text, with its colours.
func (u *uiTest) styledRow(text string) string {
	u.Helper()
	for i := range u.m.feed.len() {
		if line := u.m.feed.line(i).text; strings.Contains(ansi.Strip(line), text) {
			return line
		}
	}
	u.Fatalf("%q is not in the chat:\n%s", text, u.chat())
	return ""
}

// Only answers and the user's own words are loud. Everything the agent does on
// the way is quieter, and the less it matters the quieter it gets.
func TestWorkIsQuieterThanAnswers(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	u := newUITest(t, 100, 40)
	st := u.m.styles
	u.m.appendEntry(entryUser, "fix it")
	u.startRun()
	u.text("I'll look at the handler first.\n\nThen the tests")
	if row := u.styledRow("look at the handler"); strings.Contains(row, st.Muted.Render("I'll look at the handler first.")) {
		t.Fatal("text is not known to be a remark while it streams")
	}
	u.look("a", "read_file", `{"path":"a.go"}`, "a.go")
	u.look("b", "read_file", `{"path":"b.go"}`, "b.go")
	u.look("c", "execute_command", `{"command":"go vet ./..."}`, `{"exit_code":0}`)
	u.text("Fixed the handler.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Fixed the handler."})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	for text, want := range map[string]string{
		"look at the handler": st.Muted.Render("  I'll look at the handler first."),
		"Then the tests":      st.Muted.Render("  Then the tests"),
		"go vet":              st.Muted.Render("go vet ./..."),
		"Read 2 files":        st.Dim.Render("Read 2 files"),
		"a.go, b.go":          st.Faint.Render(" · a.go, b.go"),
	} {
		if row := u.styledRow(text); !strings.Contains(row, strings.TrimPrefix(want, "  ")) && !strings.Contains(ansi.Strip(row), "●") {
			t.Errorf("%q is drawn as %q, want %q", text, row, want)
		}
	}
	answer := u.styledRow("Fixed the handler.")
	for name, style := range map[string]string{"muted": st.Muted.Render("Fixed"), "dim": st.Dim.Render("Fixed"), "faint": st.Faint.Render("Fixed")} {
		if strings.Contains(answer, strings.TrimSuffix(style, "Fixed\x1b[m")+"Fixed") {
			t.Errorf("the answer is %s: %q", name, answer)
		}
	}
	live := u.chat()
	u.m.resetFeed()
	u.send(nil)
	if redrawn := u.chat(); redrawn != live {
		t.Fatalf("live:\n%s\n\nredrawn:\n%s", live, redrawn)
	}
	// A command the user runs after an answer does not make it a remark.
	u.m.startShell("ls")
	u.send(nil)
	if u.styledRow("Fixed the handler.") != answer {
		t.Fatal("the answer went quiet when the user ran a command")
	}
}

func TestFinishedWorkIsSummedUp(t *testing.T) {
	u := newUITest(t, 120, 40)
	u.m.workspaceInfo = workspaceState{branch: "main", ready: true}
	run := func(steps func()) string {
		u.m.appendEntry(entryUser, "do it")
		before := len(u.chat())
		u.startRun()
		steps()
		u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Done."})
		u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
		return u.chat()[before:]
	}
	edit := `{"path":"a.go","diff":"@@ -1 +1 @@\n-old\n+new"}`
	u.want("work", run(func() {
		u.look("a", "replace_in_file", `{"path":"a.go"}`, edit)
		u.look("b", "replace_in_file", `{"path":"a.go"}`, edit)
		u.look("c", "execute_command", `{"command":"go test ./..."}`, `{"stdout":"building\nok 15 tests\n","exit_code":0}`)
	}), "✓ Ran go test ./...\n  ⎿ ok 15 tests", "· Worked for", "edited 1 file (+2 -2) · ran 1 command · /diff to review")
	u.reject("plain answer", run(func() { u.look("d", "read_file", `{"path":"a.go"}`, "a.go") }), "Worked for")
}

func TestQuietViewKeepsQuestionsAndAnswers(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.command("/quiet")
	u.want("status", u.view(), "/quiet to leave")
	for turn := range 12 {
		u.m.appendEntry(entryUser, fmt.Sprintf("question %02d", turn))
		u.startRun()
		u.look("a", "read_file", `{"path":"a.go"}`, "a.go")
		u.text("I see the problem.")
		u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "I see the problem."})
		u.edit("b", "a.go", "old", "new")
		u.edit("c", "a.go", "new", "newer")
		u.look("d", "execute_command", `{"command":"go test ./..."}`, `{"stdout":"ok","exit_code":0}`)
		u.text("Fixed.")
		u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Fixed."})
		u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	}
	u.m.scrollToOldest()
	live := u.chat()
	u.want("one turn", live, "❯ question 07\n\n✓ Edited 1 file, ran 1 command, read 1 file · a.go\n\n● Fixed.\n\n❯ question 08")
	u.reject("quiet", live, "I see the problem", "Worked for", "+1 -1")
	u.m.resetFeed()
	u.send(nil)
	u.m.scrollToOldest()
	if redrawn := u.chat(); redrawn != live {
		t.Fatalf("live:\n%s\n\nredrawn:\n%s", live, redrawn)
	}
	u.click("Edited 1 file")
	u.want("opened", u.chat(), "I see the problem.", "✓ Edited a.go · +1 -1", "✓ Ran go test ./...")
	u.click("Edited 1 file, ran")
	if u.chat() != live {
		t.Fatalf("closing the step changed the chat:\n%s", u.chat())
	}
	u.command("/quiet")
	u.want("left", u.chat(), "I see the problem.", "· Worked for")
}

func TestQuietViewWhileWorking(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.command("/quiet")
	u.m.appendEntry(entryUser, "fix it")
	u.startRun()
	u.edit("a", "a.go", "old", "new")
	u.want("one edit", u.chat(), "✓ Edited a.go · +1 -1")
	u.reject("one edit", u.chat(), "1 - old")
	u.text("Now the tests.")
	u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Now the tests."})
	u.think("hmm")
	u.event(api.EventToolCall, api.ToolCall{Tool: "execute_command", CallID: "x", Arguments: `{"command":"make"}`})
	u.reject("running", u.chat(), "Now the tests.", "hmm", "Thought")
	u.want("running", u.chat(), "✓ Edited a.go · +1 -1\n", "Run make")
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "x", ToolName: "execute_command", Content: `{"exit_code":0}`})
	for _, tool := range []string{"subagent", "some_new_tool", "create_directory", "delete_file", "rename_file"} {
		u.look(tool, tool, `{"path":"p"}`, "ok") // every kind of work has a name in the summary
	}
	u.event(api.EventToolCall, api.ToolCall{Tool: "delete_file", CallID: "y", Arguments: `{"path":"q"}`})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "y", ToolName: "delete_file", Content: "Error: no", IsError: true})
	u.want("a long line keeps the failure", u.chat(), "… · 1 failed")
	u.send(sizeMsg(170, 30))
	u.want("all kinds", u.chat(), "created 1 folder, deleted 2 files, renamed 1 file", "used subagents once, used other tools once")
}
