package ui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// screenLayout is where the parts of the screen sit. Drawing, scrolling, the
// cursor, and mouse clicks all use it, so they cannot disagree.
type screenLayout struct {
	top         []string // the bar above the conversation
	feedRows    int      // height of the conversation, or of the dialog over it
	bottom      []string // everything below it
	composerTop int      // screen row of the first prompt row, or -1
	modal       bool     // a dialog has replaced the whole screen
}

func (m Model) screen() screenLayout {
	top := m.topRows()
	if m.modal() {
		return screenLayout{top: top, feedRows: m.height - len(top), composerTop: -1, modal: true}
	}
	bottom, composerTop := m.bottomRows()
	if len(top)+len(bottom) >= m.height {
		top = nil
	}
	if clipped := len(bottom) - m.height; clipped > 0 {
		bottom = bottom[clipped:]
		composerTop = max(-1, composerTop-clipped)
	}
	layout := screenLayout{top: top, feedRows: m.height - len(top) - len(bottom), bottom: bottom, composerTop: -1}
	if composerTop >= 0 {
		layout.composerTop = len(top) + layout.feedRows + composerTop
	}
	return layout
}

// modal reports whether the open dialog takes the whole screen. Questions
// from a run do not: they are answered with the conversation in view.
func (m Model) modal() bool {
	return m.surface != surfaceNone && m.surface != surfaceApproval && m.surface != surfacePlanQuestion && m.surface != surfaceSideQuestion &&
		m.surface != surfaceFind && m.surface != surfaceChanges
}

func (m Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	if m.quitting {
		return v
	}
	screen := m.screen()
	var rows []string
	switch {
	case m.surface == surfaceDiff:
		rows = strings.Split(m.diffView(), "\n")
	case screen.modal:
		rows = strings.Split(lipgloss.Place(m.textWidth(), screen.feedRows, lipgloss.Center, lipgloss.Center, m.dialogView()), "\n")
	case m.atHome():
		rows = strings.Split(lipgloss.Place(m.textWidth(), screen.feedRows, lipgloss.Center, lipgloss.Center, m.homeView(screen.feedRows)), "\n")
	default:
		rows = m.feedView(screen.feedRows)
	}
	if len(rows) > screen.feedRows {
		rows = rows[:screen.feedRows]
	}
	indent := func(rows []string, margin int) []string {
		out := make([]string, len(rows))
		for i, row := range rows {
			if row != "" {
				row = strings.Repeat(" ", margin) + row
			}
			out[i] = row
		}
		return out
	}
	rows = indent(append(append([]string(nil), rows...), screen.bottom...), m.gutter())
	if m.sideBeside() {
		rows = m.besideSide(rows)
	}
	full := m
	full.side.open, full.changes.open = false, false
	rows = append(indent(screen.top, full.gutter()), rows...)
	v.Content = strings.Join(rows, "\n")
	if m.styles.Ascii {
		v.Content = ansi.Strip(v.Content)
	}
	if screen.composerTop >= 0 {
		v.Cursor = m.composerCursor(screen.composerTop)
	}
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	v.KeyboardEnhancements.ReportAlternateKeys = true
	v.WindowTitle = m.windowTitle()
	if m.active != nil {
		v.ProgressBar = tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	}
	v.ProgramStatus = m.programStatus()
	if m.used && !m.temporary && m.executable != "" {
		v.ProgramResume = &tea.ProgramResume{Args: []string{m.executable, "--resume", m.session.ID}, Dir: m.workspace}
	}
	return v
}

// programStatus tells terminals that show it in their tabs what Supremo is
// doing; others ignore it.
func (m Model) programStatus() *tea.ProgramStatus {
	switch {
	case m.surface == surfaceApproval:
		return &tea.ProgramStatus{State: tea.ProgramStateBlocked, Kind: tea.ProgramStatusKindPermission}
	case m.surface == surfacePlanQuestion:
		return &tea.ProgramStatus{State: tea.ProgramStateBlocked, Kind: tea.ProgramStatusKindQuestion}
	case m.active != nil:
		return &tea.ProgramStatus{State: tea.ProgramStateWorking}
	}
	return &tea.ProgramStatus{State: tea.ProgramStateIdle}
}

// notify shows a desktop notification, unless the user is looking anyway.
func (m Model) notify(text string) tea.Cmd {
	if m.terminalFocused {
		return nil
	}
	return tea.Notify("Supremo", text)
}

