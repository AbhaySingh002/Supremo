package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The conversation is one scrolling pane above the composer. Entries are
// rendered once, when they settle, and only as far back as the reader has
// scrolled, so opening, resizing, and redrawing a chat cost the same however
// long it is.

// feedLine is one rendered line and the entry it came from.
type feedLine struct {
	text   string
	entry  int
	header bool // the summary of a folded step
}

type feedPane struct {
	valid     bool       // lines match the current width, styles, and entries
	lines     []feedLine // rendered entries that can no longer change
	live      []feedLine // rendered entries that still can
	first     int        // entries before it are not rendered yet
	next      int        // entries before it are in lines
	top       int        // first visible line while reading
	reading   bool       // the reader scrolled away from the newest line
	expanded  bool       // ctrl+o: show everything the rows leave out
	quiet     bool       // /quiet: one line for all the work between a question and its answer
	selection *textSelection
}

func (f feedPane) len() int { return len(f.lines) + len(f.live) }

func (f feedPane) line(index int) feedLine {
	if index < len(f.lines) {
		return f.lines[index]
	}
	return f.live[index-len(f.lines)]
}

// start is the first line shown in a pane of the given height.
func (f feedPane) start(height int) int {
	newest := max(0, f.len()-height)
	if f.reading {
		return min(f.top, newest)
	}
	return newest
}

// feedChunk is how many older entries are rendered at a time.
const feedChunk = 16

// refreshFeed brings the pane up to date with the conversation. Settled
// entries are added once, a streaming answer block by block, and only what can
// still change is rendered again.
func (m *Model) refreshFeed(height int) {
	f := &m.feed
	if !f.valid {
		m.rebuildFeed()
		m.dirty = true
	}
	if m.dirty {
		for f.next < len(m.entries) {
			_, to := m.step(f.next)
			entry := &m.entries[f.next]
			if m.stepDone(f.next, to) {
				f.lines = append(f.lines, m.stepLines(f.next, to)...)
				entry.flushed, f.next = 0, to
				continue
			}
			if entry.kind == entryAssistant {
				if end := entry.flushed + stableMarkdown(entry.content[entry.flushed:]); end > entry.flushed {
					f.lines = append(f.lines, m.answerLines(f.next, entry.content[entry.flushed:end])...)
					entry.flushed = end
				}
			}
			break
		}
		m.settled = max(m.settled, f.next)
		f.live = nil
		for index := f.next; index < len(m.entries); {
			_, to := m.step(index)
			f.live = append(f.live, m.stepLines(index, to)...)
			index = to
		}
		m.dirty = false
	}
	for f.first > 0 && f.len() < height {
		m.renderOlder(feedChunk)
	}
	m.scrollTo(f.start(height), height)
}

// rebuildFeed starts over after the width, the styles, or the entries
// changed. A reader keeps the entry at the top of the screen.
func (m *Model) rebuildFeed() {
	f := &m.feed
	for m.settled < len(m.entries) && m.entries[m.settled].settled() {
		m.settled++
	}
	start := m.settled
	if f.reading && f.top < f.len() {
		start = min(start, f.line(f.top).entry)
	}
	if start < len(m.entries) {
		start, _ = m.step(start)
	} else if start > 0 {
		if from, to := m.step(start - 1); !m.stepDone(from, to) {
			start = from
		}
	}
	for i := start; i < len(m.entries); i++ {
		m.entries[i].flushed = 0
	}
	f.lines, f.live, f.first, f.next, f.top, f.valid, f.selection = nil, nil, start, start, 0, true, nil
}

// renderOlder adds up to count entries above the rendered ones.
func (m *Model) renderOlder(count int) {
	f := &m.feed
	from := max(0, f.first-count)
	if from < f.first {
		from, _ = m.step(from)
	}
	var older []feedLine
	for index := from; index < f.first; {
		_, to := m.step(index)
		older = append(older, m.stepLines(index, to)...)
		index = to
	}
	f.lines, f.first = append(older, f.lines...), from
	f.top += len(older)
	if f.selection != nil {
		moved := *f.selection
		moved.anchor.line += len(older)
		moved.head.line += len(older)
		f.selection = &moved
	}
}

// scrollTo shows line top first, and follows new output again at the end.
func (m *Model) scrollTo(top, height int) {
	f := &m.feed
	newest := max(0, f.len()-height)
	f.top = min(max(0, top), newest)
	f.reading = f.top < newest
}

