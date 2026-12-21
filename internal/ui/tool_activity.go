package ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

const maxVisibleToolLines = 8

type toolFamily int

const (
	toolOther toolFamily = iota
	toolCommand
	toolRead
	toolWrite
	toolSearch
	toolList
	toolCreate
	toolDelete
	toolRename
	toolGit
	toolWeb
	toolAgent
)

func toolFamilyFor(tool string) toolFamily {
	switch tool {
	case "execute_command", "local_shell":
		return toolCommand
	case "read_file", "file_info":
		return toolRead
	case "write_file", "replace_in_file":
		return toolWrite
	case "glob", "grep", "search_file_name", "search_text", "find_symbol", "find_references", "repository_query":
		return toolSearch
	case "list_directory":
		return toolList
	case "create_directory":
		return toolCreate
	case "delete_file":
		return toolDelete
	case "rename_file":
		return toolRename
	case "git_status", "git_diff", "git_log":
		return toolGit
	case "web_fetch", "web_search":
		return toolWeb
	case "subagent", "list_agents", "send_message", "wait_agent", "interrupt_agent":
		return toolAgent
	default:
		return toolOther
	}
}

func (m Model) toolIcon(tool string) string {
	symbol, fallback, style := "·", "-", m.styles.Tool
	switch toolFamilyFor(tool) {
	case toolCommand:
		symbol, fallback, style = "$", "$", m.styles.ToolCommand
	case toolRead:
		symbol, fallback, style = "◫", "R", m.styles.ToolRead
	case toolWrite:
		symbol, fallback, style = "✎", "W", m.styles.ToolWrite
	case toolSearch:
		symbol, fallback, style = "⌕", "S", m.styles.ToolSearch
	case toolList:
		symbol, fallback, style = "☰", "L", m.styles.ToolRead
	case toolCreate:
		symbol, fallback, style = "+", "+", m.styles.ToolWrite
	case toolDelete:
		symbol, fallback, style = "−", "-", m.styles.ToolFailure
	case toolRename:
		symbol, fallback, style = "↪", ">", m.styles.ToolWrite
	case toolGit:
		symbol, fallback, style = "±", "G", m.styles.ToolGit
	case toolWeb:
		symbol, fallback, style = "↗", "W", m.styles.ToolRead
	case toolAgent:
		symbol, fallback, style = "◇", "A", m.styles.ToolAgent
	}
	return style.Width(2).Render(m.glyph(symbol, fallback))
}

// formatToolSummary produces a clean, high-signal single line summary for a tool execution.
func (m Model) formatToolSummary(tool, status, arguments string) string {
	path := prettyPath(toolLocation(arguments), m.workspace)
	switch tool {
	case "read_file":
		summary := withTarget("Read", path)
		startLine := toolIntArgument(arguments, "start_line")
		endLine := toolIntArgument(arguments, "end_line")
		if startLine > 0 && endLine > 0 {
			return fmt.Sprintf("%s %d-%d", summary, startLine, endLine)
		} else if startLine > 0 {
			return fmt.Sprintf("%s %d+", summary, startLine)
		} else if endLine > 0 {
			return fmt.Sprintf("%s 1-%d", summary, endLine)
		}
		return summary
	case "write_file", "replace_in_file":
		return withTarget("Updated", path)
	case "delete_file":
		return withTarget("Removed", path)
	case "rename_file":
		return "Renamed files"
	case "create_directory":
		return withTarget("Created folder", path)
	case "list_directory":
		return withTarget("Listed", path)
	case "glob":
		if strings.EqualFold(status, "completed") {
			return "Found"
		}
		return "Finding"
	case "grep":
		if strings.EqualFold(status, "completed") {
			return "Searched"
		}
		return "Searching"
	case "search_file_name":
		return withTarget("Found files", quotedToolTarget(firstToolArg(arguments, "pattern", "query")))
	case "search_text":
		return withTarget("Searched", quotedToolTarget(firstToolArg(arguments, "pattern", "query")))
	case "find_symbol":
		return withTarget("Found symbol", quotedToolTarget(toolArgument(arguments, "symbol")))
	case "find_references":
		return withTarget("Found references to", quotedToolTarget(toolArgument(arguments, "symbol")))
	case "repository_query":
		return withTarget("Queried repository", quotedToolTarget(toolArgument(arguments, "query")))
	case "git_status":
		return "Checked git status"
	case "git_diff":
		return "Reviewed git diff"
	case "git_log":
		return "Read git log"
	case "execute_command", "local_shell":
		if status == "running" {
			return "Running command…"
		}
		return "Ran command"
	case "subagent":
		return withTarget("Delegated", quotedToolTarget(toolArgument(arguments, "label")))
	case "list_agents":
		return "Listed agents"
	case "send_message":
		return withTarget("Messaged agent", quotedToolTarget(firstToolArg(arguments, "agent_id", "id")))
	case "wait_agent":
		return withTarget("Waited for agent", quotedToolTarget(firstToolArg(arguments, "agent_id", "id")))
	case "interrupt_agent":
		return withTarget("Interrupted agent", quotedToolTarget(firstToolArg(arguments, "agent_id", "id")))
	case "web_fetch":
		return "Fetched " + truncate(toolArgument(arguments, "url"), 50)
	case "web_search":
		return "Searched " + truncate(toolArgument(arguments, "query"), 50)
	default:
		return strings.ReplaceAll(tool, "_", " ")
	}
}

