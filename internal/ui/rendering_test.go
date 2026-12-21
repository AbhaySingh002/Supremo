package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/approval"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

func TestStreamCoalescingNoTextLoss(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-stream", Name: "Test Stream"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()

	// Simulate streaming multiple fast chunks
	chunks := []string{"Hello ", "world, ", "this ", "is ", "a ", "streamed ", "response."}
	for _, chunk := range chunks {
		_ = model.applyProgress(progressEvent{
			Kind:    progressStream,
			Message: chunk,
		})
	}

	// Flush any pending stream
	model.flushStreaming()

	if model.streamingEntry < 0 || model.streamingEntry >= len(model.entries) {
		t.Fatalf("expected active streamingEntry, got %d", model.streamingEntry)
	}

	expected := "Hello world, this is a streamed response."
	actual := model.entries[model.streamingEntry].content
	if actual != expected {
		t.Fatalf("expected accumulated stream %q, got %q", expected, actual)
	}
}

func TestStreamFlushBeforeToolExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-tool-flush", Name: "Test Tool Flush"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()

	// Stream part of a response
	_ = model.applyProgress(progressEvent{
		Kind:    progressStream,
		Message: "I will now read the file. ",
	})

	// Followed immediately by a tool event
	_ = model.applyProgress(progressEvent{
		Kind:       progressTool,
		Tool:       "read_file",
		ToolStatus: "running",
		Arguments:  `{"path":"main.go"}`,
	})

	// Narration must fold into the transient activity row, never persist as
	// a streaming transcript line.
	for _, entry := range model.entries {
		if entry.kind == entryStreaming {
			t.Fatalf("narration persisted as %v entry: %q", entry.kind, entry.content)
		}
	}
	foundActivity := false
	for _, entry := range model.entries {
		if entry.kind == entryStatus && strings.Contains(entry.content, "I will now read the file.") {
			foundActivity = true
			break
		}
	}
	if !foundActivity {
		t.Fatalf("expected narration folded into the activity row, entries: %#v", model.entries)
	}
}

func TestStreamFlushOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-cancel-flush", Name: "Test Cancel Flush"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.active = &activeTask{id: 1, ctx: ctx, cancel: cancel, kind: taskAgent}
	model.layout()

	// Stream some text into the buffer
	_ = model.applyProgress(progressEvent{
		Kind:    progressStream,
		Message: "Partial content before cancellation",
	})

	// Send user interrupt
	updated, _ := model.Update(InterruptMsg{Terminate: false})
	model = updated.(Model)

	// Verify text is present in transcript
	foundText := false
	for _, entry := range model.entries {
		if strings.Contains(entry.content, "Partial content before cancellation") {
			foundText = true
			break
		}
	}
	if !foundText {
		t.Fatal("expected streaming buffer to be flushed upon cancellation")
	}
}

func TestHistoricalRenderedCacheAvoidsRerendering(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-cache", Name: "Test Cache"}, ctx, cancel)
	model.width, model.height = 100, 40
	model.layout()

	// Append historical messages
	model.appendEntry(entryUser, "What is the capital of France?")
	model.appendEntry(entryAssistant, "The capital of France is Paris.")
	model.appendEntry(entryUser, "Tell me more about it.")

	// Initial render
	model.rebuildFeed()

	// Verify all 3 historical entries have renderedCache populated
	if len(model.entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(model.entries))
	}
	for i := 0; i < 3; i++ {
		if model.entries[i].renderedCache == "" {
			t.Fatalf("entry %d renderedCache is empty", i)
		}
	}

	// Record the renderedCache of entry 0
	cached0 := model.entries[0].renderedCache

	// Mutate entry 0 renderedCache to a sentinel marker to verify it is NOT overwritten during streaming
	model.entries[0].renderedCache = "SENTINEL_CACHED_ENTRY_0"
	model.historyPrefix = ""
	model.historyPrefixCount = 0

	// Trigger rebuild
	model.rebuildFeed()

	// Stream new tokens
	for i := 0; i < 10; i++ {
		_ = model.applyProgress(progressEvent{
			Kind:    progressStream,
			Message: " Paris is known for the Eiffel Tower.",
		})
	}
	model.flushStreaming()

	// The historical entry should STILL have used the cached value
	feedView := model.feed.View()
	if !strings.Contains(feedView, "SENTINEL_CACHED_ENTRY_0") {
		t.Fatal("expected rebuildFeed to reuse cached rendered representation for historical entries")
	}

	// Restore real cached
	model.entries[0].renderedCache = cached0
}

func TestWindowResizeInvalidatesRenderCache(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-resize", Name: "Test Resize"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()

	model.appendEntry(entryUser, "A very long line that should wrap differently at different terminal widths.")
	model.rebuildFeed()

	initialWidth := model.entries[0].renderedWidth
	if initialWidth != 100 {
		t.Fatalf("expected renderedWidth 100, got %d", initialWidth)
	}

	// Resize terminal window to 60
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	model = updated.(Model)

	if model.entries[0].renderedWidth != 60 {
		t.Fatalf("expected renderedWidth to be updated to 60 after resize, got %d", model.entries[0].renderedWidth)
	}
}

func TestViewportScrollLockDuringStreaming(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-scroll", Name: "Test Scroll"}, ctx, cancel)
	model.width, model.height = 80, 10
	model.layout()

	// Populate feed with many lines
	for i := 0; i < 30; i++ {
		model.appendEntry(entryUser, "History line")
	}
	model.rebuildFeed()

	// User is initially at bottom
	if !model.followTail {
		t.Fatal("expected followTail to be true initially at bottom")
	}

	// User scrolls up (PgUp)
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(Model)

	if model.followTail {
		t.Fatal("expected followTail to be false after scrolling up")
	}

	// Stream new content while scrolled up
	for i := 0; i < 5; i++ {
		_ = model.applyProgress(progressEvent{
			Kind:    progressStream,
			Message: " New streaming content arriving.",
		})
	}
	model.flushStreaming()

	// Verify followTail remained false and unread updates were tracked
	if model.followTail {
		t.Fatal("expected scroll lock to remain active while new output arrives")
	}
	if model.newOutput == 0 {
		t.Fatal("expected newOutput counter to increment while scrolled up")
	}

	// User presses End to return to bottom
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	model = updated.(Model)

	if !model.followTail {
		t.Fatal("expected followTail to be restored after KeyEnd")
	}
	if model.newOutput != 0 {
		t.Fatalf("expected newOutput to reset to 0 after KeyEnd, got %d", model.newOutput)
	}
}

