package ui

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// Looking around is worth one line, not one per look: a run of reads,
// searches, and thoughts is folded into a single step that opens with a click.
// Edits, commands, and anything the user typed always keep their own row,
// except in the quiet view, where one line stands for all of Supremo's work.

// foldable reports whether an entry may join a folded step.
func (m Model) foldable(index int) bool {
	if m.feed.expanded {
		return false
	}
	entry := m.entries[index]
	if entry.kind == entryThought {
		return true
	}
	if m.feed.quiet && m.midway(index) {
		return true
	}
	if entry.kind != entryTool {
		return false
	}
	return exploring(entry.tool) || m.feed.quiet && entry.tool != "local_shell"
}

// step returns the range of entries drawn together with index.
func (m Model) step(index int) (from, to int) {
	from, to = index, index+1
	if !m.foldable(index) {
		return from, to
	}
	for from > 0 && m.foldable(from-1) {
		from--
	}
	for to < len(m.entries) && m.foldable(to) {
		to++
	}
	return from, to
}

// stepDone reports whether a step can no longer grow or change.
func (m Model) stepDone(from, to int) bool {
	if m.foldable(from) && to == len(m.entries) && m.active != nil {
		return false
	}
	for _, entry := range m.entries[from:to] {
		if !entry.settled() {
			return false
		}
	}
	return true
}

// stepHidden reports whether a step has nothing to say: a thought whose result
// is the action right below it, or one too short to mention.
func (m Model) stepHidden(from, to int) bool {
	if kind := m.entries[from].kind; m.feed.quiet && !m.feed.expanded && (kind == entryWork || kind == entryTodos) {
		return true // the folded step says it already
	}
	if !m.foldable(from) || to == len(m.entries) || m.entries[from].expanded {
		return false
	}
	var spent time.Duration
	for _, entry := range m.entries[from:to] {
		if entry.kind != entryThought || !entry.settled() {
			return false
		}
		spent += entry.duration
	}
	return m.entries[to].kind == entryTool || spent < time.Second || m.feed.quiet
}

// stepLines draws one step with the gap that separates it from what is above.
func (m Model) stepLines(from, to int) []feedLine {
	if m.stepHidden(from, to) {
		return nil
	}
	if !m.foldable(from) || to-from == 1 && !m.feed.quiet {
		return m.entryLines(from)
	}
	var lines []feedLine
	add := func(owner int, header bool, block string) {
		if block == "" {
			return
		}
		if lines == nil && m.gapBefore(from) {
			lines = append(lines, feedLine{entry: from})
		}
		for _, text := range strings.Split(block, "\n") {
			lines = append(lines, feedLine{text: text, entry: owner, header: header})
		}
	}
	settled := from
	for settled < to && m.entries[settled].settled() {
		settled++
	}
	if settled == to || !m.onlyThoughts(from, settled) || m.entries[from].opened {
		add(from, true, m.foldedStep(from, settled)) // a thought gives way to what it led to
	}
	if m.entries[from].opened {
		tools := 0
		for _, entry := range m.entries[from:settled] {
			if entry.kind == entryTool {
				tools++
			}
		}
		for index := from; index < settled; index++ {
			entry := m.entries[index]
			if entry.kind == entryTool && tools == 1 {
				continue // the row above already is this call, with its output
			}
			if entry.kind == entryThought && strings.TrimSpace(entry.content) == "" {
				continue
			}
			add(index, false, components.Hang("  ", m.renderEntry(entry, entry.expanded)))
		}
	}
	for index := settled; index < to; index++ {
		block := m.renderEntry(m.entries[index], false)
		if m.feed.quiet {
			if m.entries[index].kind != entryTool {
				continue
			}
			block, _, _ = strings.Cut(block, "\n")
		}
		add(index, false, block)
	}
	return lines
}

func (m Model) onlyThoughts(from, to int) bool {
	for _, entry := range m.entries[from:to] {
		if entry.kind == entryTool {
			return false
		}
	}
	return true
}

// gapBefore reports whether a blank line belongs above the step at from.
// Progress rows stack; everything else is set apart.
func (m Model) gapBefore(from int) bool {
	for above := from - 1; above >= 0; {
		start, end := m.step(above)
		if !m.stepHidden(start, end) {
			return !(activityRow(m.entries[above]) && activityRow(m.entries[from]))
		}
		above = start - 1
	}
	return false
}