func (m Model) windowTitle() string {
	title := "Supremo"
	if m.active != nil {
		title = m.styles.Glyph("✻", "*") + " " + title
	}
	if name := m.chatTitle(); name != "" {
		title += " · " + name
	}
	return title
}

// bottomRows draws everything below the conversation: the run status, and the
// composer or the question that replaced it. composerTop is the row of the
// first prompt row, or -1.
func (m Model) bottomRows() (rows []string, composerTop int) {
	add := func(block string) {
		if block != "" {
			rows = append(rows, strings.Split(block, "\n")...)
		}
	}
	rows = append(rows, m.readingNotice())
	if activity := m.activityView(); activity != "" {
		add(activity)
		rows = append(rows, "")
	}
	if dialog := m.dialogView(); dialog != "" {
		add(dialog)
		return rows, -1
	}
	switch {
	case m.paletteOpen:
		add(m.palette.View())
	case m.mentionOpen:
		add(m.mentionMenu.View())
	}
	composerTop = len(rows) + 1
	add(m.composerBox())
	add(m.statusLine())
	return rows, composerTop
}

// readingNotice fills the gap above the composer while newer output is out of
// sight.
func (m Model) readingNotice() string {
	if !m.feed.reading {
		return ""
	}
	below := max(1, m.feed.len()-m.feed.top-m.feedRows)
	return m.styles.Accent.Render(m.styles.Glyph("↓", "v")+" "+countOf(below, "more line")) + m.styles.Muted.Render(" · ctrl+end or scroll down to follow")
}

// composerInset is the border and padding left of the prompt.
const composerInset = 2

func (m Model) composerBox() string {
	style := m.styles.Composer
	switch {
	case strings.HasPrefix(strings.TrimSpace(m.input.Value()), "!"):
		style = style.BorderForeground(m.styles.Shell.GetForeground())
	case m.planDraft || m.session.PlanModeActive():
		style = style.BorderForeground(m.styles.Accent.GetForeground())
	case m.session.ApprovalMode == "superman":
		style = style.BorderForeground(m.styles.ApprovalDanger.GetForeground())
	}
	return style.Width(m.textWidth()).Render(m.composerRowsView())
}

// activityView shows what the agent is doing: checklist, subagents, queued
// messages, and the running step.
func (m Model) activityView() string {
	if m.active == nil {
		return ""
	}
	var lines []string
	if m.surface != surfaceApproval && m.surface != surfacePlanQuestion {
		label := m.activityText
		if m.retryAttempt > 0 {
			label = "Reconnecting, attempt " + formatCount(m.retryAttempt)
		} else if label == "" {
			label = "Working"
		}
		if m.cancelling {
			label = "Stopping"
		}
		notes := []string{formatElapsed(m.active.started)}
		if !m.cancelling {
			notes = append(notes, "esc to interrupt")
		}
		label += m.styles.Glyph("…", "...")
		text := m.styles.Muted.Render(label)
		if !m.brain.still && !m.styles.Ascii {
			text = components.Shimmer(label, m.styles.Muted, m.styles.Title, time.Since(m.active.started).Seconds())
		}
		left := m.styles.Accent.Render(m.spinner.View()) + " " + text
		lines = append(lines, left+m.styles.Muted.Render(" ("+strings.Join(notes, " · ")+")"))
	}
	if todos := m.renderTodos(m.todos); todos != "" {
		lines = append(lines, strings.Split(components.Hang("  ", todos), "\n")...)
	}
	for _, agent := range m.agents {
		if status := strings.ToLower(agent.Status); status == "running" || status == "queued" || status == "cancelling" {
			lines = append(lines, "  "+m.styles.Info.Render(m.styles.Glyph("◇", "o"))+" "+agent.Label+m.styles.Muted.Render(" · "+status))
		}
	}
	lines = append(lines, m.waitingView()...)
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], m.textWidth(), "…")
	}
	return strings.Join(lines, "\n")
}