func TestUnicodeAndEmojiDisplayWidthTruncation(t *testing.T) {
	// Wide emoji: "🚀" (2 cells)
	// CJK: "日本語" (6 cells)
	text := "🚀 Launching 日本語 agent workflow"
	truncated := truncate(text, 15)

	if !strings.HasSuffix(truncated, "…") {
		t.Fatalf("expected truncated string to end with ellipsis, got %q", truncated)
	}

	// Ensure no broken UTF-8 bytes
	if !strings.Contains(truncated, "🚀") {
		t.Fatalf("expected emoji to be preserved intact, got %q", truncated)
	}

	// Short limit
	zero := truncate("Test", 0)
	if zero != "Test" {
		t.Fatalf("expected non-truncated string for 0 limit, got %q", zero)
	}
}

func TestLongSessionPerformanceScaling(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-scale", Name: "Test Scale"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()

	// Populate 100 transcript entries
	for i := 0; i < 100; i++ {
		model.appendEntry(entryUser, "User prompt query")
		model.appendEntry(entryAssistant, "Assistant detailed answer explaining code.")
	}

	start := time.Now()
	// Stream 50 chunks into active stream
	for i := 0; i < 50; i++ {
		_ = model.applyProgress(progressEvent{
			Kind:    progressStream,
			Message: " Streaming token batch",
		})
	}
	model.flushStreaming()
	elapsed := time.Since(start)

	// 50 streaming operations over 200 transcript entries should scale sub-linearly and complete promptly
	if elapsed > 1*time.Second {
		t.Fatalf("streaming over 200 entries took too long: %v", elapsed)
	}
}

func TestNoColorGlyphFallbacks(t *testing.T) {
	m := Model{}
	m.styles.Ascii = true

	glyphOk := m.glyph("✓", "OK")
	if glyphOk != "OK" {
		t.Fatalf("expected ASCII fallback 'OK', got %q", glyphOk)
	}

	glyphRunning := m.glyph("●", "*")
	if glyphRunning != "*" {
		t.Fatalf("expected ASCII fallback '*', got %q", glyphRunning)
	}
}

func TestInkSignalChatHierarchyAndToolDrawers(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := newTestModel(api.Session{ID: "ink-signal"}, ctx, cancel)
	model.width, model.height = 100, 28
	model.layout()

	user := ansi.Strip(zone.Scan(model.renderEntry(0, transcriptEntry{kind: entryUser, content: "hello"})))
	if !strings.Contains(user, "You") || !strings.Contains(user, "hello") {
		t.Fatalf("user hierarchy = %q", user)
	}
	assistant := ansi.Strip(zone.Scan(model.renderEntry(0, transcriptEntry{kind: entryAssistant, content: "ready"})))
	if !strings.Contains(assistant, "Supremo") {
		t.Fatalf("assistant hierarchy = %q", assistant)
	}

	icons := map[string]string{
		"execute_command": "$", "read_file": "◫", "write_file": "✎", "search_text": "⌕",
		"list_directory": "☰", "delete_file": "−", "git_diff": "±", "subagent": "◇",
	}
	for tool, expected := range icons {
		if icon := ansi.Strip(model.toolIcon(tool)); !strings.Contains(icon, expected) {
			t.Errorf("%s icon = %q, want %q", tool, icon, expected)
		}
	}

	directory := toolResultDetails("list_directory", `{"entries":[{"name":"main.go","path":"/tmp/main.go","type":"file"},{"name":"internal","path":"/tmp/internal","type":"directory"}]}`)
	if !strings.Contains(directory, "main.go") || !strings.Contains(directory, "internal/") || strings.Contains(directory, "Field") || strings.Contains(directory, `"entries"`) {
		t.Fatalf("directory details = %q", directory)
	}
	commandOutput := toolResultDetails("execute_command", `{"stdout":"ok\n","stderr":"","exit_code":0}`)
	nestedCommandOutput := toolResultDetails("execute_command", `{"tool":"execute_command","result":{"status":"completed","preview":"{\"stdout\":\"nested\\n\",\"stderr\":\"\",\"exit_code\":0}"}}`)
	if !strings.Contains(nestedCommandOutput, "nested") || !strings.Contains(nestedCommandOutput, "exit 0") || strings.Contains(nestedCommandOutput, "preview") {
		t.Fatalf("nested command details = %q", nestedCommandOutput)
	}
	if !toolResultFailed(`{"result":{"success":false,"message":"command failed"}}`) {
		t.Fatal("nested failed result was projected as successful")
	}
	entry := transcriptEntry{
		kind: entryTool, tool: "execute_command", toolStatus: "completed", content: "Ran command",
		arguments: `{"command":"go","args":["test","./..."]}`, details: commandOutput, expanded: true,
	}
	drawer := ansi.Strip(zone.Scan(model.RenderToolEntry(0, entry, false)))
	if (!strings.Contains(drawer, "Ran") && !strings.Contains(drawer, "Run")) || !strings.Contains(drawer, "$ go test ./...") || !strings.Contains(drawer, "ok") || !strings.Contains(drawer, "exit 0") || strings.Contains(drawer, `"stdout"`) {
		t.Fatalf("command drawer = %q", drawer)
	}
	entry.expanded = false
	collapsed := ansi.Strip(zone.Scan(model.RenderToolEntry(0, entry, false)))
	if (!strings.Contains(collapsed, "Ran") && !strings.Contains(collapsed, "Run")) || !strings.Contains(collapsed, "go test ./...") || strings.Contains(collapsed, "details") || strings.Contains(collapsed, `"stdout"`) {
		t.Fatalf("collapsed command row = %q", collapsed)
	}
	directoryEntry := transcriptEntry{
		kind: entryTool, tool: "list_directory", toolStatus: "completed", content: "Listed /tmp",
		arguments: `{"path":"/tmp"}`, details: directory, expanded: false,
	}
	directoryRow := ansi.Strip(zone.Scan(model.RenderToolEntry(1, directoryEntry, false)))
	if !strings.Contains(directoryRow, "Read") || !strings.Contains(directoryRow, "/tmp") {
		t.Fatalf("directory row = %q", directoryRow)
	}
	directoryEntry.expanded = true
	directoryDrawer := ansi.Strip(zone.Scan(model.RenderToolEntry(1, directoryEntry, false)))
	if !strings.Contains(directoryDrawer, "$ ls -a -- /tmp") || !strings.Contains(directoryDrawer, "main.go") || !strings.Contains(directoryDrawer, "╭") || !strings.Contains(directoryDrawer, "╯") {
		t.Fatalf("directory drawer = %q", directoryDrawer)
	}

	long := strings.Join([]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}, "\n")
	preview, start, end, total := visibleToolDetails(long, 1)
	if strings.Count(preview, "\n")+1 != maxVisibleToolLines || start != 1 || end != 9 || total != 12 {
		t.Fatalf("bounded details = (%q, %d, %d, %d)", preview, start, end, total)
	}
}

