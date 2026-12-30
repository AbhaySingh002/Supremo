package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/ui/terminal"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

func TestThoughtsPreviewThenCollapse(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	var steps []string
	for i := 1; i <= 20; i++ {
		steps = append(steps, fmt.Sprintf("step %02d", i))
	}
	u.think("<thought>" + strings.Join(steps, "\n"))
	u.want("live preview", u.view(), "step 18", "step 20", "esc to interrupt")
	u.reject("live preview", u.view(), "step 17", "<thought>")
	u.text("Answer.")
	u.want("scrollback", u.printed(), "✻ Thought")
	u.reject("scrollback", u.printed(), "step 20")
}

func TestThoughtLinesStayWithinWidth(t *testing.T) {
	u := newUITest(t, 60, 30)
	long := strings.Repeat("the router registers middleware ", 9) + strings.Repeat("x", 150)
	for _, streaming := range []bool{true, false} {
		for _, expanded := range []bool{true, false} {
			for _, line := range strings.Split(u.m.renderEntry(transcriptEntry{kind: entryThought, content: long, streaming: streaming}, expanded), "\n") {
				if got := ansi.StringWidth(line); got >= 60 {
					t.Fatalf("streaming=%t expanded=%t line is %d cells", streaming, expanded, got)
				}
			}
		}
	}
}

func TestDeltasCoalesceUntilTheNextFrame(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	ticks := 0
	for i := 0; i < 200; i++ {
		if u.m.appendStreamingChunk("w ") != nil {
			ticks++
		}
	}
	if ticks != 1 || len(u.m.entries) != 0 {
		t.Fatalf("200 deltas scheduled %d frames and %d entries", ticks, len(u.m.entries))
	}
	u.send(streamFlushMsg{})
	if got, want := u.m.entries[0].content, strings.Repeat("w ", 200); got != want {
		t.Fatalf("flush kept %d of %d bytes", len(got), len(want))
	}
}

func TestTranscriptViewShowsEverythingAndEscReturns(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.think("**check** the `handlers` first")
	u.event(api.EventToolCall, api.ToolCall{Tool: "grep", CallID: "g", Arguments: `{"pattern":"TODO","path":"internal"}`})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "g", ToolName: "grep", Content: "2 files match TODO\n\na.go:1\nb.go:9"})
	u.want("scrollback", u.printed(), `✓ Search "TODO" in internal · 2 files match TODO`)
	u.reject("scrollback", u.printed(), "b.go:9", "handlers")
	u.key("ctrl+o")
	u.want("transcript", u.view(), "check the", "handlers", "b.go:9", "Transcript")
	u.reject("transcript", u.view(), "**")
	// The conversation keeps growing while it is being read.
	u.text("Found them.")
	u.want("transcript", u.view(), "Found them.")
	u.key("esc")
	if u.m.transcriptMode || u.m.active == nil || u.m.cancelling {
		t.Fatal("esc should close the transcript without stopping the run")
	}
	u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Found them."})
	u.want("scrollback", u.printed(), "Found them.")
}

func TestToolRows(t *testing.T) {
	u := newUITest(t, 90, 30)
	u.m.workspace = "/work/app"
	row := func(tool, arguments, status, output string) string {
		entry := newToolEntry(tool, "", arguments)
		finishTool(&entry, status, output)
		return ansi.Strip(u.m.renderEntry(entry, false))
	}
	for _, test := range []struct{ name, got, want string }{
		{"path is workspace relative", row("read_file", `{"path":"/work/app/main.go","start_line":3,"end_line":9}`, "completed", "main.go\nlines 3-9 of 40\nhash: 1"), "✓ Read main.go:3-9 · lines 3-9 of 40"},
		{"restored arguments", row("rename_file", `rename_file {"old_path":"a.go","new_path":"b.go"}`, "completed", ""), "✓ Rename a.go → b.go"},
		{"multi-line command", row("execute_command", `{"command":"sh","args":["-c","one\ntwo"]}`, "completed", ""), `✓ Run sh -c $'one\ntwo'`},
		{"failure explains itself", row("read_file", `{"path":"nope"}`, "failed", "Error: no such file"), "✗ Read nope\n  ⎿ Error: no such file"},
		{"exit status", row("execute_command", `{"command":"make"}`, "failed", `{"stdout":"boom","exit_code":2}`), "✗ Run make · exit 2\n  ⎿ boom"},
	} {
		if test.got != test.want {
			t.Errorf("%s:\n got %q\nwant %q", test.name, test.got, test.want)
		}
	}
	edit := row("replace_in_file", `{"path":"a.go"}`, "completed", `{"path":"a.go","bytes_written":9,"diff":"--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"}`)
	u.want("edit row", edit, "-old", "+new")
	u.reject("edit row", edit, "+++", "bytes written")
	var noisy strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&noisy, "out %d\n", i)
	}
	run := row("execute_command", `{"command":"go"}`, "completed", noisy.String())
	u.want("long output", run, "47 more lines", "out 49")
	u.reject("long output", run, "out 40")
}

