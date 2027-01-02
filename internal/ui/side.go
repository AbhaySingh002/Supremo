package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

// sidePanel is /btw: one question and its answer. On a wide terminal it stands
// beside the chat and stays while the user works; on a narrow one it takes the
// prompt's place while it is being used. surfaceSideQuestion means that the
// panel has the keyboard.
type sidePanel struct {
	open     bool
	input    textinput.Model
	question string
	answer   string
	err      string
	lines    []string // the rendered answer
	scroll   int
	loading  bool
	cancel   context.CancelFunc
}

// sideBesideWidth is the narrowest terminal with room for both panes.
const sideBesideWidth = 110

// sideBeside reports whether a panel stands beside the chat. The workspace diff
// needs the width itself.
func (m Model) sideBeside() bool {
	return m.width >= sideBesideWidth && (m.side.open || m.changes.open && m.surface != surfaceDiff)
}

// sideColumns is how many columns the panel takes from the chat.
func (m Model) sideColumns() int {
	if !m.sideBeside() {
		return 0
	}
	most := 64
	if !m.side.open {
		most = 90 // code needs more room than an answer
	}
	return max(42, min(most, m.width*2/5))
}

// chatColumns is the width left for the chat.
func (m Model) chatColumns() int { return m.width - m.sideColumns() }

// sideSize is the room inside the panel.
func (m Model) sideSize() (width, height int) {
	if m.sideBeside() {
		return m.sideColumns() - 4, m.height - len(m.topRows()) // divider and margins
	}
	return max(1, m.textWidth()-m.styles.Overlay.GetHorizontalFrameSize()), max(9, min(20, m.height/2)) - m.styles.Overlay.GetVerticalFrameSize()
}

// openSide shows the panel, gives it the keyboard, and asks question if there
// is one.
func (m *Model) openSide(question string) tea.Cmd {
	if !m.side.open {
		m.side.open, m.side.scroll = true, 0
		m.side.input = components.NewTextInput(m.styles.Glyph("❯", ">")+" ", "Ask about this chat", 10)
		m.resetFeed() // the chat has a new width
	}
	m.openSurface(surfaceSideQuestion)
	if question != "" {
		return tea.Batch(m.side.input.Focus(), m.askSide(question))
	}
	return m.side.input.Focus()
}

// closeSide puts the panel away. The answer is kept for the next /btw.
func (m *Model) closeSide() tea.Cmd {
	m.stopSide()
	m.side.open = false
	m.resetFeed()
	return m.leaveSide()
}

// leaveSide gives the keyboard back to the prompt.
func (m *Model) leaveSide() tea.Cmd {
	m.side.input.Blur()
	return m.closeSurface()
}

func (m *Model) askSide(question string) tea.Cmd {
	m.stopSide()
	ctx, cancel := context.WithCancel(m.ctx)
	m.side.question, m.side.answer, m.side.err, m.side.scroll = question, "", "", 0
	m.side.loading, m.side.cancel = true, cancel
	m.side.input.Reset()
	m.renderSideAnswer()
	return sideAnswerCmd(ctx, m.client, m.session.ID, question)
}

// stopSide gives up on an answer that is still on its way.
func (m *Model) stopSide() {
	if m.side.cancel != nil {
		m.side.cancel()
		m.side.cancel, m.side.loading = nil, false
	}
}

func (m Model) updateSideAnswer(msg sideAnswerMsg) Model {
	if errors.Is(msg.err, context.Canceled) || msg.question != m.side.question {
		return m
	}
	m.stopSide()
	m.side.answer = msg.answer
	if msg.err != nil {
		m.side.err = parseUserError(msg.err.Error()).Title
	}
	m.renderSideAnswer()
	return m
}

