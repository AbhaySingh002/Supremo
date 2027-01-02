package ui

import (
	"charm.land/lipgloss/v2"
	"encoding/json"
	"fmt"
	"regexp"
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
	toolPage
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
	case "web_fetch", "web_search", "browser_open", "browser_read":
		return toolWeb
	case "browser_act":
		return toolPage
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

// pastVerbs is how a call reads once it is done. Verbs that stay the same are
// left out.
var pastVerbs = map[string]string{
	"Run": "Ran", "Edit": "Edited", "Search": "Searched", "Search the web": "Searched the web", "List": "Listed",
	"Create": "Created", "Delete": "Deleted", "Rename": "Renamed", "Fetch": "Fetched", "Open": "Opened",
	"Click": "Clicked", "Type": "Typed",
}

// verbFor names what a call does.
func verbFor(tool string, args toolArgs) string {
	switch tool {
	case "local_shell":
		return "!"
	case "web_search":
		return "Search the web"
	case "browser_open": // chats saved by v2.2.0
		return "Open"
	case "browser_read":
		return "Read"
	case "browser_act":
		if action := args.first("action"); action != "" {
			return strings.ToUpper(action[:1]) + action[1:]
		}
	}
	if verb := toolVerbs[toolFamilyFor(tool)]; verb != "" {
		return verb
	}
	return "Tool"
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
	if len(args) == 2 && args[0] == "-c" && (command == "sh" || command == "bash" || command == "zsh") {
		return args[1]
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
		if tool == "browser_read" {
			return "the open page"
		}
		return args.first("url", "query")
	case toolPage:
		var parts []string
		if value := args.first("value"); value != "" {
			parts = append(parts, value)
		}
		if name := args.first("name"); name != "" {
			if len(parts) > 0 {
				parts = append(parts, "into")
			}
			parts = append(parts, strconv.Quote(name))
		}
		if site := args.first("site"); site != "" {
			parts = append(parts, "on", site)
		}
		return strings.Join(parts, " ")
	case toolAgent:
		if label := args.first("label", "agent_id", "id"); label != "" {
			return strings.ReplaceAll(tool, "_", " ") + " " + label
		}
	case toolGit:
		return strings.TrimPrefix(tool, "git_")
	}
	return strings.ReplaceAll(tool, "_", " ")
}

// toolMarker is the state glyph in front of a tool row. It keeps its colour,
// softened, while the text beside it is quiet: the eye can run down the marks
// without being drawn away from the answer.
func (m Model) toolMarker(status string) string {
	switch status {
	case "running":
		return m.styles.Accent.Render(m.spinner.View())
	case "completed":
		return m.styles.QuietAdded.Render(m.styles.Glyph("✓", "+"))
	case "canceled", "timed out":
		return m.styles.Warning.Render(m.styles.Glyph("×", "x"))
	default:
		return m.styles.QuietRemoved.Render(m.styles.Glyph("✗", "X"))
	}
}

// Output previews under a compact tool row. A command the user typed shows
// far more than one the agent ran, which shows how it ended; ctrl+o shows
// everything.
const (
	previewLines      = 3
	diffPreviewLines  = 12
	shellPreviewLines = 30
)

// shade is how loud a row is. The conversation has one order of importance:
// answers and the user's own words in full colour, then actions, then looking
// around, then thoughts and raw output.
type shade struct{ head, text, note, output lipgloss.Style }

func (m Model) toolShade(tool string) shade {
	st := m.styles
	switch {
	case tool == "local_shell": // typed by the user
		return shade{head: st.Shell, text: st.Text, note: st.Muted, output: st.Muted}
	case exploring(tool):
		return shade{head: st.Dim, text: st.Dim, note: st.Faint, output: st.Faint}
	}
	return shade{head: st.Title, text: st.Muted, note: st.Dim, output: st.Faint}
}

// exploring reports whether a tool only looks at things.
func exploring(tool string) bool {
	switch toolFamilyFor(tool) {
	case toolRead, toolSearch, toolList, toolGit, toolWeb:
		return true
	}
	return false
}

// renderLines styles each line on its own, so a line keeps its colour when the
// one before it has scrolled away.
func renderLines(style lipgloss.Style, text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = style.Render(line)
		}
	}
	return strings.Join(lines, "\n")
}