func TestSearchToolRowsUseSemanticInlineProgress(t *testing.T) {
	model := New(nil, ".", "search-row", Options{})
	model.width, model.height = 100, 28
	model.layout()

	for _, test := range []struct {
		name      string
		tool      string
		running   string
		completed string
		arguments string
		output    string
		match     string
	}{
		{
			name:      "glob",
			tool:      "glob",
			running:   "Search",
			completed: "Search",
			arguments: `{"path":"/workspace","pattern":"*.go"}`,
			output:    `{"matches":[{"path":"internal/main.go","name":"main.go","type":"file"}]}`,
			match:     "internal/main.go",
		},
		{
			name:      "grep",
			tool:      "grep",
			running:   "Search",
			completed: "Search",
			arguments: `{"path":"/workspace","pattern":"needle"}`,
			output:    `{"matches":[{"file":"main.go","line":3,"content":"needle"}]}`,
			match:     "main.go:3  needle",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			running := transcriptEntry{
				kind:       entryTool,
				tool:       test.tool,
				toolStatus: "running",
				content:    model.formatToolSummary(test.tool, "running", test.arguments),
				arguments:  test.arguments,
			}
			renderedRunning := ansi.Strip(zone.Scan(model.RenderToolEntry(0, running, true)))
			if !strings.Contains(renderedRunning, test.running) || strings.Contains(renderedRunning, "path=") || strings.Contains(renderedRunning, "pattern=") || strings.Contains(renderedRunning, "running") {
				t.Fatalf("running row = %q", renderedRunning)
			}
			if spinner := ansi.Strip(model.spinner.View()); spinner == "" || !strings.Contains(renderedRunning, spinner) {
				t.Fatalf("running row did not render the spinner: %q", renderedRunning)
			}

			details := toolResultDetails(test.tool, test.output)
			if !strings.Contains(details, test.match) {
				t.Fatalf("formatted %s details = %q", test.tool, details)
			}
			completed := transcriptEntry{
				kind:       entryTool,
				tool:       test.tool,
				toolStatus: "completed",
				content:    model.formatToolSummary(test.tool, "completed", test.arguments),
				arguments:  test.arguments,
				details:    details,
			}
			renderedCompleted := ansi.Strip(zone.Scan(model.RenderToolEntry(0, completed, false)))
			if !strings.Contains(renderedCompleted, test.completed) || strings.Contains(renderedCompleted, "path=") || strings.Contains(renderedCompleted, "pattern=") {
				t.Fatalf("completed row = %q", renderedCompleted)
			}
			completed.expanded = true
			drawer := ansi.Strip(zone.Scan(model.RenderToolEntry(0, completed, false)))
			if !strings.Contains(drawer, test.match) {
				t.Fatalf("expanded %s drawer = %q", test.tool, drawer)
			}
		})
	}
}

func TestToolRowsRenderWorkspaceRelativePaths(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	workspace := "/tmp/supremo-test/workspace"
	model := New(nil, workspace, "tool-paths", Options{})
	model.width, model.height = 100, 28
	model.layout()

	if got := model.formatToolSummary("read_file", "completed", `{"path":"/tmp/supremo-test/workspace/internal/ui/model.go"}`); got != "Read internal/ui/model.go" {
		t.Fatalf("in-workspace summary = %q", got)
	}
	if got := model.formatToolSummary("write_file", "completed", `{"path":"`+filepath.Join(home, "notes/todo.txt")+`"}`); got != "Updated ~/notes/todo.txt" {
		t.Fatalf("home summary = %q", got)
	}
	if got := model.formatToolSummary("list_directory", "completed", `{"path":"/opt/data"}`); got != "Listed /opt/data" {
		t.Fatalf("outside summary = %q", got)
	}

	entry := transcriptEntry{
		kind: entryTool, tool: "read_file", toolStatus: "completed",
		arguments: `{"path":"/tmp/supremo-test/workspace/PROJECT.md"}`,
	}
	row := ansi.Strip(zone.Scan(model.RenderToolEntry(0, entry, false)))
	if !strings.Contains(row, "PROJECT.md") || strings.Contains(row, "/tmp/supremo-test/workspace") {
		t.Fatalf("tool row leaked absolute path: %q", row)
	}
	if !strings.Contains(row, "full") {
		t.Fatalf("tool row missing full badge for whole-file read: %q", row)
	}

	rangedEntry := transcriptEntry{
		kind: entryTool, tool: "read_file", toolStatus: "completed",
		arguments: `{"path":"/tmp/supremo-test/workspace/index.html","start_line":60,"end_line":100}`,
	}
	rangedRow := ansi.Strip(zone.Scan(model.RenderToolEntry(1, rangedEntry, false)))
	if !strings.Contains(rangedRow, "index.html") || !strings.Contains(rangedRow, "60-100") {
		t.Fatalf("tool row missing line range: %q", rangedRow)
	}
	if got := model.formatToolSummary("read_file", "completed", rangedEntry.arguments); got != "Read index.html 60-100" {
		t.Fatalf("formatToolSummary with range = %q", got)
	}
}

func TestApprovalDocksAboveFooterWithTranscriptVisible(t *testing.T) {
	model := newTestModel(api.Session{ID: "approval-dock"}, context.Background(), func() {})
	model.width, model.height = 100, 28
	model.layout()
	model.appendEntry(entryAssistant, "earlier transcript context")
	model.approval = approval.NewApprovalModel("execute_command", `{"command":"find internal/ui -type f"}`, rendering.NewStyles())
	model.surface = surfaceApproval
	model.layout()

	body := ansi.Strip(model.bodyView())
	if !strings.Contains(body, "earlier transcript context") {
		t.Fatalf("approval hid the transcript: %q", body)
	}
	if strings.Contains(body, "Permission required") {
		t.Fatal("approval card rendered in the body instead of the composer slot")
	}
	dock := ansi.Strip(model.inputView())
	if !strings.Contains(dock, "Permission required") || !strings.Contains(dock, "Allow once") || !strings.Contains(dock, "Deny") || !strings.Contains(dock, "find internal/ui -type f") {
		t.Fatalf("docked approval card = %q", dock)
	}
	if height := lipgloss.Height(dock); height > model.approvalMaxHeight() {
		t.Fatalf("approval card height %d exceeds budget %d", height, model.approvalMaxHeight())
	}

	view := ansi.Strip(model.View().Content)
	transcriptAt := strings.Index(view, "earlier transcript context")
	cardAt := strings.Index(view, "Permission required")
	footerAt := strings.LastIndex(view, "↑↓ select · enter confirm · esc deny")
	if transcriptAt < 0 || cardAt < 0 || footerAt < 0 || transcriptAt >= cardAt || cardAt >= footerAt {
		t.Fatalf("view ordering transcript=%d card=%d footer=%d", transcriptAt, cardAt, footerAt)
	}
}

