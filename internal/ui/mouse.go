package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/terminal"
)

// A full-screen program receives the mouse instead of the terminal, so
// scrolling, selecting, and copying are done here.

// wheelLines is how far one notch of the wheel scrolls.
const wheelLines = 3

// feedPoint is a cell of the conversation, independent of scrolling.
type feedPoint struct{ line, column int }

type textSelection struct {
	anchor, head feedPoint
	dragging     bool
}

func (s textSelection) ordered() (from, to feedPoint) {
	if s.head.line < s.anchor.line || s.head.line == s.anchor.line && s.head.column < s.anchor.column {
		return s.head, s.anchor
	}
	return s.anchor, s.head
}

// columns returns the selected cells of a line that is width cells wide.
func (s *textSelection) columns(line, width int) (left, right int, ok bool) {
	if s == nil {
		return 0, 0, false
	}
	from, to := s.ordered()
	if line < from.line || line > to.line {
		return 0, 0, false
	}
	right = width
	if line == from.line {
		left = min(width, from.column)
	}
	if line == to.line {
		right = min(width, to.column)
	}
	return left, right, left < right
}

func highlight(text string, left, right int) string {
	return ansi.Cut(text, 0, left) + lipgloss.NewStyle().Reverse(true).Render(ansi.Strip(ansi.Cut(text, left, right))) + ansi.Cut(text, right, ansi.StringWidth(text))
}

