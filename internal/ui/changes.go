package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// changesPanel shows beside the chat what Supremo changed in it, newest first.
// It shares its place with /btw, which goes on top while it is open.
// surfaceChanges means that the panel has the keyboard.
type changesPanel struct {
	open    bool
	offered bool           // it was opened once, so it does not open by itself again
	stale   bool           // a change is not drawn yet
	width   int            // the width the lines are drawn for
	drawn   map[int]string // rendered diffs by entry
	files   int
	lines   []string
	scroll  int
}

// changesAutoWidth is the narrowest terminal where the panel opens by itself:
// the chat keeps at least 90 columns.
const changesAutoWidth = 150

func (m *Model) toggleChanges() tea.Cmd {
	if !m.changes.open && m.width < sideBesideWidth {
		m.hint = fmt.Sprintf("The changes panel needs a window %d columns wide. /diff shows changes here.", sideBesideWidth)
		return nil
	}
	m.stopSide()
	m.side.open = false
	m.changes.open, m.changes.offered, m.changes.scroll = !m.changes.open, true, 0
	m.resetFeed() // the chat has a new width
	return m.closeSurface()
}

// showChange draws a finished edit in the panel, and opens the panel for the
// first one where there is plenty of room.
func (m *Model) showChange() {
	m.changes.stale = true
	if !m.changes.offered && !m.side.open && m.width >= changesAutoWidth {
		m.changes.open, m.changes.offered = true, true
		m.layout()
		m.resetFeed()
	}
}

// redrawChanges forgets what was drawn: the chat or the theme is another one.
func (m *Model) redrawChanges() { m.changes.drawn, m.changes.stale = nil, true }

// refreshChanges brings the panel's lines up to date.
func (m *Model) refreshChanges() {
	c := &m.changes
	if !m.changesShown() {
		return
	}
	width, height := m.sideSize()
	if width != c.width {
		c.width, c.drawn, c.stale = width, nil, true
	}
	if c.stale {
		c.stale = false
		m.drawChanges(width)
	}
	c.scroll = max(0, min(c.scroll, len(c.lines)-max(1, height-changesFrame)))
}

func (m Model) changesShown() bool { return m.sideBeside() && !m.side.open }

func (m *Model) drawChanges(width int) {
	type file struct {
		name, note     string
		added, removed int
		diffs          []string
	}
	files, order := map[string]*file{}, []string{}
	if m.changes.drawn == nil {
		m.changes.drawn = map[int]string{}
	}
	for i := len(m.entries) - 1; i >= 0; i-- {
		entry := m.entries[i]
		family := toolFamilyFor(entry.tool)
		if entry.kind != entryTool || entry.toolStatus != "completed" || family != toolWrite && family != toolDelete && family != toolRename {
			continue
		}
		name := m.toolTarget(entry.tool, parseToolArgs(entry.arguments))
		if files[name] == nil {
			files[name] = &file{name: name, note: map[toolFamily]string{toolDelete: " · deleted", toolRename: " · renamed"}[family]}
			order = append(order, name)
		}
		added, removed := countDiff(entry.details)
		if added+removed == 0 {
			continue
		}
		if _, ok := m.changes.drawn[i]; !ok {
			m.changes.drawn[i] = m.renderDiff(entry.details, name, width, 0)
		}
		f := files[name]
		f.added, f.removed, f.diffs = f.added+added, f.removed+removed, append(f.diffs, m.changes.drawn[i])
	}
	m.changes.files, m.changes.lines = len(order), nil
	for _, name := range order {
		f := files[name]
		title := m.styles.Title.Render(f.name) + m.styles.Muted.Render(f.note)
		if f.added+f.removed > 0 {
			title += "  " + m.diffCount(f.added, f.removed)
		}
		gap := "\n" + m.styles.Faint.Render(m.styles.Glyph("⋮", ":")) + "\n"
		block := components.Truncate(title, width) + "\n" + strings.Join(f.diffs, gap)
		m.changes.lines = append(m.changes.lines, append(strings.Split(strings.TrimRight(block, "\n"), "\n"), "")...)
	}
}

// changesFrame is the panel's height without the changes: title and footer.
const changesFrame = 4

func (m Model) changesRows() []string {
	width, height := m.sideSize()
	room := max(1, height-changesFrame)
	focused := m.surface == surfaceChanges
	title, rule, help := m.styles.Muted, m.styles.Rule, "tab to scroll here · /changes to close"
	if focused {
		title, rule, help = m.styles.Accent, m.styles.Accent, "↑↓ scroll · tab chat · esc close"
	}
	rows := []string{components.SplitLine(title.Render("Changes in this chat"), m.styles.Dim.Render(countOf(m.changes.files, "file")), width), ""}
	shown := m.changes.lines[min(m.changes.scroll, len(m.changes.lines)):]
	if len(shown) == 0 {
		shown = strings.Split(renderLines(m.styles.Muted, components.Wrap("Nothing yet. Files that Supremo edits appear here.", width)), "\n")
	}
	rows = append(rows, shown[:min(len(shown), room)]...)
	for len(rows) < height-2 {
		rows = append(rows, "")
	}
	position := ""
	if total := len(m.changes.lines); total > room {
		position = fmt.Sprintf(" %d of %d ", min(total, m.changes.scroll+room), total)
	}
	line := strings.Repeat(m.styles.Glyph("─", "-"), max(0, width-components.Width(position)))
	return append(rows, rule.Render(line)+m.styles.Muted.Render(position), m.styles.Dim.Render(components.Truncate(help, width)))
}

func (m Model) updateChangesKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	_, height := m.sideSize()
	page := max(1, height-changesFrame-1)
	switch {
	case keyIs(msg, "esc"):
		return m, m.toggleChanges()
	case keyIs(msg, "tab"):
		return m, m.closeSurface()
	case keyIs(msg, "up"):
		m.changes.scroll--
	case keyIs(msg, "down"):
		m.changes.scroll++
	case msg.String() == "pgup":
		m.changes.scroll -= page
	case msg.String() == "pgdown":
		m.changes.scroll += page
	case msg.String() == "home":
		m.changes.scroll = 0
	case msg.String() == "end":
		m.changes.scroll = len(m.changes.lines)
	}
	return m, nil // refreshChanges keeps the position in range
}

// focusPanel gives the keyboard to whichever panel is beside the chat.
func (m *Model) focusPanel() tea.Cmd {
	if m.side.open {
		return m.openSide("")
	}
	m.openSurface(surfaceChanges)
	return nil
}