func TestToolBatchGroupsInModelOrderAndCollapsesForNextTurn(t *testing.T) {
	model := New(nil, ".", "tool-batch", Options{})
	model.width, model.height = 100, 28
	model.layout()
	model.recordToolEvent(progressEvent{Kind: progressTool, Turn: 1, Step: 2, CallID: "call-1", Tool: "read_file", ToolStatus: "running", Arguments: `{"path":"main.go"}`})
	model.recordToolEvent(progressEvent{Kind: progressTool, Turn: 1, Step: 2, CallID: "call-2", Tool: "execute_command", ToolStatus: "running", Arguments: `{"command":"go","args":["test","./..."]}`})
	model.recordToolEvent(progressEvent{Kind: progressTool, CallID: "call-2", Tool: "execute_command", ToolStatus: "completed", ToolOutput: `{"stdout":"ok\n","exit_code":0}`})
	model.recordToolEvent(progressEvent{Kind: progressTool, CallID: "call-1", Tool: "read_file", ToolStatus: "completed", ToolOutput: `{"path":"main.go","content":"package main"}`})

	indices := model.toolBatchIndices("1:2")
	if len(indices) != 2 || indices[0] >= indices[1] {
		t.Fatalf("batch indices = %v", indices)
	}
	open := ansi.Strip(zone.Scan(model.feed.View()))
	readIndex, commandIndex := strings.Index(open, "Read"), strings.Index(open, "Ran")
	if commandIndex < 0 {
		commandIndex = strings.Index(open, "Run")
	}
	if !strings.Contains(open, "Read 1 file, ran 1 command") || readIndex < 0 || commandIndex < 0 || readIndex > commandIndex || strings.Contains(open, "package main") || strings.Contains(open, "\nok\n") {
		t.Fatalf("open batch = %q", open)
	}

	model.collapseCompletedToolBatches()
	model.rebuildFeed()
	collapsed := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(collapsed, "Read 1 file, ran 1 command") || strings.Contains(collapsed, "Read  main.go") || strings.Contains(collapsed, "Ran   go test ./...") {
		t.Fatalf("collapsed batch = %q", collapsed)
	}
	if !model.toggleLatestToolBatch() || model.collapsedToolBatches["1:2"] {
		t.Fatal("Space-style batch toggle did not reopen the latest group")
	}
	if !model.toggleLatestTool() || !model.entries[indices[1]].expanded {
		t.Fatal("Enter-style tool toggle did not open the latest drawer")
	}
}

func TestNoColorToolRowsUseASCIIWithoutANSI(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	model := New(nil, ".", "ascii-tools", Options{})
	model.width, model.height = 60, 24
	model.entries = []transcriptEntry{
		{kind: entryTool, tool: "read_file", toolStatus: "completed", content: "Read main.go"},
		{kind: entryTool, tool: "execute_command", toolStatus: "completed", content: "Ran go test ./...", arguments: `{"command":"go","args":["test","./..."]}`, details: "ok\nexit 0", expanded: true},
	}
	model.layout()
	rendered := model.View().Content
	if strings.Contains(rendered, "\x1b[") || !strings.Contains(rendered, "OK") || (!strings.Contains(rendered, "Ran") && !strings.Contains(rendered, "Run")) || !strings.Contains(rendered, "go test ./...") {
		t.Fatalf("ASCII tool row = %q", rendered)
	}
}

func TestAssistantMarkdownRendering(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-md", Name: "Test Markdown"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()

	markdownText := "# Plan: make a folder supremo_rudra\n\nState: PLAN_COMPLETED\n\n## Ordered steps\n- [succeeded] make a folder `supremo_rudra`"
	model.appendEntry(entryAssistant, markdownText)
	model.rebuildFeed()

	view := model.feed.View()
	plainView := ansi.Strip(view)
	// Glamour renders headers and formatted markdown rather than verbatim raw '# Plan:'
	if !strings.Contains(plainView, "Plan: make a folder supremo_rudra") {
		t.Fatalf("expected rendered feed to contain header text, got:\n%s", plainView)
	}
	if strings.Contains(plainView, "# Plan: make a folder") {
		t.Fatalf("expected markdown header '# Plan:' to be rendered by Glamour, but found raw text:\n%s", plainView)
	}
}

func TestSpinnerTickDoesNotRebuildHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := newTestModel(api.Session{ID: "spinner-feed"}, ctx, cancel)
	model.width, model.height = 80, 24
	model.appendEntry(entryUser, "first")
	model.appendEntry(entryAssistant, "second")
	model.appendEntry(entryStatus, "Thinking…")
	model.liveEntry = len(model.entries) - 1
	model.active = &activeTask{id: 1, cancel: func() {}}
	model.rebuildFeed()
	historic := model.entries[0].renderedCache
	if historic == "" {
		t.Fatal("expected historical cache")
	}
	tick := model.spinner.Tick()
	if _, ok := tick.(spinner.TickMsg); !ok {
		t.Fatalf("expected spinner.TickMsg, got %T", tick)
	}
	updated, _ := model.Update(tick)
	model = updated.(Model)
	if model.entries[0].renderedCache != historic {
		t.Fatal("spinner tick rebuilt historical transcript entries")
	}
}
func TestLiveActivityRowUpdatesInPlaceAboveToolHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	model := newTestModel(api.Session{ID: "test-live-activity", Name: "Test Live Activity"}, ctx, cancel)
	model.width, model.height = 100, 30
	model.layout()
	model.entries = []transcriptEntry{{kind: entryUser, content: "count the files"}}
	model.active = &activeTask{id: 1, ctx: ctx, cancel: cancel, kind: taskAgent}

	countStatus := func() int {
		n := 0
		for _, entry := range model.entries {
			if entry.kind == entryStatus {
				n++
			}
		}
		return n
	}

	// Narration streams, then a tool starts: one activity row, one tool row.
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Analyzing directory structure for UI files..."})
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "execute_command", ToolStatus: "running",
		Arguments: `{"command":"bash","args":["-c","find internal/ui -type f"]}`,
	})
	if countStatus() != 1 {
		t.Fatalf("expected exactly one intent status row, got %d: %#v", countStatus(), model.entries)
	}
	if !strings.Contains(model.activityText, "Analyzing directory structure") {
		t.Fatalf("activity text not anchored: %q", model.activityText)
	}
	if model.entries[1].kind != entryStatus || model.entries[2].kind != entryTool {
		t.Fatalf("expected intent at index 1 and tool row at index 2, got %#v, %#v", model.entries[1], model.entries[2])
	}

	// More narration, then the next tool starts: the SAME row updates in place.
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Calculating recursive counts..."})
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-2", Tool: "execute_command", ToolStatus: "running",
		Arguments: `{"command":"python3","args":["count.py"]}`,
	})
	if countStatus() != 1 {
		t.Fatalf("repeated narration should update intent row in place, got %d: %#v", countStatus(), model.entries)
	}
	if !strings.Contains(model.activityText, "Calculating recursive counts") {
		t.Fatalf("activity row did not update in place: %q", model.activityText)
	}
	if model.entries[1].content != "Calculating recursive counts..." {
		t.Fatalf("intent line did not update in place: %q", model.entries[1].content)
	}

	// Completed tools accumulate below the activity row.
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-2", Tool: "execute_command", ToolStatus: "completed",
		Arguments: `{"command":"python3","args":["count.py"]}`, ToolOutput: `{"stdout":"3","exit_code":0}`,
	})
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Preparing summary..."})
	if countStatus() != 1 {
		t.Fatalf("expected exactly one intent row after tools, got %d", countStatus())
	}
	tools := 0
	for _, entry := range model.entries {
		if entry.kind == entryTool {
			tools++
		}
	}
	if tools != 2 {
		t.Fatalf("expected 2 persistent tool rows, got %d", tools)
	}

	// Snapshot rebuild mid-run re-anchors the activity row and drops narration.
	messages := []api.Message{
		{ID: "turn-1", Role: "assistant", Parts: []api.MessagePart{
			{Kind: "text", Text: "Calculating recursive counts..."},
			{Kind: "assistant_tool_call", Metadata: json.RawMessage(`{"id":"call-1","name":"execute_command","arguments":{"command":"bash","args":["-c","find internal/ui -type f"]}}`)},
		}},
		{Role: "tool", Parts: []api.MessagePart{
			{Kind: "tool_result", Text: `{"stdout":"file1.go","exit_code":0}`, Metadata: json.RawMessage(`{"tool_name":"execute_command","tool_call_id":"call-1"}`)},
		}},
	}
	restored := model.transcriptFromMessages(messages)
	if len(restored) != 1 || restored[0].kind != entryTool {
		t.Fatalf("expected narration skipped and tool preserved on replay, got %#v", restored)
	}

	// Run end marks the real intent as completed; tools stay.
	model.finishStreaming(entryAssistant, "Here is the breakdown.")
	event := api.Event{Type: api.EventRunEnd, Data: []byte(`{"status":"completed"}`)}
	_ = (&model).applyAPIEvent(event)
	if countStatus() != 1 {
		t.Fatalf("real intent should persist after run end: %#v", model.entries)
	}
	if model.entries[1].content != "Calculating recursive counts..." {
		t.Fatalf("persisted intent content mismatch: %q", model.entries[1].content)
	}
}

func TestCommandRowsStaySingleLine(t *testing.T) {
	model := New(nil, ".", "single-line", Options{})
	model.width, model.height = 100, 28
	model.layout()

	entry := transcriptEntry{
		kind: entryTool, tool: "execute_command", toolStatus: "completed", content: "Ran command",
		arguments: `{"command":"python3 -c","args":["import os\nimport sys\n\nroot = '/workspace'\nfor dirpath, dirnames, filenames in os.walk(root):\n    print(dirpath, len(dirnames), len(filenames))"]}`,
		details:   "workspace 12 40\nexit 0",
	}
	row := ansi.Strip(zone.Scan(model.RenderToolEntry(0, entry, false)))
	if strings.Contains(strings.Split(row, "\n")[0]+"\n", "print(dirpath") {
		t.Fatalf("command row leaked the full multi-line script: %q", row)
	}
	if strings.Count(strings.TrimRight(row, "\n"), "\n") != 0 {
		t.Fatalf("command row spans multiple lines:\n%s", row)
	}
	if !strings.Contains(row, "python3 -c import os") {
		t.Fatalf("command row lost the command head: %q", row)
	}

	entry.expanded = true
	drawer := ansi.Strip(zone.Scan(model.RenderToolEntry(0, entry, false)))
	if !strings.Contains(drawer, "os.walk(root)") {
		t.Fatalf("expanded drawer lost the full command: %q", drawer)
	}
}

