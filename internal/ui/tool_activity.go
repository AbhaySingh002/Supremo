package ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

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

var toolVerbs = map[toolFamily]string{
	toolCommand: "Run", toolRead: "Read", toolWrite: "Edit", toolSearch: "Search", toolList: "List",
	toolCreate: "Create", toolDelete: "Delete", toolRename: "Rename", toolGit: "Git", toolWeb: "Fetch", toolAgent: "Agent",
}

// toolArgs is a tool call's decoded argument object.
type toolArgs map[string]any

// parseToolArgs decodes arguments, tolerating a tool-name prefix.
func parseToolArgs(arguments string) toolArgs {
	var values toolArgs
	if start := strings.Index(arguments, "{"); start >= 0 {
		_ = json.Unmarshal([]byte(arguments[start:]), &values)
	}
	return values
}

// first returns the first non-empty string among keys.
func (a toolArgs) first(keys ...string) string {
	for _, key := range keys {
		if text, ok := a[key].(string); ok && text != "" {
			return text
		}
	}
	return ""
}

func (a toolArgs) integer(key string) int {
	switch value := a[key].(type) {
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(value)
		return n
	}
	return 0
}

// command returns the quoted shell line of a command tool.
func (a toolArgs) command() string {
	command := a.first("command")
	items, _ := a["args"].([]any)
	var args []string
	for _, item := range items {
		if text, ok := item.(string); ok {
			args = append(args, text)
		}
	}
	if command == "" || len(args) == 0 {
		return command
	}
	return hostexec.QuoteArgs(command, args)
}

// toolTarget is what the call acts on: a path, a command, a query, a URL.
func (m Model) toolTarget(tool string, args toolArgs) string {
	path := ""
	if raw := args.first("path", "directory"); raw != "" {
		path = prettyPath(raw, m.workspace)
	}
	switch toolFamilyFor(tool) {
	case toolCommand:
		return args.command()
	case toolRead:
		start, end := args.integer("start_line"), args.integer("end_line")
		switch {
		case start > 0 && end > 0:
			return fmt.Sprintf("%s:%d-%d", path, start, end)
		case start > 0:
			return fmt.Sprintf("%s:%d+", path, start)
		case end > 0:
			return fmt.Sprintf("%s:1-%d", path, end)
		}
		return path
	case toolWrite, toolCreate, toolDelete, toolList:
		return path
	case toolRename:
		if from, to := args.first("old_path"), args.first("new_path"); from != "" {
			return prettyPath(from, m.workspace) + " → " + prettyPath(to, m.workspace)
		}
	case toolSearch:
		if query := args.first("pattern", "query", "symbol"); query != "" {
			target := strconv.Quote(query)
			if path != "" && path != "." {
				target += " in " + path
			}
			return target
		}
	case toolWeb:
		return args.first("url", "query")
	case toolAgent:
		if label := args.first("label", "agent_id", "id"); label != "" {
			return strings.ReplaceAll(tool, "_", " ") + " " + label
		}
	case toolGit:
		return strings.TrimPrefix(tool, "git_")
	}
	return strings.ReplaceAll(tool, "_", " ")
}

// toolMarker is the state glyph in front of a tool row.
func (m Model) toolMarker(status string) string {
	switch status {
	case "running":
		return m.styles.Accent.Render(m.spinner.View())
	case "completed":
		return m.styles.Success.Render(m.styles.Glyph("✓", "+"))
	case "canceled", "timed out":
		return m.styles.Warning.Render(m.styles.Glyph("×", "x"))
	default:
		return m.styles.Error.Render(m.styles.Glyph("✗", "X"))
	}
}

// Output previews under a compact tool row. A command the user typed shows
// far more than one the agent ran; everything is in the ctrl+o transcript.
const (
	previewLines      = 3
	diffPreviewLines  = 12
	shellPreviewLines = 30
)

// renderTool draws one tool call: marker, verb, target, outcome, and a short
// preview. expanded adds the full invocation and output.
func (m Model) renderTool(entry transcriptEntry, expanded bool) string {
	args := parseToolArgs(entry.arguments)
	family := toolFamilyFor(entry.tool)
	verb := toolVerbs[family]
	if verb == "" {
		verb = "Tool"
	}
	output, exitCode := entry.details, ""
	if family == toolCommand {
		output, exitCode = splitExitStatus(output)
	}
	var notes []string
	if entry.summary != "" {
		notes = append(notes, entry.summary)
	}
	if exitCode != "" && exitCode != "0" {
		notes = append(notes, "exit "+exitCode)
	}
	if entry.toolStatus == "canceled" || entry.toolStatus == "timed out" {
		notes = append(notes, entry.toolStatus)
	}
	duration := entry.duration
	if entry.toolStatus == "running" && !entry.startTime.IsZero() {
		duration = time.Since(entry.startTime)
	}
	if duration >= time.Second {
		notes = append(notes, formatDuration(duration))
	}
	note := ""
	if len(notes) > 0 {
		note = m.styles.Muted.Render(" · " + strings.Join(notes, " · "))
	}
	head := m.toolMarker(entry.toolStatus) + " " + m.styles.Title.Render(verb) + " "
	width := m.textWidth()
	target := strings.Join(strings.Fields(m.toolTarget(entry.tool, args)), " ")
	if expanded {
		if family == toolOther || family == toolAgent {
			target = m.toolInvocation(entry.tool, args)
		}
		head = components.Hang(head, components.Wrap(target+note, max(1, width-2)))
	} else {
		room := max(8, width-components.Width(head)-components.Width(note))
		head += components.Truncate(target, room) + note
	}
	body := m.toolPreview(entry, family, output, expanded)
	if body == "" {
		return head
	}
	return head + "\n" + components.Hang("  "+m.styles.Muted.Render(m.styles.Glyph("⎿", "|"))+" ", body)
}