// toolVerb returns a fixed-width verb label for the tool row.
func toolVerb(tool, status string, live bool) string {
	state := strings.ToLower(status)
	isDone := state == "completed" || state == "approved"
	switch toolFamilyFor(tool) {
	case toolRead, toolList:
		return "Read  "
	case toolWrite, toolCreate:
		return "Write "
	case toolDelete:
		if isDone {
			return "Removed"
		}
		return "Remove"
	case toolRename:
		if isDone {
			return "Renamed"
		}
		return "Rename"
	case toolCommand:
		if isDone {
			return "Ran   "
		}
		return "Run   "
	case toolSearch:
		return "Search"
	case toolGit:
		return "Git   "
	case toolWeb:
		return "Fetch "
	case toolAgent:
		return "Agent "
	default:
		return "Tool  "
	}
}

// toolTarget extracts the human-readable target (path basename, command, query).
func (m Model) toolTarget(tool, arguments string) string {
	switch toolFamilyFor(tool) {
	case toolRead, toolWrite, toolCreate, toolDelete, toolList:
		if path := toolLocation(arguments); path != "" {
			return prettyPath(path, m.workspace)
		}
	case toolCommand:
		if cmd := toolArgument(arguments, "command"); cmd != "" {
			if args := toolArguments(arguments, "args"); len(args) > 0 {
				return cmd + " " + strings.Join(args, " ")
			}
			return cmd
		}
	case toolSearch:
		if q := firstToolArg(arguments, "pattern", "query"); q != "" {
			return `"` + q + `"`
		}
	}
	return strings.ReplaceAll(tool, "_", " ")
}

// toolLocation extracts the primary file or directory path from JSON arguments.
func toolLocation(arguments string) string {
	for _, name := range []string{"path", "directory"} {
		if value := toolArgument(arguments, name); value != "" {
			return value
		}
	}
	return ""
}

func firstToolArg(arguments string, names ...string) string {
	for _, name := range names {
		if value := toolArgument(arguments, name); value != "" {
			return value
		}
	}
	return ""
}

// toolArgument parses a single string field from JSON arguments.
func toolArgument(arguments, key string) string {
	start := strings.Index(arguments, "{")
	if start < 0 {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(arguments[start:]), &payload) != nil {
		return ""
	}
	if value, ok := payload[key].(string); ok {
		return value
	}
	return ""
}