func TestBackendErrorFlagMarksAToolFailed(t *testing.T) {
	u := newUITest(t, 90, 30)
	u.startRun()
	u.event(api.EventToolCall, api.ToolCall{Tool: "glob", CallID: "g", Arguments: `{"pattern":"*"}`})
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "g", ToolName: "glob", Content: "tool call aborted", IsError: true})
	u.want("scrollback", u.printed(), "✗ Search")
}

func TestShellCommandShowsItsOutput(t *testing.T) {
	u := newUITest(t, 90, 30)
	u.m.startShell("ls")
	u.send(terminal.ShellResultMsg{ID: u.m.active.id, Command: "ls", Output: hostexec.Output{Stdout: []byte("\x1b[34mdir\x1b[0m\tfile\n"), Stderr: []byte("warned\n")}})
	u.want("scrollback", u.printed(), "✓ Run ls\n  ⎿ dir    file\n    warned")
	if u.m.active != nil {
		t.Fatal("shell task did not finish")
	}
}

func TestChecklistFollowsTheRun(t *testing.T) {
	u := newUITest(t, 90, 30)
	u.startRun()
	u.event(api.EventTodoWrite, api.TodoUpdate{Todos: []api.TodoItem{{Content: "write tests", Status: "in_progress"}, {Content: "ship", Status: "pending"}}})
	u.want("live area", u.view(), "☐ write tests", "☐ ship")
	u.reject("scrollback", u.printed(), "write tests")
	u.event(api.EventTodoWrite, api.TodoUpdate{Todos: []api.TodoItem{{Content: "write tests", Status: "completed"}, {Content: "ship", Status: "completed"}}})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	u.want("scrollback", u.printed(), "☒ write tests", "☒ ship")
	u.reject("live area", u.view(), "write tests")
}

func TestApprovalReplacesTheComposerAndRestoresTheDraft(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.key("my draft")
	data, _ := json.Marshal(api.ApprovalRequestData{Tool: "execute_command", Arguments: json.RawMessage(`{"command":"rm","args":["-rf","tmp dir"]}`)})
	u.event(api.EventInteractionRequest, api.InteractionEvent{InteractionID: "i1", RunID: "run", Kind: "approval", Data: data})
	u.want("dialog", u.view(), "Permission required", "$ rm -rf 'tmp dir'", "Allow once", "Deny")
	u.reject("dialog", u.view(), "my draft")
	// The user was typing when the dialog appeared: "y" must not approve.
	u.key("y")
	u.key("enter")
	if u.m.approval.IsDeciding() {
		t.Fatal("typing that ran into the dialog approved a command")
	}
	u.m.lastTyped = u.m.lastTyped.Add(-typingPause)
	u.key("y")
	if !u.m.approval.IsDeciding() {
		t.Fatal("a deliberate answer after a pause was ignored")
	}
	u.event(api.EventInteractionResolve, api.InteractionEvent{InteractionID: "i1"})
	u.want("composer", u.view(), "my draft")
	if u.m.surface != surfaceNone || !u.m.input.Focused() {
		t.Fatal("resolving the approval did not return to the composer")
	}
}

func TestPromptShowsAttachedFilesNotTheirContents(t *testing.T) {
	u := newUITest(t, 100, 30)
	got := ansi.Strip(u.m.renderEntry(transcriptEntry{kind: entryUser, content: "read @main.go\n\n---\n### Attached Context Files\n\n#### `main.go`\n```\npackage main\n```\n"}, false))
	u.want("prompt", got, "main.go")
	u.reject("prompt", got, "package main", "Attached Context")
}

func TestNoColorIsPlainASCII(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	u := newUITest(t, 90, 30)
	u.startRun()
	u.think("hm")
	u.event(api.EventToolCall, api.ToolCall{Tool: "glob", CallID: "g", Arguments: `{"pattern":"*"}`})
	content := u.m.View().Content
	if strings.Contains(content, "\x1b[") {
		t.Fatalf("NO_COLOR view has styling: %q", content)
	}
	u.event(api.EventToolResult, api.ToolResult{ToolCallID: "g", ToolName: "glob", Content: "ok"})
	for _, r := range u.printed() + content {
		if r > 0x7f && !strings.ContainsRune("…·", r) {
			t.Fatalf("NO_COLOR output uses %q:\n%s\n%s", r, u.printed(), content)
		}
	}
}

func TestLightTerminalGetsAReadablePalette(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Cleanup(func() { theme.SetLight(false) })
	u := newUITest(t, 90, 30)
	dark := u.m.styles.Accent.Render("x")
	u.send(tea.BackgroundColorMsg{Color: ansi.BasicColor(15)})
	if light := u.m.styles.Accent.Render("x"); light == dark || !theme.Light() {
		t.Fatalf("styles did not follow the background: %q", light)
	}
}
