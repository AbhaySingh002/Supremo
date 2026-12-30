package ui

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// The conversation lives in the terminal's own scrollback, like any other
// command's output. A settled entry is printed above the live area once and
// is then the terminal's: native scrolling, selection, search, and copy work
// on it, it survives exit, and it costs nothing on later frames. Only what
// can still change (the running step and the composer) is redrawn.

// maxRestoredEntries bounds how much history a resumed chat prints. The rest
// stays readable with ctrl+o.
const maxRestoredEntries = 200

// printedMsg reports that a batch of lines reached the terminal.
type printedMsg struct{}

// releasePrintsMsg ends one holdPrints.
type releasePrintsMsg struct{}

// screenSettle is several renderer frames (60 per second).
const screenSettle = 100 * time.Millisecond

// holdPrints delays printing until the renderer has drawn the next frame. The
// renderer prints against the frame on screen, so lines sent while it is still
// on the alternate screen would vanish with it, and lines sent before it knows
// a smaller window would push part of the old frame into the scrollback.
func (m *Model) holdPrints() tea.Cmd {
	m.printHolds++
	return tea.Tick(screenSettle, func(time.Time) tea.Msg { return releasePrintsMsg{} })
}

// printRows is the most rows one print may add. The live area is capped to
// the remaining rows, because printing past them would push a copy of the
// composer into the scrollback.
func (m Model) printRows() int { return max(1, m.height/4) }

// liveRows is the tallest the live area may grow.
func (m Model) liveRows() int { return max(1, m.height-m.printRows()) }

// commit moves everything that has settled from the live area to the print
// queue, in order. A streaming answer is moved block by block.
func (m *Model) commit() {
	if !m.sized || m.fullscreenRequested() {
		return
	}
	for ; m.printed < len(m.entries); m.printed++ {
		entry := &m.entries[m.printed]
		if !entry.settled() {
			if entry.kind != entryAssistant {
				return
			}
			end := entry.printed + stableMarkdown(entry.content[entry.printed:])
			if end == entry.printed {
				return
			}
			m.queueBlock(*entry, m.renderAnswer(entry.content[entry.printed:end], entry.printed == 0))
			entry.printed = end
			return
		}
		if entry.kind == entryAssistant {
			m.queueBlock(*entry, m.renderAnswer(entry.content[min(entry.printed, len(entry.content)):], entry.printed == 0))
			continue
		}
		m.queueBlock(*entry, m.renderEntry(*entry, false))
	}
}

func (m *Model) queueBlock(entry transcriptEntry, block string) {
	if block == "" {
		return
	}
	m.printQueue = appendBlock(m.printQueue, m.lastPrinted, entry, block)
	m.lastPrinted = &transcriptEntry{kind: entry.kind}
	m.dirty = true
}

// appendBlock adds a rendered entry to lines. This is the transcript's one
// spacing rule: progress rows of a turn stack, and a blank line separates
// everything else.
func appendBlock(lines []string, previous *transcriptEntry, entry transcriptEntry, block string) []string {
	if previous != nil && !(activityRow(*previous) && activityRow(entry)) {
		lines = append(lines, "")
	}
	return append(lines, strings.Split(block, "\n")...)
}

// flushPrints writes queued lines above the live area. One batch is in
// flight at a time so blocks cannot overtake each other.
func (m *Model) flushPrints() tea.Cmd {
	if m.printing || m.printHolds > 0 || len(m.printQueue) == 0 {
		return nil
	}
	rows := m.printRows()
	cmds := make([]tea.Cmd, 0, len(m.printQueue)/rows+2)
	for start := 0; start < len(m.printQueue); start += rows {
		chunk := m.printQueue[start:min(len(m.printQueue), start+rows)]
		cmds = append(cmds, tea.Println(m.downsample(strings.Join(chunk, "\n"))))
	}
	m.printQueue, m.printing = nil, true
	return tea.Sequence(append(cmds, func() tea.Msg { return printedMsg{} })...)
}

// downsample converts colours to what the terminal supports. The renderer
// does this for the live area, but printed lines bypass it.
func (m Model) downsample(text string) string {
	var out bytes.Buffer
	writer := colorprofile.Writer{Forward: &out, Profile: m.colors}
	if _, err := writer.WriteString(text); err != nil {
		return text
	}
	return out.String()
}

// replaceTranscript shows another conversation. Lines already printed belong
// to the terminal and stay where they are.
func (m *Model) replaceTranscript(entries []transcriptEntry) {
	m.entries = entries
	m.printed = max(0, len(entries)-maxRestoredEntries)
	if m.printed > 0 {
		// Start at a prompt so the visible history does not begin mid-turn.
		for m.printed < len(entries)-1 && entries[m.printed].kind != entryUser {
			m.printed++
		}
		m.queueBlock(transcriptEntry{kind: entryCommand}, m.renderEntry(transcriptEntry{kind: entryStatus,
			content: fmt.Sprintf("%d earlier entries · ctrl+o to read them", m.printed)}, false))
	}
	m.dirty = true
}

// reconcileTranscript adopts a reloaded conversation after the event stream
// fell behind, printing only what the terminal has not shown yet.
func (m *Model) reconcileTranscript(entries []transcriptEntry) {
	shown := make(map[string]int)
	key := func(entry transcriptEntry) string {
		return fmt.Sprint(entry.kind, entry.toolCallID, strings.TrimSpace(entry.content))
	}
	for _, entry := range m.entries[:m.printed] {
		shown[key(entry)]++
	}
	merged := append([]transcriptEntry(nil), m.entries[:m.printed]...)
	for _, entry := range entries {
		if shown[key(entry)] > 0 {
			shown[key(entry)]--
			continue
		}
		merged = append(merged, entry)
	}
	m.entries, m.dirty = merged, true
}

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

// renderLive redraws the entries that are still changing.
func (m Model) renderLive() []string {
	var lines []string
	previous := m.lastPrinted
	for _, entry := range m.entries[min(m.printed, len(m.entries)):] {
		block := ""
		if entry.kind == entryAssistant {
			block = m.renderAnswer(entry.content[min(entry.printed, len(entry.content)):], entry.printed == 0)
		} else {
			block = m.renderEntry(entry, false)
		}
		if block == "" {
			continue
		}
		lines = appendBlock(lines, previous, entry, block)
		previous = &transcriptEntry{kind: entry.kind}
	}
	return lines
}

// refreshFeed updates the ctrl+o transcript. Settled entries are rendered
// once; only the tail that can still change is redrawn.
func (m *Model) refreshFeed() {
	m.feed.SetWidth(m.width)
	m.feed.SetHeight(max(1, m.height-lipgloss.Height(m.transcriptFooter())))
	following := m.feed.AtBottom()
	add := func(lines []string, index int) []string {
		block := m.renderEntry(m.entries[index], true)
		if block == "" {
			return lines
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		return append(lines, strings.Split(block, "\n")...)
	}
	for m.feedSettled < len(m.entries) && m.entries[m.feedSettled].settled() {
		m.feedLines = add(m.feedLines, m.feedSettled)
		m.feedSettled++
	}
	lines := m.feedLines[:len(m.feedLines):len(m.feedLines)]
	for index := m.feedSettled; index < len(m.entries); index++ {
		lines = add(lines, index)
	}
	m.feed.SetContentLines(lines)
	if following {
		m.feed.GotoBottom()
	}
}

// resetFeed drops the transcript view's rendered lines.
func (m *Model) resetFeed() { m.feedLines, m.feedSettled = nil, 0 }