func (m Model) toolPreview(entry transcriptEntry, family toolFamily, output string, expanded bool) string {
	output = strings.TrimRight(output, "\n ")
	if strings.TrimSpace(output) == "" {
		if entry.tool == "local_shell" && entry.toolStatus == "completed" {
			return m.styles.Dim.Render("(no output)")
		}
		return ""
	}
	limit, keepTail := 0, false
	failed := entry.toolStatus == "failed"
	switch {
	case expanded:
		limit = -1
	case entry.tool == "local_shell":
		limit, keepTail = shellPreviewLines, true
	case family == toolCommand:
		limit, keepTail = previewLines, true
	case failed:
		limit = previewLines
	case family == toolWrite:
		if output = diffHunks(output); output != "" {
			limit = diffPreviewLines
		}
	}
	if limit == 0 || output == "" {
		return ""
	}
	lines := strings.Split(components.Wrap(output, max(1, m.textWidth()-4)), "\n")
	hidden := 0
	if limit > 0 && len(lines) > limit {
		hidden = len(lines) - limit
		if keepTail {
			lines = lines[hidden:]
		} else {
			lines = lines[:limit]
		}
	}
	for i, line := range lines {
		style := m.styles.Dim
		switch {
		case family == toolWrite && strings.HasPrefix(line, "+"):
			style = m.styles.Added
		case family == toolWrite && strings.HasPrefix(line, "-"):
			style = m.styles.Removed
		}
		if line != "" {
			lines[i] = style.Render(line)
		}
	}
	if hidden > 0 {
		more := m.styles.Muted.Render(fmt.Sprintf("%s %d more lines · ctrl+o", m.styles.Glyph("…", "..."), hidden))
		if keepTail {
			lines = append([]string{more}, lines...)
		} else {
			lines = append(lines, more)
		}
	}
	return strings.Join(lines, "\n")
}

// diffHunks returns the changed lines of a unified diff inside details.
func diffHunks(details string) string {
	var out []string
	inHunk := false
	for _, line := range strings.Split(details, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "diff "):
			inHunk = inHunk && !strings.HasPrefix(line, "diff ")
		case inHunk && line != "" && strings.ContainsRune("+- ", rune(line[0])):
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func splitExitStatus(output string) (string, string) {
	output = strings.TrimSpace(output)
	start := strings.LastIndex(output, "\n") + 1
	if code, ok := strings.CutPrefix(strings.TrimSpace(output[start:]), "exit "); ok {
		if _, err := strconv.Atoi(code); err == nil {
			return strings.TrimSpace(output[:start]), code
		}
	}
	return output, ""
}

// toolInvocation spells out a call that has no more specific presentation,
// leaving out bulky and secret fields.
func (m Model) toolInvocation(tool string, args toolArgs) string {
	fields := make([]string, 0, len(args))
	for key, value := range args {
		switch key {
		case "content", "replacement", "prompt", "message", "environment", "api_key", "key":
			continue
		}
		switch value.(type) {
		case string, bool, float64:
			fields = append(fields, fmt.Sprintf("%s=%v", key, value))
		}
	}
	sort.Strings(fields)
	return strings.TrimSpace(strings.ReplaceAll(tool, "_", " ") + "  " + strings.Join(fields, "  "))
}

func newToolEntry(tool, callID, arguments string) transcriptEntry {
	return transcriptEntry{kind: entryTool, tool: tool, toolCallID: callID, arguments: arguments, toolStatus: "running", startTime: time.Now()}
}

// finishTool records a tool's outcome. Live events and restored history both
// go through it, so a resumed chat shows the same rows.
func finishTool(entry *transcriptEntry, status, output string) {
	entry.toolStatus = status
	entry.details = toolResultDetails(entry.tool, output)
	entry.summary = toolSummary(toolFamilyFor(entry.tool), entry.arguments, output)
}

// toolSummary is the short outcome shown after a tool's target. Tools report
// it on the first lines of their text output; writes are counted here.
func toolSummary(family toolFamily, arguments, output string) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(output), "\n")
	switch family {
	case toolWrite:
		if content := parseToolArgs(arguments).first("content"); content != "" {
			return countOf(strings.Count(strings.TrimSuffix(content, "\n"), "\n")+1, "line")
		}
	case toolRead:
		second, _, _ := strings.Cut(rest, "\n")
		if summary, ok := strings.CutPrefix(second, "lines "); ok {
			return "lines " + summary
		}
	case toolSearch:
		if first != "" && !strings.ContainsAny(first[:1], "{[") && !strings.HasPrefix(first, "Error:") {
			return components.Truncate(first, 60)
		}
	}
	return ""
}

func countOf(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