func TestInlineIntentLifecycleAndCleanComposer(t *testing.T) {
	model := New(nil, ".", "inline-intent-test", Options{})
	model.width, model.height = 100, 30
	model.layout()

	// 1. When idle, composer has 3 lines: rule, input prompt, and status line.
	input := model.inputView()
	lines := strings.Split(input, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines in inputView (rule, prompt, status), got %d lines:\n%s", len(lines), input)
	}

	// 2. Cursor Y is always at composerTopRow + 1 (on prompt row).
	cursorIdle := model.nativeComposerCursor()
	if cursorIdle == nil || cursorIdle.Y != model.composerTopRow+1 {
		t.Fatalf("idle cursor Y = %v, want %d", cursorIdle, model.composerTopRow+1)
	}

	// 3. When a task starts, an entryStatus is created directly under entryUser.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model.ctx = ctx
	_ = model.startTask("count the files")

	if len(model.entries) < 2 {
		t.Fatalf("expected at least 2 entries (user and intent), got %d", len(model.entries))
	}
	if model.entries[0].kind != entryUser || model.entries[1].kind != entryStatus {
		t.Fatalf("expected entryUser followed by entryStatus, got %#v", model.entries)
	}
	if model.entries[1].content != "Thinking…" && model.entries[1].content != "Working..." {
		t.Fatalf("expected initial intent text, got %q", model.entries[1].content)
	}

	// 4. Intent updates in-place when new intent arrives from model.
	model.setStatus("Counting files in all folders…")
	if model.entries[1].content != "Counting files in all folders…" {
		t.Fatalf("intent line did not update in place: %q", model.entries[1].content)
	}
	if len(model.entries) != 2 {
		t.Fatalf("expected entry count to remain 2, got %d", len(model.entries))
	}

	// 5. While active, composer remains clean (3 lines) and cursor stays stable.
	activeInput := model.inputView()
	if len(strings.Split(activeInput, "\n")) != 3 {
		t.Fatalf("expected composer to remain 3 lines during active turn, got:\n%s", activeInput)
	}
	_ = model.input.Focus()
	cursorActive := model.nativeComposerCursor()
	if cursorActive == nil || cursorActive.Y != model.composerTopRow+1 {
		t.Fatalf("active cursor Y = %v, want %d", cursorActive, model.composerTopRow+1)
	}

	// 6. Tools run and snapshot refreshes mid-run: intent line stays at index 1 directly under entryUser.
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "execute_command", ToolStatus: "running",
		Arguments: `{"command":"bash","args":["-c","find . -type f | wc -l"]}`,
	})
	midRunSnapshot := api.SessionSnapshot{
		Session: api.Session{ID: "inline-intent-test"},
		Messages: []api.Message{
			{Role: "user", Parts: []api.MessagePart{{Kind: "text", Text: "count the files"}}},
			{Role: "tool", Parts: []api.MessagePart{{Kind: "tool_result", Text: `{"stdout":"42","exit_code":0}`, Metadata: json.RawMessage(`{"tool_call_id":"call-1","tool_name":"execute_command"}`)}}},
		},
		Runs: []api.Run{{RunID: "run-1", Status: "running"}},
	}
	model.applySnapshot(midRunSnapshot)
	if len(model.entries) != 3 {
		t.Fatalf("expected 3 entries after snapshot (user, intent, tool), got %d: %#v", len(model.entries), model.entries)
	}
	if model.entries[0].kind != entryUser || model.entries[1].kind != entryStatus || model.entries[2].kind != entryTool {
		t.Fatalf("expected entryUser -> entryStatus -> entryTool, got kinds: %v, %v, %v", model.entries[0].kind, model.entries[1].kind, model.entries[2].kind)
	}
	if model.entries[1].content != "Counting files in all folders…" {
		t.Fatalf("intent text lost across snapshot: %q", model.entries[1].content)
	}
	if model.intentEntry != 1 || model.liveEntry != 1 {
		t.Fatalf("intentEntry=%d, liveEntry=%d, want 1, 1", model.intentEntry, model.liveEntry)
	}
	liveRendered := model.renderEntry(1, model.entries[1])
	if !strings.Contains(liveRendered, model.spinner.View()) {
		t.Fatalf("expected live spinner in intent row, got: %q", liveRendered)
	}

	// 7. When run ends, ephemeral in-flight intent is cleanly pruned (no lingering "✓ Working...").
	event := api.Event{Type: api.EventRunEnd, Data: []byte(`{"status":"completed"}`)}
	_ = (&model).applyAPIEvent(event)
	foundEphemeral := false
	for _, entry := range model.entries {
		if entry.kind == entryStatus && isEphemeralIntent(entry.content) {
			foundEphemeral = true
		}
	}
	if foundEphemeral {
		t.Fatalf("ephemeral intent should be pruned on run completion: %#v", model.entries)
	}

	// 8. Subsequent snapshot refresh keeps the transcript clean without injecting stale completed intent rows.
	finalSnapshot := api.SessionSnapshot{
		Session:  api.Session{ID: "inline-intent-test"},
		Messages: midRunSnapshot.Messages,
		Runs:     []api.Run{{RunID: "run-1", Status: "completed"}},
	}
	model.applySnapshot(finalSnapshot)
	for _, entry := range model.entries {
		if entry.kind == entryStatus && isEphemeralIntent(entry.content) {
			t.Fatalf("snapshot refresh must not re-inject completed intent: %#v", model.entries)
		}
	}

	// 9. When next task starts, a fresh live intent (Thinking…) starts for the new turn.
	_ = model.startTask("second prompt")
	latestIntent := model.entries[len(model.entries)-1]
	if latestIntent.kind != entryStatus || (latestIntent.content != "Thinking…" && latestIntent.content != "Working...") {
		t.Fatalf("expected fresh live intent for new turn, got: %#v", latestIntent)
	}
}

func TestSupremoTurnHierarchyGrouping(t *testing.T) {
	model := New(nil, ".", "turn-hierarchy-test", Options{})
	model.width, model.height = 100, 30
	model.layout()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model.ctx = ctx

	// 1. Start task: active intent rendered under Supremo header
	_ = model.startTask("count files")
	initialView := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(initialView, "You") || !strings.Contains(initialView, "count files") {
		t.Fatalf("expected user prompt in feed:\n%s", initialView)
	}
	if !strings.Contains(initialView, "Supremo") || !strings.Contains(initialView, "Thinking…") {
		t.Fatalf("expected Supremo heading with Thinking…:\n%s", initialView)
	}

	// 2. Tool runs: tools render in tree under Supremo
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "read_file", ToolStatus: "running",
		Arguments: `{"path":"main.go"}`,
	})
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "read_file", ToolStatus: "completed",
		ToolOutput: `{"path":"main.go","content":"package main"}`,
	})
	toolView := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(toolView, "Supremo") || !strings.Contains(toolView, "Read") || !strings.Contains(toolView, "main.go") {
		t.Fatalf("expected tool under Supremo:\n%s", toolView)
	}
	// Verify no "Working..." or duplicate running lines
	if strings.Contains(toolView, "Working...") || strings.Contains(toolView, "Working…") {
		t.Fatalf("unexpected Working text in tool view:\n%s", toolView)
	}

	// 3. Assistant text streams under Supremo without repeating Supremo label
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "There are 42 files."})
	model.finishStreaming(entryAssistant, "There are 42 files.")
	event := api.Event{Type: api.EventRunEnd, Data: []byte(`{"status":"completed"}`)}
	_ = (&model).applyAPIEvent(event)

	finalView := ansi.Strip(zone.Scan(model.feed.View()))
	if strings.Count(finalView, "Supremo") != 1 {
		t.Fatalf("expected exactly one Supremo label for the turn, got %d:\n%s", strings.Count(finalView, "Supremo"), finalView)
	}
	if !strings.Contains(finalView, "There are 42 files.") {
		t.Fatalf("expected assistant response in final view:\n%s", finalView)
	}
	if strings.Contains(finalView, "Working") {
		t.Fatalf("final view must not contain any Working artifacts:\n%s", finalView)
	}
}