// renderTool draws one tool call: marker, verb, target, outcome, and a short
// preview. expanded adds the full invocation and output.
func (m Model) renderTool(entry transcriptEntry, expanded bool) string {
	args := parseToolArgs(entry.arguments)
	family := toolFamilyFor(entry.tool)
	verb := verbFor(entry.tool, args)
	output, exitCode := entry.details, ""
	if family == toolCommand {
		output, exitCode = splitExitStatus(output)
	}
	if past := pastVerbs[verb]; past != "" && (entry.toolStatus == "completed" || exitCode != "") {
		verb = past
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
		note = " · " + strings.Join(notes, " · ")
	}
	tone := m.toolShade(entry.tool)
	marker := m.toolMarker(entry.toolStatus)
	head := marker + " " + tone.head.Render(verb) + " "
	width := m.textWidth()
	target := strings.Join(strings.Fields(m.toolTarget(entry.tool, args)), " ")
	if family == toolCommand && !expanded {
		target = tidyCommand(args.command())
	}
	if expanded {
		if family == toolOther || family == toolAgent {
			target = m.toolInvocation(entry.tool, args)
		}
		head = components.Hang(head, renderLines(tone.text, components.Wrap(target+note, max(1, width-components.Width(head)))))
	} else {
		room := max(8, width-components.Width(head)-components.Width(note))
		drawn := tone.note.Render(note)
		if added, removed := countDiff(output); family == toolWrite && added+removed > 0 {
			rest := strings.TrimPrefix(note, " · "+entry.summary)
			drawn = tone.note.Render(" · ") + m.diffCount(added, removed) + tone.note.Render(rest)
		}
		head += tone.text.Render(components.Truncate(target, room)) + drawn
	}
	body := m.toolPreview(entry, family, output, expanded)
	if body == "" {
		return head
	}
	return head + "\n" + components.Hang("  "+tone.output.Render(m.styles.Glyph("⎿", "|"))+" ", body)
}

func (m Model) toolPreview(entry transcriptEntry, family toolFamily, output string, expanded bool) string {
	output = strings.TrimRight(output, "\n ")
	if strings.TrimSpace(output) == "" {
		if entry.tool == "local_shell" && entry.toolStatus == "completed" {
			return m.styles.Faint.Render("(no output)")
		}
		return ""
	}
	filename := parseToolArgs(entry.arguments).first("path")
	limit, keepTail := 0, false
	failed := entry.toolStatus == "failed"
	switch {
	case expanded:
		limit = -1
	case entry.tool == "local_shell":
		limit, keepTail = shellPreviewLines, true
	case family == toolCommand && failed:
		limit, keepTail = previewLines, true
	case failed:
		limit = previewLines
	case family == toolCommand:
		last := output[strings.LastIndex(output, "\n")+1:]
		return m.toolShade(entry.tool).output.Render(components.Truncate(strings.TrimSpace(last), max(1, m.textWidth()-4)))
	case family == toolWrite && m.changesShown():
		return "" // the panel beside the chat shows it
	case family == toolWrite:
		return m.renderDiff(output, filename, m.textWidth()-4, diffPreviewLines)
	}
	if expanded && family == toolWrite && !failed {
		if diff := m.renderDiff(output, filename, m.textWidth()-4, 0); diff != "" {
			return diff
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
	base := m.toolShade(entry.tool).output
	if failed {
		base = m.styles.Muted // the reason matters more than the rest
	}
	for i, line := range lines {
		if line != "" {
			lines[i] = base.Render(line)
		}
	}
	if hidden > 0 {
		more := m.styles.Faint.Render(fmt.Sprintf("%s %s · click or ctrl+o", m.styles.Glyph("…", "..."), countOf(hidden, "more line")))
		if keepTail {
			lines = append([]string{more}, lines...)
		} else {
			lines = append(lines, more)
		}
	}
	return strings.Join(lines, "\n")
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
	if toolFamilyFor(entry.tool) == toolCommand && status == "completed" {
		// The tool worked, but the command it ran did not.
		if _, code := splitExitStatus(entry.details); code != "" && code != "0" {
			entry.toolStatus = "failed"
		}
	}
	entry.summary = toolSummary(toolFamilyFor(entry.tool), entry.arguments, output)
	if added, removed := countDiff(entry.details); toolFamilyFor(entry.tool) == toolWrite && added+removed > 0 {
		entry.summary = fmt.Sprintf("+%d -%d", added, removed)
	}
}

var oneOfMany = regexp.MustCompile(`\b1 (?:matches|files)\b`)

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
	case toolWeb:
		if strings.HasPrefix(first, "Not opened:") {
			return "not opened"
		}
		notes := []string{}
		switch {
		case strings.HasPrefix(first, "Opened in Obscura:"):
			notes = append(notes, "with Obscura")
		case strings.HasPrefix(first, "Obscura could not be used"):
			notes = append(notes, "without Obscura, which failed")
		}
		if strings.Contains(first, "gave little text") {
			notes = append(notes, "little text")
		}
		return strings.Join(notes, " · ")
	case toolSearch:
		if first != "" && !strings.ContainsAny(first[:1], "{[") && !strings.HasPrefix(first, "Error:") {
			// The rest of the line is advice to the model.
			first, _, _ = strings.Cut(first, ";")
			first, _, _ = strings.Cut(first, " (complete")
			first, _, _ = strings.Cut(first, " match ")
			first = oneOfMany.ReplaceAllStringFunc(first, func(count string) string {
				return map[string]string{"1 matches": "1 match", "1 files": "1 file"}[count]
			})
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