// toolIntArgument parses an integer field from JSON arguments.
func toolIntArgument(arguments, key string) int {
	start := strings.Index(arguments, "{")
	if start < 0 {
		return 0
	}
	var payload map[string]any
	if json.Unmarshal([]byte(arguments[start:]), &payload) != nil {
		return 0
	}
	if val, ok := payload[key]; ok {
		switch v := val.(type) {
		case float64:
			return int(v)
		case int:
			return v
		case string:
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}

func (m Model) toolRangeBadge(tool, arguments string) string {
	if tool != "read_file" {
		return ""
	}
	startLine := toolIntArgument(arguments, "start_line")
	endLine := toolIntArgument(arguments, "end_line")
	var text string
	if startLine > 0 && endLine > 0 {
		text = fmt.Sprintf("%d-%d", startLine, endLine)
	} else if startLine > 0 {
		text = fmt.Sprintf("%d+", startLine)
	} else if endLine > 0 {
		text = fmt.Sprintf("1-%d", endLine)
	} else {
		text = "full"
	}
	return m.styles.RangeBadge.Render(text)
}

// toolArguments parses an array of string fields from JSON arguments.
func toolArguments(arguments, key string) []string {
	start := strings.Index(arguments, "{")
	if start < 0 {
		return nil
	}
	var payload map[string]any
	if json.Unmarshal([]byte(arguments[start:]), &payload) != nil {
		return nil
	}
	items, ok := payload[key].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range items {
		if text, ok := item.(string); ok && text != "" {
			out = append(out, text)
		}
	}
	return out
}

func withTarget(action, target string) string {
	if target == "" {
		return action
	}
	return fmt.Sprintf("%s %s", action, target)
}

func quotedToolTarget(target string) string {
	if target == "" {
		return ""
	}
	return fmt.Sprintf("%q", target)
}

// ToolStatusBadge returns a semantic, styled badge for the tool status.
func (m Model) ToolStatusBadge(status string, live bool) string {
	state := strings.ToLower(status)
	switch {
	case live || state == "running":
		return m.styles.ToolRunning.Render(m.spinner.View())
	case state == "completed" || state == "approved":
		return m.styles.ToolSuccess.Render(m.glyph("✓", "OK"))
	case state == "dry run":
		return m.styles.Warning.Render(m.glyph("○", "-") + " dry run")
	case state == "canceled" || state == "timed out":
		return m.styles.Warning.Render(m.glyph("×", "X") + " " + state)
	case state == "failed" || state == "denied":
		return m.styles.ToolFailure.Render(m.glyph("✗", "X"))
	case state == "waiting approval":
		return m.styles.Warning.Render("? approval")
	case state == "queued":
		return m.styles.Muted.Render(m.glyph("○", "-") + " queued")
	default:
		if state == "" {
			state = "queued"
		}
		return m.styles.Muted.Render(m.glyph("○", "-") + " " + state)
	}
}

func (m Model) toolBatchIndices(batchID string) []int {
	if batchID == "" {
		return nil
	}
	indices := make([]int, 0, 4)
	for index := range m.entries {
		if m.entries[index].kind == entryTool && m.entries[index].toolBatchID == batchID {
			indices = append(indices, index)
		}
	}
	return indices
}

func (m Model) renderToolBatch(indices []int) string {
	if len(indices) == 0 {
		return ""
	}
	batchID := m.entries[indices[0]].toolBatchID
	collapsed := m.collapsedToolBatches[batchID] && !m.transcriptMode
	status := m.ToolStatusBadge(toolBatchStatus(m.entries, indices), false)
	summary := toolBatchSummary(m.entries, indices)

	var totalDuration time.Duration
	for _, idx := range indices {
		totalDuration += m.entries[idx].duration
	}
	meta := ""
	if totalDuration > 0 {
		meta = formatDuration(totalDuration)
	}

	left := "  " + status + " " + m.styles.ToolVerb.Render("Tools ") + "  " + m.styles.Text.Render(summary)
	header := left
	if meta != "" {
		leftWidth := ansi.StringWidth(left)
		metaWidth := ansi.StringWidth(meta)
		gap := max(2, m.contentWidth()-leftWidth-metaWidth-4)
		header = left + strings.Repeat(" ", gap) + m.styles.ToolTime.Render(meta)
	}
	header = zone.Mark(fmt.Sprintf("tool-batch-%d", indices[0]), header)
	if collapsed {
		return header
	}
	var children []string
	for _, index := range indices {
		raw := m.renderToolEntry(index, m.entries[index], m.active != nil && index == m.liveEntry, false)
		children = append(children, strings.Split(strings.TrimPrefix(raw, "  "), "\n")...)
	}
	return header + "\n" + m.nestUnder(children)
}

// nestUnder hangs rows beneath a parent row with a result connector on the
// first line, the way a terminal transcript shows output under a command.
func (m Model) nestUnder(lines []string) string {
	connector := m.styles.Muted.Render(m.glyph("⎿", "|"))
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if i == 0 {
			out = append(out, "  "+connector+" "+line)
			continue
		}
		out = append(out, "    "+line)
	}
	return strings.Join(out, "\n")
}

// renderSingleToolTree formats one tool row with its details nested beneath it.
func (m Model) renderSingleToolTree(index int) string {
	entry := m.entries[index]
	live := m.active != nil && index == m.liveEntry
	row := m.renderToolEntry(index, entry, live, false)
	lines := strings.Split(row, "\n")
	if len(lines) == 1 {
		return lines[0]
	}
	details := make([]string, 0, len(lines)-1)
	for _, line := range lines[1:] {
		details = append(details, strings.TrimPrefix(line, "  "))
	}
	return lines[0] + "\n" + m.nestUnder(details)
}

func (m Model) batchIconTool(indices []int) string {
	for _, family := range []toolFamily{toolWrite, toolCreate, toolRename, toolDelete, toolCommand, toolSearch, toolRead, toolList, toolGit, toolWeb, toolAgent} {
		for _, index := range indices {
			if toolFamilyFor(m.entries[index].tool) == family {
				return m.entries[index].tool
			}
		}
	}
	return m.entries[indices[0]].tool
}

func toolBatchSummary(entries []transcriptEntry, indices []int) string {
	counts := make(map[toolFamily]int)
	for _, index := range indices {
		counts[toolFamilyFor(entries[index].tool)]++
	}
	parts := make([]string, 0, 6)
	changes := counts[toolWrite] + counts[toolCreate] + counts[toolRename] + counts[toolDelete]
	if changes > 0 {
		parts = append(parts, countedAction(changes, "edited 1 file", "edited %d files"))
	}
	reads := counts[toolRead] + counts[toolList]
	if reads > 0 {
		parts = append(parts, countedAction(reads, "read 1 file", "read %d files"))
	}
	if count := counts[toolSearch]; count > 0 {
		parts = append(parts, countedAction(count, "ran 1 search", "ran %d searches"))
	}
	if count := counts[toolCommand]; count > 0 {
		parts = append(parts, countedAction(count, "ran 1 command", "ran %d commands"))
	}
	if count := counts[toolGit]; count > 0 {
		parts = append(parts, countedAction(count, "inspected Git", "ran %d Git inspections"))
	}
	if count := counts[toolWeb]; count > 0 {
		parts = append(parts, countedAction(count, "fetched 1 page", "fetched %d pages"))
	}
	if count := counts[toolAgent]; count > 0 {
		parts = append(parts, countedAction(count, "used 1 subagent", "used %d subagents"))
	}
	if count := counts[toolOther]; count > 0 {
		parts = append(parts, countedAction(count, "ran 1 tool", "ran %d tools"))
	}
	if len(parts) == 0 {
		return "Tool activity"
	}
	parts[0] = strings.ToUpper(parts[0][:1]) + parts[0][1:]
	return strings.Join(parts, ", ")
}

func countedAction(count int, singular, plural string) string {
	if count == 1 {
		return singular
	}
	return fmt.Sprintf(plural, count)
}

func toolBatchStatus(entries []transcriptEntry, indices []int) string {
	status := "completed"
	for _, index := range indices {
		switch strings.ToLower(entries[index].toolStatus) {
		case "failed", "denied":
			return entries[index].toolStatus
		case "waiting approval":
			status = "waiting approval"
		case "running", "queued":
			if status != "waiting approval" {
				status = entries[index].toolStatus
			}
		case "canceled", "timed out":
			if status == "completed" {
				status = entries[index].toolStatus
			}
		}
	}
	return status
}

// RenderToolEntry formats a tool transcript row with clean visual hierarchy and click zones.
func (m Model) RenderToolEntry(index int, entry transcriptEntry, live bool) string {
	return m.renderToolEntry(index, entry, live, false)
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < 100*time.Millisecond {
		return "0.1s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// oneLineTarget flattens multi-line tool targets (e.g. heredoc-style shell
// commands) so a transcript row never spans multiple lines, then fits it to
// the space left of the row by badge, verb, and right-aligned meta.
func oneLineTarget(target string) string {
	if !strings.ContainsAny(target, "\r\n\t") {
		return target
	}
	return strings.Join(strings.Fields(target), " ")
}

func (m Model) renderToolEntry(index int, entry transcriptEntry, live, nested bool) string {
	badge := m.ToolStatusBadge(entry.toolStatus, live)
	verb := toolVerb(entry.tool, entry.toolStatus, live)
	target := oneLineTarget(m.toolTarget(entry.tool, entry.arguments))

	labelStyle := m.styles.Text
	if strings.EqualFold(entry.toolStatus, "completed") || strings.EqualFold(entry.toolStatus, "approved") {
		labelStyle = m.styles.Muted
	}

	runningCommand := toolFamilyFor(entry.tool) == toolCommand && (live || strings.EqualFold(entry.toolStatus, "running"))

	var metaParts []string
	if entry.linesCount > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d lines", entry.linesCount))
	}
	if entry.matchCount > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d matches", entry.matchCount))
	}
	duration := entry.duration
	if duration == 0 && strings.EqualFold(entry.toolStatus, "running") && !entry.startTime.IsZero() {
		duration = time.Since(entry.startTime)
	}
	if duration > 0 {
		metaParts = append(metaParts, formatDuration(duration))
	}
	meta := strings.Join(metaParts, " · ")

	rangeBadge := m.toolRangeBadge(entry.tool, entry.arguments)
	rangeWidth := 0
	if rangeBadge != "" {
		rangeWidth = ansi.StringWidth(rangeBadge) + 2
	}

	nestedIndent := "  "
	if nested {
		nestedIndent = "    "
	}

	prefix := nestedIndent + badge + " " + m.styles.ToolVerb.Render(verb) + "  "
	budget := m.contentWidth() - ansi.StringWidth(prefix) - 2 - rangeWidth
	if meta != "" {
		budget -= ansi.StringWidth(meta) + 4
	}
	if budget < 12 {
		budget = 12
	}
	targetRendered := labelStyle.Render(ansi.Truncate(target, budget, m.glyph("…", "...")))
	if rangeBadge != "" {
		targetRendered += "  " + rangeBadge
	}
	left := prefix + targetRendered
	header := left
	if meta != "" {
		leftWidth := ansi.StringWidth(left)
		metaWidth := ansi.StringWidth(meta)
		gap := max(2, m.contentWidth()-leftWidth-metaWidth-4)
		header = left + strings.Repeat(" ", gap) + m.styles.ToolTime.Render(meta)
	}

	header = zone.Mark(fmt.Sprintf("tool-%d", index), header)
	rawDetails := entry.details
	exitCode := ""
	if toolFamilyFor(entry.tool) == toolCommand {
		rawDetails, exitCode = splitExitStatus(rawDetails)
	}
	rawDetails = m.wrapToolDetails(rawDetails)
	details, start, end, total := visibleToolDetails(rawDetails, entry.detailOffset)
	if total > maxVisibleToolLines {
		details += fmt.Sprintf("\n%s lines %d–%d of %d", m.glyph("…", "..."), start+1, end, total)
	}
	expanded := m.toolExpanded(entry)
	if expanded && (details != "" || exitCode != "" || runningCommand) {
		details = zone.Mark(fmt.Sprintf("tool-details-%d", index), m.terminalToolDetails(entry, details, exitCode))
	} else if !expanded {
		details = ""
	}
	if rawDetails == "" && exitCode == "" && !runningCommand {
		details = ""
	}
	if nested && expanded && details != "" {
		return header + "\n" + details
	}
	return components.ToolView(header, "", details, expanded, "", m.glyph)
}

// toolExpanded reports whether a tool row shows its details: either the
// reader opened it, or the feed is in transcript mode.
func (m Model) toolExpanded(entry transcriptEntry) bool {
	return entry.expanded || m.transcriptMode
}

func toolHasDetails(entry transcriptEntry, runningCommand bool) bool {
	return entry.artifactID != "" || entry.details != "" || runningCommand
}

func (m Model) terminalToolDetails(entry transcriptEntry, output, exitCode string) string {
	lines := make([]string, 0, 5)
	if invocation := strings.TrimSpace(m.toolInvocation(entry.tool, entry.arguments)); invocation != "" {
		lines = append(lines, m.styles.Accent.Render(invocation))
	}
	if exitCode != "" {
		lines = append(lines, m.styles.Muted.Render("exit "+exitCode))
	}
	if entry.duration > 0 {
		lines = append(lines, m.styles.Muted.Render("duration: "+formatDuration(entry.duration)))
	}
	if strings.TrimSpace(output) != "" {
		lines = append(lines, "", m.styles.Muted.Render(output))
	}
	outerWidth := max(20, min(96, m.contentWidth()-6))
	return m.styles.ToolDrawer.Width(max(1, outerWidth-m.styles.ToolDrawer.GetHorizontalFrameSize())).Render(strings.Join(lines, "\n"))
}

func (m Model) wrapToolDetails(details string) string {
	if strings.TrimSpace(details) == "" {
		return ""
	}
	return ansi.Hardwrap(details, max(12, min(88, m.contentWidth()-12)), true)
}

func splitExitStatus(output string) (string, string) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) == 0 {
		return "", ""
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(last, "exit ") {
		code := strings.TrimSpace(strings.TrimPrefix(last, "exit "))
		if _, err := strconv.Atoi(code); err == nil {
			return strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n")), code
		}
	}
	return strings.TrimSpace(output), ""
}