func TestFullTurnHierarchyWithThoughtsIntentAndTools(t *testing.T) {
	model := New(nil, ".", "hierarchy-test", Options{})
	model.width, model.height = 100, 30
	model.layout()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model.ctx = ctx

	// 1. User submits prompt
	_ = model.startTask("find authentication routes")

	// 2. Model begins thinking (reasoning deltas stream in)
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: "Let me search the codebase for auth routes."})
	thinkingView := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(thinkingView, "Supremo") || !strings.Contains(thinkingView, "Thinking…") || !strings.Contains(thinkingView, "Let me search the codebase") {
		t.Fatalf("expected Supremo heading with live Thinking block:\n%s", thinkingView)
	}

	// 3. Model streams its intent line before invoking a tool
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Inspecting internal/auth directory for routes..."})

	// 4. Tool executes (thinking collapses, narration folds into intent)
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "read_file", ToolStatus: "running",
		Arguments: `{"path":"internal/auth/routes.go"}`,
	})
	_ = model.applyProgress(progressEvent{
		Kind: progressTool, CallID: "call-1", Tool: "read_file", ToolStatus: "completed",
		ToolOutput: `{"content":"package auth\nfunc RegisterRoutes() {}"}`,
	})

	midView := ansi.Strip(zone.Scan(model.feed.View()))
	if strings.Count(midView, "Supremo") != 1 {
		t.Fatalf("expected exactly one Supremo label mid-turn, got %d:\n%s", strings.Count(midView, "Supremo"), midView)
	}
	if !strings.Contains(midView, "Thought for") || !strings.Contains(midView, "ctrl+o transcript") {
		t.Fatalf("expected collapsed thought block under Supremo:\n%s", midView)
	}
	if !strings.Contains(midView, "Inspecting internal/auth directory for routes...") {
		t.Fatalf("expected intent line under Supremo:\n%s", midView)
	}
	if !strings.Contains(midView, "Read") || !strings.Contains(midView, "internal/auth/routes.go") {
		t.Fatalf("expected tool tree under Supremo:\n%s", midView)
	}

	// 5. Final assistant response streams and run ends
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "The auth routes are registered in internal/auth/routes.go."})
	model.finishStreaming(entryAssistant, "The auth routes are registered in internal/auth/routes.go.")
	event := api.Event{Type: api.EventRunEnd, Data: []byte(`{"status":"completed"}`)}
	_ = (&model).applyAPIEvent(event)

	finalView := ansi.Strip(zone.Scan(model.feed.View()))
	youIdx := strings.Index(finalView, "You")
	supremoIdx := strings.Index(finalView, "Supremo")
	thoughtIdx := strings.Index(finalView, "Thought for")
	intentIdx := strings.Index(finalView, "Inspecting internal/auth")
	toolIdx := strings.Index(finalView, "Read")
	responseIdx := strings.Index(finalView, "The auth routes are registered")

	if !(youIdx < supremoIdx && supremoIdx < thoughtIdx && thoughtIdx < intentIdx && intentIdx < toolIdx && toolIdx < responseIdx) {
		t.Fatalf("hierarchy order violation in final view:\n%s\nindices: You=%d Supremo=%d Thought=%d Intent=%d Tool=%d Response=%d",
			finalView, youIdx, supremoIdx, thoughtIdx, intentIdx, toolIdx, responseIdx)
	}

	// 6. Snapshot reconciliation retains thoughts and intent
	snapshot := api.SessionSnapshot{
		Session: api.Session{ID: "hierarchy-test"},
		Messages: []api.Message{
			{Role: "user", Parts: []api.MessagePart{{Kind: "text", Text: "find authentication routes"}}},
			{Role: "assistant", Parts: []api.MessagePart{
				{Kind: "assistant_tool_call", Metadata: json.RawMessage(`{"id":"call-1","name":"read_file","arguments":{"path":"internal/auth/routes.go"}}`)},
			}},
			{Role: "tool", Parts: []api.MessagePart{
				{Kind: "tool_result", Text: `{"content":"package auth"}`, Metadata: json.RawMessage(`{"tool_call_id":"call-1","tool_name":"read_file"}`)},
			}},
			{Role: "assistant", Parts: []api.MessagePart{{Kind: "text", Text: "The auth routes are registered in internal/auth/routes.go."}}},
		},
		Runs: []api.Run{{RunID: "run-1", Status: "completed"}},
	}
	model.applySnapshot(snapshot)

	reconciledView := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(reconciledView, "Thought for") {
		t.Fatalf("thought block lost after snapshot reconciliation:\n%s", reconciledView)
	}
	if !strings.Contains(reconciledView, "Inspecting internal/auth") {
		t.Fatalf("intent line lost after snapshot reconciliation:\n%s", reconciledView)
	}

	// 7. Opening details on the transcript expands the latest thought
	opened, _ := model.openLatestToolDetails()
	if !opened {
		t.Fatalf("openLatestToolDetails failed to expand thought")
	}
	expandedView := ansi.Strip(zone.Scan(model.feed.View()))
	if !strings.Contains(expandedView, "Thought for") || !strings.Contains(expandedView, "Let me search the codebase") {
		t.Fatalf("thought body not visible after expanding it:\n%s", expandedView)
	}
}

func TestComposerPlanModeCursorOffset(t *testing.T) {
	model := newMentionTestModel(t, t.TempDir())
	model.width, model.height = 100, 30
	model.layout()
	_ = model.input.Focus()

	// 1. In standard mode, empty composer cursor X is after the prompt ("> " or "❯ ").
	cursorNormal := model.nativeComposerCursor()
	if cursorNormal == nil {
		t.Fatal("expected non-nil cursor in normal mode")
	}
	expectedNormalX := model.composerPromptWidth()
	if cursorNormal.X != expectedNormalX {
		t.Fatalf("normal mode cursor X = %d, want %d", cursorNormal.X, expectedNormalX)
	}

	// 2. In plan mode, prompt includes "plan" prefix, so cursor X must start after "plan > ".
	model.setPlanDraft(true)
	_ = model.input.Focus()
	cursorPlan := model.nativeComposerCursor()
	if cursorPlan == nil {
		t.Fatal("expected non-nil cursor in plan mode")
	}
	expectedPlanX := model.composerPromptWidth()
	if expectedPlanX <= expectedNormalX {
		t.Fatalf("expected plan mode prompt width (%d) to be wider than normal (%d)", expectedPlanX, expectedNormalX)
	}
	if cursorPlan.X != expectedPlanX {
		t.Fatalf("plan mode cursor X = %d, want %d (cursor was overlapping 'plan' prompt)", cursorPlan.X, expectedPlanX)
	}

	// 3. When text is typed in plan mode, cursor X advances accordingly.
	model.input.SetValue("refactor auth")
	model.input.CursorEnd()
	cursorPlanWithText := model.nativeComposerCursor()
	if cursorPlanWithText == nil {
		t.Fatal("expected non-nil cursor in plan mode with text")
	}
	if cursorPlanWithText.X != expectedPlanX+len("refactor auth") {
		t.Fatalf("plan mode cursor with text X = %d, want %d", cursorPlanWithText.X, expectedPlanX+len("refactor auth"))
	}
}

