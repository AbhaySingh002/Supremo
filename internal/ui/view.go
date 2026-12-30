package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// screenLayout is where the parts of the screen sit. Drawing, scrolling, the
// cursor, and mouse clicks all use it, so they cannot disagree.
type screenLayout struct {
	feedRows    int      // height of the conversation, which starts at row 0
	bottom      []string // everything below it
	composerTop int      // screen row of the first prompt row, or -1
	modal       bool     // a dialog has replaced the whole screen
}

func (m Model) screen() screenLayout {
	if m.modal() {
		return screenLayout{feedRows: m.height, composerTop: -1, modal: true}
	}
	bottom, composerTop := m.bottomRows()
	if clipped := len(bottom) - m.height; clipped > 0 {
		bottom = bottom[clipped:]
		composerTop = max(-1, composerTop-clipped)
	}
	layout := screenLayout{feedRows: m.height - len(bottom), bottom: bottom, composerTop: -1}
	if composerTop >= 0 {
		layout.composerTop = layout.feedRows + composerTop
	}
	return layout
}

// modal reports whether the open dialog takes the whole screen. Questions
// from a run do not: they are answered with the conversation in view.
func (m Model) modal() bool {
	return m.surface != surfaceNone && m.surface != surfaceApproval && m.surface != surfacePlanQuestion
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
		rows = strings.Split(lipgloss.Place(m.textWidth(), m.height, lipgloss.Center, lipgloss.Center, m.dialogView()), "\n")
	case len(m.entries) == 0 && m.active == nil:
		rows = strings.Split(lipgloss.Place(m.textWidth(), screen.feedRows, lipgloss.Center, lipgloss.Center, m.homeView(screen.feedRows)), "\n")
	default:
		rows = m.feedView(screen.feedRows)
	}
	if len(rows) > screen.feedRows {
		rows = rows[:screen.feedRows]
	}
	rows = append(rows, screen.bottom...)
	if margin := strings.Repeat(" ", m.gutter()); margin != "" {
		for i, row := range rows {
			if row != "" {
				rows[i] = margin + row
			}
		}
	}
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
	return v
}

func (m Model) windowTitle() string {
	title := "Supremo"
	if m.active != nil {
		title = m.styles.Glyph("✻", "*") + " " + title
	}
	if name := m.session.Name; name != "" && name != m.session.ID {
		title += " · " + name
	}
	return title
}

// wordmark greets an empty chat.
var wordmark = strings.Join([]string{
	"█▀▀ █ █ █▀█ █▀▄ █▀▀ █▄█ █▀█",
	"▀▀█ █ █ █▀▀ █▀▄ █▀▀ █ █ █ █",
	"▀▀▀ ▀▀▀ ▀   ▀ ▀ ▀▀▀ ▀ ▀ ▀▀▀",
}, "\n")

// homeView fills the pane until the chat has its first message.
func (m Model) homeView(height int) string {
	title := m.styles.Title.Render("Supremo")
	if !m.styles.Ascii && m.textWidth() >= lipgloss.Width(wordmark) {
		title = m.styles.Accent.Render(wordmark)
	}
	about := m.modelLabel()
	if m.version != "" && m.version != "dev" {
		about = m.version + " · " + about
	}
	place := shortenPath(m.workspace)
	if summary := workspaceSummary(m.workspaceInfo); summary != "" {
		place += " · " + summary
	}
	blocks := []string{title, m.styles.Muted.Render(about) + "\n" + m.styles.Muted.Render(place)}
	switch {
	case m.provider == "":
		blocks = append(blocks, m.styles.Muted.Render("Connecting…"))
	case !m.credentialReady:
		blocks = append(blocks, m.styles.Warning.Render("No API key yet")+m.styles.Muted.Render(" · /auth adds one, /provider picks a provider"))
	case !m.trusted:
		blocks = append(blocks, m.styles.Warning.Render("Restricted mode")+m.styles.Muted.Render(" · read-only until you run /trust allow"))
	}
	tips := make([]string, 0, 4)
	for _, tip := range [][2]string{{"/", "commands"}, {"@", "add a file"}, {"!", "run a shell command"}, {"/resume", "earlier chats"}} {
		tips = append(tips, m.styles.Title.Width(10).Render(tip[0])+m.styles.Muted.Width(20).Render(tip[1]))
	}
	blocks = append(blocks, strings.Join(tips, "\n"))
	// A short window keeps the start and drops the tips first.
	for len(blocks) > 1 && lipgloss.Height(strings.Join(blocks, "\n\n")) > height {
		blocks = blocks[:len(blocks)-1]
	}
	for i, block := range blocks {
		lines := strings.Split(block, "\n")
		for j, line := range lines {
			lines[j] = components.Truncate(line, m.textWidth())
		}
		blocks[i] = strings.Join(lines, "\n") + strings.Repeat("\n", min(1, len(blocks)-1-i))
	}
	return lipgloss.JoinVertical(lipgloss.Center, blocks...)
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
		left := m.styles.Accent.Render(m.spinner.View()) + " " + m.styles.Accent.Render(label+m.styles.Glyph("…", "..."))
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
	for _, message := range m.queue {
		first, _, _ := strings.Cut(message, "\n")
		lines = append(lines, m.styles.Muted.Render("  "+m.styles.Glyph("↳", ">")+" queued: "+first))
	}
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
		body := []string{m.styles.Muted.Render("Answers use this chat only. No tools or workspace changes."), m.overlayInput.View()}
		if m.sideLoading {
			body = append(body, waiting("Answering…"))
		} else if m.sideAnswer != "" {
			body = append(body, "", m.renderAnswer(m.sideAnswer, true))
		}
		return card(m.styles.Overlay, m.styles.Title.Render("Side question"), append(body, m.styles.Muted.Render("enter ask · esc close"))...)
	case surfaceKrypton:
		return card(m.styles.Modal, m.styles.Error.Render("Remove Supremo state"),
			"This clears your current session memory and scratchpad.", m.overlayInput.View(), m.styles.Muted.Render("enter confirm · esc cancel"))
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
	prompt := m.styles.Accent.Render(m.styles.Glyph("❯", ">"))
	if m.planDraft {
		prompt = m.styles.Accent.Render("plan") + " " + prompt
	}
	return prompt
}

func (m Model) composerPromptWidth() int { return ansi.StringWidth(m.composerPrompt()) + 1 }

// composerRowsView draws the visible rows of the prompt being edited.
func (m Model) composerRowsView() string {
	if m.input.Value() == "" {
		return m.composerPrompt() + " " + m.styles.Muted.Render(components.Truncate(m.input.Placeholder, m.composerWidth()-m.composerPromptWidth()))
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