// dialogView draws the open dialog.
func (m Model) dialogView() string {
	width, height := m.cardWidth(), m.cardHeight()
	card := func(style lipgloss.Style, title string, body ...string) string {
		if m.overlayError != "" {
			body = append(body, m.styles.Error.Render(m.overlayError))
		}
		return components.Card(style, width, title, strings.Join(body, "\n"))
	}
	waiting := func(text string) string {
		return m.styles.Accent.Render(m.spinner.View()) + m.styles.Muted.Render(" "+text)
	}
	switch m.surface {
	case surfaceSessions, surfaceProvider, surfaceModel:
		if m.selector == nil {
			return waiting(map[surfaceKind]string{surfaceSessions: "Loading chats…", surfaceProvider: "Switching provider…", surfaceModel: "Refreshing configured providers…"}[m.surface])
		}
		body := []string{m.selector.View()}
		if m.catalogNote != "" {
			body = append(body, m.styles.Warning.Render("! "+m.catalogNote))
		}
		return card(m.styles.Overlay, "", body...)
	case surfaceCredential:
		if m.credential != nil {
			return m.credential.View(width, height, m.spinner.View())
		}
	case surfacePlanQuestion:
		if m.planQuestion != nil {
			return m.planQuestion.View(m.textWidth(), height)
		}
	case surfaceApproval:
		if m.approval != nil {
			return m.approval.View(min(100, m.textWidth()), min(18, height))
		}
	case surfaceSideQuestion:
		if !m.sideBeside() {
			return m.sideCard()
		}
	case surfaceFind:
		return m.findView()
	case surfaceKrypton:
		return card(m.styles.Modal, m.styles.Error.Render("Remove Supremo state"),
			components.Wrap("This deletes every saved chat and all Supremo data of this folder, then exits. Your project files stay as they are.", max(1, width-m.styles.Modal.GetHorizontalFrameSize())), m.overlayInput.View(), m.styles.Muted.Render("enter confirm · esc cancel"))
	case surfaceBrowser:
		return card(m.styles.Overlay, "", m.browserView(min(width, 80)-m.styles.Overlay.GetHorizontalFrameSize()))
	case surfaceHelp:
		return card(m.styles.Overlay, m.styles.Title.Render("Shortcuts"), m.helpText())
	}
	return ""
}

// diffView draws the workspace diff.
func (m Model) diffView() string {
	title := components.Truncate(m.styles.Title.Render("Workspace changes")+"  "+m.styles.Muted.Render(m.diffSummary), m.textWidth())
	return title + "\n\n" + m.diffViewport.View() + "\n" + m.styles.Muted.Render(m.help.ShortHelpView(m.keys.Viewer.ShortHelp()))
}

func (m Model) composerPrompt() string {
	style := m.styles.Accent
	if m.surface == surfaceSideQuestion || m.surface == surfaceChanges {
		style = m.styles.Dim // the panel has the keyboard
	}
	prompt := style.Render(m.styles.Glyph("❯", ">"))
	if m.planDraft {
		prompt = m.styles.Accent.Render("plan") + " " + prompt
	}
	return prompt
}

func (m Model) composerPromptWidth() int { return ansi.StringWidth(m.composerPrompt()) + 1 }

func (m Model) placeholder() string {
	if m.active != nil && !m.planDraft {
		if m.active.kind != taskAgent {
			return "Write your next message"
		}
		return "Tell Supremo something while it works"
	}
	return m.input.Placeholder
}

// composerRowsView draws the visible rows of the prompt being edited.
func (m Model) composerRowsView() string {
	if m.input.Value() == "" {
		return m.composerPrompt() + " " + m.styles.Muted.Render(components.Truncate(m.placeholder(), m.composerWidth()-m.composerPromptWidth()))
	}
	layout := m.composerLayout()
	var rows []string
	for index := layout.scrollRow; index < min(len(layout.rows), layout.scrollRow+layout.visibleRows); index++ {
		rows = append(rows, m.renderComposerRow(layout.projection, layout.rows[index].Start, layout.rows[index].End))
	}
	return components.Hang(m.composerPrompt()+" ", strings.Join(rows, "\n"))
}

// composerCursor places the terminal's own cursor; top is the screen row of the
// first visible composer row.
func (m Model) composerCursor(top int) *tea.Cursor {
	if !m.terminalFocused || !m.input.Focused() {
		return nil
	}
	layout := m.composerLayout()
	row := composerCursorRow(layout)
	if row < layout.scrollRow || row >= layout.scrollRow+layout.visibleRows {
		return nil
	}
	start := layout.rows[row].Start
	end := min(layout.cursorDisplay, layout.rows[row].End)
	x := ansi.StringWidth(string(layout.projection.Runes[start:max(start, end)])) + m.gutter() + composerInset + m.composerPromptWidth()
	cursor := tea.NewCursor(x, top+row-layout.scrollRow)
	cursor.Blink = true
	return cursor
}