func newThinkingTestModel(t *testing.T, width int) Model {
	t.Helper()
	model := New(nil, ".", "thinking-test", Options{})
	model.width, model.height = width, 30
	model.layout()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	model.ctx = ctx
	_ = model.startTask("explain the auth flow")
	return model
}

func thoughtIndex(t *testing.T, model Model) int {
	t.Helper()
	for i, entry := range model.entries {
		if entry.kind == entryThought {
			return i
		}
	}
	t.Fatal("no thought entry in transcript")
	return -1
}

// assertThoughtWithinWidth checks the renderer's own output, not the
// viewport, because the viewport soft-wraps and would hide an overflow.
func assertThoughtWithinWidth(t *testing.T, model *Model, state string) {
	t.Helper()
	index := thoughtIndex(t, *model)
	model.entries[index].dirty = true
	width := model.contentWidth()
	for _, line := range strings.Split(ansi.Strip(model.renderEntry(index, model.entries[index])), "\n") {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("%s thought line is %d cells, wider than %d:\n%q", state, got, width, line)
		}
	}
}

func TestThoughtLinesStayWithinContentWidth(t *testing.T) {
	model := newThinkingTestModel(t, 60)
	long := strings.Repeat("the router registers middleware before handlers ", 9) + strings.Repeat("x", 150)
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: long})
	assertThoughtWithinWidth(t, &model, "live")

	index := thoughtIndex(t, model)
	model.entries[index].expanded = true
	assertThoughtWithinWidth(t, &model, "live expanded")

	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Answer."})
	assertThoughtWithinWidth(t, &model, "collapsed")

	model.toggleTranscriptMode()
	assertThoughtWithinWidth(t, &model, "transcript")
}

func TestFinishedThoughtRendersMarkdownWithoutRawSyntax(t *testing.T) {
	model := newThinkingTestModel(t, 100)
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: "<thought>**Plan**\n\n1. read `routes.go`\n2. check the middleware</thought>"})
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Done."})
	model.toggleTranscriptMode()

	view := ansi.Strip(model.feed.View())
	for _, raw := range []string{"**", "<thought>", "</thought>", "`routes.go`"} {
		if strings.Contains(view, raw) {
			t.Fatalf("finished thought leaked raw %q:\n%s", raw, view)
		}
	}
	if !strings.Contains(view, "Plan") || !strings.Contains(view, "routes.go") || !strings.Contains(view, "check the middleware") {
		t.Fatalf("finished thought lost its text:\n%s", view)
	}
}

func TestLiveThoughtPreviewShowsOnlyNewestLines(t *testing.T) {
	model := newThinkingTestModel(t, 100)
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf("step %02d", i))
	}
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: strings.Join(lines, "\n")})

	view := ansi.Strip(model.feed.View())
	if !strings.Contains(view, "Thinking…") || !strings.Contains(view, "step 18") || !strings.Contains(view, "step 20") {
		t.Fatalf("live preview should show the newest lines:\n%s", view)
	}
	if strings.Contains(view, "step 17") || strings.Contains(view, "step 01") {
		t.Fatalf("live preview should hide older lines:\n%s", view)
	}

	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Answer."})
	view = ansi.Strip(model.feed.View())
	if !strings.Contains(view, "Thought for") || strings.Contains(view, "step 20") {
		t.Fatalf("finished thought should collapse to one line:\n%s", view)
	}
}

func TestThoughtDeltasCoalesceUntilFlush(t *testing.T) {
	model := newThinkingTestModel(t, 100)
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: "first "})
	// Pin the last flush in the future so every later delta lands inside one
	// frame regardless of machine speed.
	model.thoughtLastTick = time.Now().Add(time.Hour)
	for i := 0; i < 200; i++ {
		_ = model.applyProgress(progressEvent{Kind: progressThought, Message: "w "})
	}
	index := thoughtIndex(t, model)
	if model.entries[index].content != "first " || model.thoughtBuffer == "" {
		t.Fatalf("deltas inside one frame should stay buffered: content=%q buffered=%d", model.entries[index].content, len(model.thoughtBuffer))
	}

	updated, _ := model.Update(streamFlushMsg{})
	model = updated.(Model)
	want := "first " + strings.Repeat("w ", 200)
	if got := model.entries[thoughtIndex(t, model)].content; got != want || model.thoughtBuffer != "" {
		t.Fatalf("flush lost reasoning text: got %d bytes, want %d", len(got), len(want))
	}
}

func TestCtrlOTranscriptModeExpandsAndEscReturns(t *testing.T) {
	model := newThinkingTestModel(t, 100)
	_ = model.applyProgress(progressEvent{Kind: progressThought, Message: "check the handlers first"})
	_ = model.applyProgress(progressEvent{Kind: progressStream, Message: "Answer."})
	if view := ansi.Strip(model.feed.View()); strings.Contains(view, "check the handlers first") {
		t.Fatalf("compact view should collapse the thought:\n%s", view)
	}

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	model = updated.(Model)
	if !model.transcriptMode || !strings.Contains(ansi.Strip(model.feed.View()), "check the handlers first") {
		t.Fatalf("ctrl+o should open the transcript with the thought expanded:\n%s", ansi.Strip(model.feed.View()))
	}
	if footer := ansi.Strip(model.FooterView()); !strings.Contains(footer, "transcript") {
		t.Fatalf("transcript footer missing:\n%s", footer)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(Model)
	if model.transcriptMode || model.active == nil {
		t.Fatalf("esc should leave transcript mode without stopping the run: transcript=%t active=%t", model.transcriptMode, model.active != nil)
	}
}