func (m Model) newLocalShellEntry(command string) transcriptEntry {
	arguments, _ := json.Marshal(map[string]string{"command": command})
	return transcriptEntry{
		kind: entryTool, content: m.formatToolSummary("local_shell", "running", string(arguments)), tool: "local_shell", toolStatus: "running",
		arguments: string(arguments), dirty: true,
	}
}

func (m Model) toolInvocation(tool, arguments string) string {
	if tool == "execute_command" || tool == "local_shell" {
		command := toolArgument(arguments, "command")
		if args := toolArguments(arguments, "args"); len(args) > 0 {
			command = hostexec.QuoteArgs(command, args)
		}
		if command != "" {
			return "$ " + command
		}
	}
	if tool == "list_directory" {
		if path := toolArgument(arguments, "path"); path != "" {
			return "$ ls -a -- " + prettyPath(path, m.workspace)
		}
	}
	label := strings.ReplaceAll(tool, "_", " ")
	start := strings.Index(arguments, "{")
	if start < 0 {
		return label
	}
	var values map[string]any
	if json.Unmarshal([]byte(arguments[start:]), &values) != nil {
		return label
	}
	keys := make([]string, 0, len(values))
	for key, value := range values {
		switch key {
		case "content", "replacement", "prompt", "message", "environment", "api_key", "key":
			continue
		}
		switch value.(type) {
		case string, bool, float64:
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	fields := make([]string, 0, len(keys))
	for _, key := range keys {
		value := values[key]
		if text, ok := value.(string); ok && pathArgumentKeys[key] {
			value = prettyPath(text, m.workspace)
		}
		fields = append(fields, fmt.Sprintf("%s=%v", key, value))
	}
	if len(fields) > 0 {
		label += "  " + strings.Join(fields, "  ")
	}
	return label
}

// pathArgumentKeys lists argument fields whose values display as prettified paths.
var pathArgumentKeys = map[string]bool{
	"path": true, "directory": true, "old_path": true, "new_path": true,
}

// RenderDiffEntry formats a diff row with clickable zone and clean layout.
func (m Model) RenderDiffEntry(index int, entry transcriptEntry) string {
	row := m.styles.Info.Render("changed " + diffSummary(entry.content))
	return zone.Mark(fmt.Sprintf("diff-%d", index), row)
}