// scrollBy moves the pane, rendering older entries as they come into view.
func (m *Model) scrollBy(delta int) {
	height := m.screen().feedRows
	f := &m.feed
	f.top = f.start(height)
	for f.first > 0 && f.top+delta < 0 {
		m.renderOlder(feedChunk)
	}
	m.scrollTo(f.top+delta, height)
}

func (m *Model) scrollToOldest() {
	m.renderOlder(m.feed.first)
	m.scrollTo(0, m.screen().feedRows)
}

func (m *Model) scrollToNewest() { m.feed.reading = false }

// entryLines renders one entry, or the part of a streaming answer that is not
// in the pane yet, with the gap that separates it from the previous entry.
func (m Model) entryLines(index int) []feedLine {
	entry := m.entries[index]
	if entry.kind == entryAssistant && entry.flushed > 0 {
		return m.answerLines(index, entry.content[min(entry.flushed, len(entry.content)):])
	}
	block := m.renderEntry(entry, m.feed.expanded || entry.expanded)
	if m.midway(index) {
		block = renderLines(m.styles.Muted, ansi.Strip(block))
	}
	return m.spaced(index, index > 0, block)
}

func (m Model) answerLines(index int, content string) []feedLine {
	first := m.entries[index].flushed == 0
	return m.spaced(index, index > 0 || !first, m.renderAnswer(content, first))
}

// spaced puts a rendered entry into lines, below a gap if one belongs there.
func (m Model) spaced(index int, gap bool, block string) []feedLine {
	if block == "" {
		return nil
	}
	if gap && !m.feed.expanded && (m.entries[index].kind != entryAssistant || m.entries[index].flushed == 0) {
		gap = m.gapBefore(index)
	}
	texts := strings.Split(block, "\n")
	lines := make([]feedLine, 0, len(texts)+1)
	if gap {
		lines = append(lines, feedLine{entry: index})
	}
	for _, text := range texts {
		lines = append(lines, feedLine{text: text, entry: index})
	}
	return lines
}

// feedView draws the visible part of the pane as exactly height lines.
func (m Model) feedView(height int) []string {
	rows := make([]string, 0, height)
	start := m.feed.start(height)
	for index := start; index < min(m.feed.len(), start+height); index++ {
		text := m.feed.line(index).text
		if left, right, ok := m.feed.selection.columns(index, ansi.StringWidth(text)); ok {
			text = highlight(text, left, right)
		}
		rows = append(rows, text)
	}
	for len(rows) < height {
		rows = append(rows, "")
	}
	return rows
}

// redrawLast takes back the newest rendered entry, and the step it has become
// part of, so the next refresh draws them again in full.
func (m *Model) redrawLast(index int) {
	f := &m.feed
	from, _ := m.step(index)
	for len(f.lines) > 0 && f.lines[len(f.lines)-1].entry >= from {
		f.lines = f.lines[:len(f.lines)-1]
	}
	m.entries[index].flushed = 0
	f.next, f.first = min(f.next, from), min(f.first, from)
}

// replaceTranscript shows another conversation.
func (m *Model) replaceTranscript(entries []transcriptEntry) {
	m.entries, m.settled = entries, 0
	m.redrawChanges()
	m.feed.reading = false
	m.resetFeed()
}

// resetFeed makes the next refresh render the pane again.
func (m *Model) resetFeed() { m.feed.valid = false }

// stableMarkdown returns the length of the leading part of text whose blocks
// can no longer change: everything before the newest top-level block. Fenced
// code and lists are kept whole, since later lines alter how they render.
func stableMarkdown(text string) int {
	stable, offset, fence, afterBlank := 0, 0, "", false
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimSpace(line)
		complete := strings.HasSuffix(line, "\n")
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			afterBlank = false
		case trimmed == "":
			afterBlank = afterBlank || complete && offset > 0
		default:
			// A partial line may still turn out to be a list item.
			decided := complete || len(trimmed) > 4
			if afterBlank && decided && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !listItem(trimmed) {
				stable = offset
			}
			for _, marker := range []string{"```", "~~~"} {
				if strings.HasPrefix(trimmed, marker) {
					fence = marker
				}
			}
			afterBlank = false
		}
		offset += len(line)
	}
	return stable
}

func listItem(line string) bool {
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ") {
		return true
	}
	digits := len(line) - len(strings.TrimLeft(line, "0123456789"))
	rest := line[digits:]
	return digits > 0 && (strings.HasPrefix(rest, ". ") || strings.HasPrefix(rest, ") "))
}