func (m Model) selectedText() string {
	if m.feed.selection == nil {
		return ""
	}
	from, to := m.feed.selection.ordered()
	var lines []string
	for index := from.line; index <= min(to.line, m.feed.len()-1); index++ {
		text := m.feed.line(index).text
		left, right, _ := m.feed.selection.columns(index, ansi.StringWidth(text))
		lines = append(lines, strings.TrimRight(ansi.Strip(ansi.Cut(text, left, right)), " "))
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func (m Model) updateMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	mouse := msg.Mouse()
	screen := m.screen()
	if _, ok := msg.(tea.MouseWheelMsg); ok {
		return m.updateWheel(msg, screen)
	}
	if _, ok := msg.(tea.MouseClickMsg); ok && mouse.Button == tea.MouseLeft {
		if clicked, cmd, handled := m.clickDialog(mouse.Y); handled {
			return clicked, cmd
		}
	}
	if _, moving := msg.(tea.MouseMotionMsg); !moving && m.sideBeside() && mouse.X >= m.chatColumns() && mouse.Y >= len(screen.top) && (m.feed.selection == nil || !m.feed.selection.dragging) {
		if _, ok := msg.(tea.MouseClickMsg); ok && m.surface == surfaceNone {
			return m, m.focusPanel()
		}
		return m, nil
	}
	if _, ok := msg.(tea.MouseClickMsg); ok && (m.surface == surfaceSideQuestion || m.surface == surfaceChanges) && m.sideBeside() && mouse.Y >= len(screen.top)+screen.feedRows {
		return m, m.leaveSide() // the prompt was clicked
	}
	if screen.modal {
		return m, nil
	}
	column := max(0, mouse.X-m.gutter())
	row := mouse.Y - len(screen.top) // within the conversation
	at := feedPoint{line: m.feed.start(screen.feedRows) + min(max(0, row), screen.feedRows-1), column: column}
	at.line = min(at.line, max(0, m.feed.len()-1))
	switch msg.(type) {
	case tea.MouseClickMsg:
		m.feed.selection = nil
		if mouse.Button != tea.MouseLeft {
			return m, nil
		}
		if row < 0 {
			return m, nil // the top bar
		}
		if row < screen.feedRows {
			if m.feed.len() > 0 {
				m.feed.selection = &textSelection{anchor: at, head: at, dragging: true}
			}
			return m, nil
		}
		if line := mouse.Y - screen.composerTop; screen.composerTop >= 0 && line >= 0 && line < m.input.Height() {
			m.placeComposerCursor(line, column-composerInset-m.composerPromptWidth())
		}
	case tea.MouseMotionMsg:
		if m.feed.selection == nil || !m.feed.selection.dragging {
			return m, nil
		}
		m.feed.selection = &textSelection{anchor: m.feed.selection.anchor, head: at, dragging: true}
		// Dragging past an edge keeps scrolling.
		if row <= 0 {
			m.scrollBy(-1)
		} else if row >= screen.feedRows-1 {
			m.scrollBy(1)
		}
	case tea.MouseReleaseMsg:
		if m.feed.selection == nil || !m.feed.selection.dragging {
			return m, nil
		}
		selection := textSelection{anchor: m.feed.selection.anchor, head: at}
		if selection.anchor == selection.head {
			m.feed.selection = nil
			return m, m.openEntryAt(at.line)
		}
		m.feed.selection = &selection
		text := m.selectedText()
		if text == "" {
			m.feed.selection = nil
			return m, nil
		}
		m.hint = "Copied " + countOf(strings.Count(text, "\n")+1, "line") + "."
		return m, terminal.CopyTextCmd(text)
	}
	return m, nil
}

// clickDialog answers an open question with the option under the pointer.
func (m Model) clickDialog(row int) (Model, tea.Cmd, bool) {
	browser, question := m.browser != nil && m.browser.choice != nil, m.surface == surfacePlanQuestion && m.planQuestion != nil
	if !browser && !question {
		return m, nil, false
	}
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	if row < 0 || row >= len(rows) {
		return m, nil, false
	}
	if browser {
		m, cmd := m.runBrowser(m.browser.choice.Click(rows[row]))
		return m, cmd, true
	}
	cmd, handled := m.planQuestion.Click(rows[row])
	return m, cmd, handled
}

func (m Model) updateWheel(msg tea.MouseMsg, screen screenLayout) (Model, tea.Cmd) {
	delta, code := 0, rune(0)
	switch msg.Mouse().Button {
	case tea.MouseWheelUp:
		delta, code = -wheelLines, tea.KeyUp
	case tea.MouseWheelDown:
		delta, code = wheelLines, tea.KeyDown
	default:
		return m, nil
	}
	beside := m.sideBeside() && msg.Mouse().X >= m.chatColumns()
	switch {
	case beside && !m.side.open:
		m.changes.scroll += delta
	case beside || m.surface == surfaceSideQuestion && !m.sideBeside() && msg.Mouse().Y >= len(screen.top)+screen.feedRows:
		m.scrollSide(delta)
	case m.surface == surfaceDiff:
		m.diffViewport.SetYOffset(m.diffViewport.YOffset() + delta)
	case m.selector != nil:
		return m.updateFocused(tea.KeyPressMsg{Code: code})
	case screen.modal:
	case m.surface == surfaceApproval && m.approval != nil && msg.Mouse().Y >= len(screen.top)+screen.feedRows:
		m.approval.Scroll(delta)
	case m.surface == surfacePlanQuestion && m.planQuestion != nil && msg.Mouse().Y >= len(screen.top)+screen.feedRows:
		m.planQuestion.Scroll(delta)
	default:
		m.scrollBy(delta)
	}
	return m, nil
}

// openEntryAt shows or hides what the clicked row leaves out.
func (m *Model) openEntryAt(line int) tea.Cmd {
	if line >= m.feed.len() || m.feed.expanded {
		return nil
	}
	clicked := m.feed.line(line)
	if kind := m.entries[clicked.entry].kind; !clicked.header && kind != entryTool && kind != entryThought || ansi.Strip(clicked.text) == "" {
		return nil
	}
	m.toggleStep(clicked)
	from, to := m.step(clicked.entry)
	return m.loadMissingDetails(m.entries[from:to]...)
}

// placeComposerCursor moves the prompt's cursor to a clicked cell.
func (m *Model) placeComposerCursor(row, column int) {
	layout := m.composerLayout()
	if row += layout.scrollRow; row >= len(layout.rows) {
		return
	}
	target := layout.rows[row]
	display := target.Start
	for display < target.End && ansi.StringWidth(string(layout.projection.Runes[target.Start:display+1])) <= column {
		display++
	}
	setComposerCursorOffset(&m.input, layout.projection.DisplayToRaw[display])
	m.realignComposer()
}