// foldedStep summarises finished work in one line, such as
// "✓ Searched 3 times, read 2 files · view.go, model.go · 4.1s".
func (m Model) foldedStep(from, to int) string {
	counts, failed := map[toolFamily]int{}, 0
	var spent time.Duration
	var targets []string
	seen, edited := map[string]bool{}, map[string]bool{}
	only := -1
	tools := 0
	for index := from; index < to; index++ {
		entry := m.entries[index]
		spent += entry.duration
		if entry.kind != entryTool {
			continue
		}
		tools, only = tools+1, index
		family := toolFamilyFor(entry.tool)
		if entry.tool == "browser_read" {
			family = toolPage // the page that is already open, not another one
		}
		if entry.tool == "web_search" {
			family = toolSearch
		}
		if entry.toolStatus == "failed" {
			failed++
		}
		target := m.shortTarget(entry)
		if family != toolWrite || !edited[target] { // a file edited twice is one file
			counts[family]++
		}
		edited[target] = edited[target] || family == toolWrite
		if target != "" && !seen[target] && family != toolCommand && family != toolOther && family != toolAgent {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	switch tools {
	case 0:
		if from == to {
			return ""
		}
		label := "Thought"
		if spent >= time.Second {
			label += " for " + formatDuration(spent)
		}
		return m.styles.QuietAccent.Render(m.styles.Glyph("✻", "*")) + " " + m.styles.Faint.Render(label)
	case 1:
		row := m.renderTool(m.entries[only], m.entries[from].opened)
		if m.feed.quiet && !m.entries[from].opened {
			row, _, _ = strings.Cut(row, "\n")
		}
		return row
	}
	var did []string
	for _, part := range []struct {
		family     toolFamily
		verb, unit string
	}{{toolWrite, "edited", "file"}, {toolCreate, "created", "folder"}, {toolDelete, "deleted", "file"}, {toolRename, "renamed", "file"}, {toolCommand, "ran", "command"},
		{toolAgent, "used subagents", "time"}, {toolOther, "used other tools", "time"}, {toolSearch, "searched", "time"}, {toolRead, "read", "file"}, {toolList, "listed", "folder"}, {toolGit, "checked git", "time"}, {toolWeb, "looked up", "page"}, {toolPage, "read the page", "time"}} {
		if n := counts[part.family]; n == 1 && part.unit == "time" {
			did = append(did, part.verb+" once")
		} else if n > 0 {
			did = append(did, part.verb+" "+countOf(n, part.unit))
		}
	}
	label := strings.Join(did, ", ")
	label = strings.ToUpper(label[:1]) + label[1:]
	var notes []string
	if failed > 0 {
		notes = append(notes, fmt.Sprintf("%d failed", failed))
	}
	if spent >= time.Second {
		notes = append(notes, formatDuration(spent))
	}
	marker := m.toolMarker("completed")
	if failed == tools {
		marker = m.toolMarker("failed")
	}
	tail := ""
	if len(notes) > 0 {
		tail = m.styles.Faint.Render(" · " + strings.Join(notes, " · "))
	}
	head := marker + " " + m.styles.Dim.Render(components.Truncate(label, max(8, m.textWidth()-components.Width(tail)-2)))
	if room := m.textWidth() - components.Width(head) - components.Width(tail) - 3; room >= 12 && len(targets) > 0 {
		head += m.styles.Faint.Render(" · " + components.Truncate(strings.Join(targets, ", "), min(room, 70)))
	}
	return components.Truncate(head+tail, m.textWidth())
}

// shortTarget names what a step looked at, without folders.
func (m Model) shortTarget(entry transcriptEntry) string {
	if entry.tool == "browser_read" {
		return ""
	}
	args := parseToolArgs(entry.arguments)
	if toolFamilyFor(entry.tool) == toolRead {
		if file := args.first("path"); file != "" {
			return path.Base(prettyPath(file, m.workspace))
		}
	}
	return strings.Join(strings.Fields(m.toolTarget(entry.tool, args)), " ")
}

var (
	leadingCD    = regexp.MustCompile(`^cd\s+(?:"[^"]*"|'[^']*'|\S+)\s*(?:&&|;)\s*`)
	outputFilter = regexp.MustCompile(`\s*(?:2>&1|[12]?>\s*/dev/null|\|\s*(?:head|tail)(?:\s+-(?:n\s*)?\d+)?|\|\s*cat)\s*$`)
)

// tidyCommand shortens a command for its one-line row: the plumbing around it
// goes, what it does stays. The full command is one click away, and approval
// dialogs never use this.
func tidyCommand(command string) string {
	tidy := strings.Join(strings.Fields(command), " ")
	for {
		next := outputFilter.ReplaceAllString(leadingCD.ReplaceAllString(tidy, ""), "")
		if next == tidy || next == "" {
			return tidy
		}
		tidy = next
	}
}

// toggleStep opens or closes what the clicked line leaves out.
func (m *Model) toggleStep(line feedLine) {
	f := &m.feed
	entry := &m.entries[line.entry]
	if line.header {
		entry.opened = !entry.opened
	} else {
		entry.expanded = !entry.expanded
	}
	f.top, f.reading = f.start(m.screen().feedRows), true
	from, to := m.step(line.entry)
	first := 0
	for first < len(f.lines) && f.lines[first].entry < from {
		first++
	}
	last := first
	for last < len(f.lines) && f.lines[last].entry < to {
		last++
	}
	if first == last {
		m.dirty = true // still changing, so it is rendered again anyway
		return
	}
	lines := append([]feedLine(nil), f.lines[:first]...)
	f.lines = append(append(lines, m.stepLines(from, to)...), f.lines[last:]...)
}