func (m Model) updateSideKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	page := max(1, m.sideRoom()-1)
	switch {
	case keyIs(msg, "esc"):
		return m, m.closeSide()
	case keyIs(msg, "tab") && m.sideBeside():
		return m, m.leaveSide()
	case keyIs(msg, "up"):
		m.scrollSide(-1)
	case keyIs(msg, "down"):
		m.scrollSide(1)
	case msg.String() == "pgup":
		m.scrollSide(-page)
	case msg.String() == "pgdown":
		m.scrollSide(page)
	case keyIs(msg, "enter"):
		if question := strings.TrimSpace(m.side.input.Value()); question != "" {
			return m, m.askSide(question)
		}
	default:
		m.lastTyped = time.Now() // an approval that opens now must not take these keys
		var cmd tea.Cmd
		m.side.input, cmd = m.side.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// renderSideAnswer lays the answer out once per width, not once per frame.
func (m *Model) renderSideAnswer() {
	width, _ := m.sideSize()
	m.side.input.SetWidth(max(1, width-3))
	m.side.lines = nil
	text := strings.TrimSpace(stripReasoningTags(cleanText(m.side.answer)))
	if text == "" {
		return
	}
	body, err := rendering.RenderMarkdownContent(strings.ReplaceAll(text, "\t", "    "), width, width)
	if err != nil || body == "" {
		body = components.Wrap(text, width)
	}
	m.side.lines = strings.Split(body, "\n")
	m.scrollSide(0)
}

func (m *Model) scrollSide(lines int) {
	m.side.scroll = max(0, min(m.side.scroll+lines, len(m.side.lines)-m.sideRoom()))
}

// sideRoom is how many lines of the answer are in view.
func (m Model) sideRoom() int {
	width, height := m.sideSize()
	head, foot := m.sideHead(width), 3
	return max(1, height-len(head)-foot)
}

// sideHead is the title and the question, which stay while the answer scrolls.
func (m Model) sideHead(width int) []string {
	title := m.styles.Muted
	if m.surface == surfaceSideQuestion {
		title = m.styles.Accent.Bold(true)
	}
	head := []string{components.SplitLine(title.Render("By the way"), m.styles.Dim.Render("not added to the chat"), width), ""}
	if m.side.question == "" {
		return head
	}
	question := strings.Split(components.Wrap(m.side.question, max(1, width-2)), "\n")
	if len(question) > 3 {
		question = append(question[:2], ansi.Truncate(question[2], max(1, width-3), "")+m.styles.Glyph("…", "..."))
	}
	marker := m.styles.User.Render(m.styles.Glyph("❯", ">")) + " "
	return append(append(head, strings.Split(components.Hang(marker, renderLines(m.styles.Text, strings.Join(question, "\n"))), "\n")...), "")
}

// sideRows draws the panel's content: title, question, answer, and its prompt
// at the bottom, like the chat beside it.
func (m Model) sideRows() []string {
	width, height := m.sideSize()
	focused := m.surface == surfaceSideQuestion
	rows := m.sideHead(width)
	room := m.sideRoom()
	top := max(0, min(m.side.scroll, len(m.side.lines)-room))
	shown := m.side.lines[top:min(len(m.side.lines), top+room)]
	switch {
	case m.side.loading:
		shown = []string{m.styles.Accent.Render(m.spinner.View()) + m.styles.Muted.Render(" Answering"+m.styles.Glyph("…", "..."))}
	case m.side.err != "":
		shown = strings.Split(renderLines(m.styles.Error, components.Wrap(m.side.err, width)), "\n")
	case m.side.question == "":
		shown = strings.Split(renderLines(m.styles.Muted, components.Wrap("Ask something quick about this chat. Work in the chat goes on.", width)), "\n")
	}
	rows = append(rows, shown[:min(len(shown), room)]...)
	if m.sideBeside() {
		for len(rows) < height-3 { // the prompt sits at the bottom
			rows = append(rows, "")
		}
	}
	position := ""
	if len(m.side.lines) > room && !m.side.loading {
		position = fmt.Sprintf(" %s %d of %d ", m.styles.Glyph("↑↓", "up/down"), min(len(m.side.lines), top+room), len(m.side.lines))
	}
	rule := m.styles.Rule
	if focused {
		rule = m.styles.Accent
	}
	line := strings.Repeat(m.styles.Glyph("─", "-"), max(0, width-components.Width(position)-2))
	help := "enter ask · esc close"
	switch {
	case !focused:
		help = "tab to ask here"
	case m.sideBeside():
		help = "enter ask · tab chat · esc close"
	}
	return append(rows, rule.Render(line)+m.styles.Muted.Render(position)+rule.Render(strings.Repeat(m.styles.Glyph("─", "-"), min(2, width))), m.side.input.View(), m.styles.Dim.Render(components.Truncate(help, width)))
}

// sideCard draws the panel in the prompt's place on a narrow terminal.
func (m Model) sideCard() string {
	return components.Card(m.styles.Overlay, m.textWidth(), "", strings.Join(m.sideRows(), "\n"))
}

// besideSide puts the panel to the right of the chat's rows.
func (m Model) besideSide(rows []string) []string {
	chat, panel := m.chatColumns(), []string(nil)
	if m.side.open {
		panel = m.sideRows()
	} else {
		panel = m.changesRows()
	}
	edge := m.styles.Rule
	if m.surface == surfaceSideQuestion || m.surface == surfaceChanges {
		edge = m.styles.Accent
	}
	divider := edge.Render(m.styles.Glyph("│", "|")) + " "
	out := make([]string, 0, len(rows))
	for i := range max(len(rows), len(panel)) {
		left, right := "", ""
		if i < len(rows) {
			left = ansi.Truncate(rows[i], chat, "")
		}
		if i < len(panel) {
			right = panel[i]
		}
		out = append(out, left+strings.Repeat(" ", max(0, chat-ansi.StringWidth(left)))+divider+right)
	}
	return out
}
