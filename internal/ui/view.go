package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// fullscreenRequested reports whether the open view needs the whole terminal.
// Everything else is drawn inline, below the scrollback.
func (m Model) fullscreenRequested() bool { return m.transcriptMode || m.surface == surfaceDiff }

func (m Model) View() tea.View {
	content, cursor, fullscreen := "", (*tea.Cursor)(nil), false
	switch {
	case m.quitting:
		content = strings.Join(m.live, "\n")
	case m.fullscreenRequested() && !m.printing:
		// Lines still on their way to the scrollback must land there before
		// the alternate screen opens.
		fullscreen = true
		content = m.fullscreenView()
	default:
		content, cursor = m.inlineView()
	}
	if m.styles.Ascii {
		content = ansi.Strip(content)
	}
	v := tea.NewView(content)
	v.AltScreen = fullscreen
	v.Cursor = cursor
	v.ReportFocus = true
	v.KeyboardEnhancements.ReportAlternateKeys = true
	if !m.quitting {
		v.WindowTitle = m.windowTitle()
	}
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

// inlineView draws the live area: entries that can still change, the run
// status, and the composer or the dialog that replaced it.
func (m Model) inlineView() (string, *tea.Cursor) {
	var bottom []string
	add := func(block string) {
		if block != "" {
			bottom = append(bottom, strings.Split(block, "\n")...)
		}
	}
	if len(m.entries) > 0 {
		bottom = append(bottom, "")
	}
	if activity := m.activityView(); activity != "" {
		add(activity)
		bottom = append(bottom, "")
	}
	cursorTop := -1
	if dialog := m.dialogView(); dialog != "" {
		add(dialog)
	} else {
		rule := m.styles.Rule.Render(strings.Repeat(m.styles.Glyph("─", "-"), m.textWidth()))
		add(rule)
		cursorTop = len(bottom)
		add(m.composerRowsView())
		add(rule)
	}
	add(m.belowComposerView())

	// The live area must leave room for the next print. Older live rows give
	// way first; the composer always stays visible.
	budget := m.liveRows()
	live := m.live
	if room := budget - len(bottom); room <= 0 {
		live = nil
	} else if len(live) > room {
		live = live[len(live)-room:]
	}
	lines := append(append(make([]string, 0, len(live)+len(bottom)), live...), bottom...)
	clipped := 0
	if len(lines) > budget {
		clipped = len(lines) - budget
		lines = lines[clipped:]
	}
	var cursor *tea.Cursor
	if cursorTop >= 0 {
		cursor = m.composerCursor(len(live) + cursorTop - clipped)
	}
	return strings.Join(lines, "\n"), cursor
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

// dialogView draws the dialog that has taken the composer's place.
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

// belowComposerView is the menu for what is being typed, or the status line.
func (m Model) belowComposerView() string {
	switch {
	case m.surface != surfaceNone:
		return ""
	case m.paletteOpen:
		return m.palette.View()
	case m.mentionOpen:
		return m.mentionMenu.View()
	}
	return m.statusLine()
}

// fullscreenView draws the ctrl+o transcript or the diff inspector.
func (m Model) fullscreenView() string {
	if m.surface == surfaceDiff {
		title := components.Truncate(m.styles.Title.Render("Workspace changes")+"  "+m.styles.Muted.Render(m.diffSummary), m.textWidth())
		return title + "\n\n" + m.diffViewport.View() + "\n" + m.styles.Muted.Render(m.help.ShortHelpView(m.keys.Viewer.ShortHelp()))
	}
	return m.feed.View() + "\n" + m.transcriptFooter()
}

func (m Model) transcriptFooter() string {
	left := m.styles.Accent.Render("Transcript") + m.styles.Muted.Render(" · ")
	return components.SplitLine(left+m.help.ShortHelpView(m.keys.Transcript.ShortHelp()), m.styles.Muted.Render(formatCount(int(m.feed.ScrollPercent()*100))+"%"), m.textWidth())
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
		return m.composerPrompt() + " " + m.styles.Muted.Render(components.Truncate(m.input.Placeholder, m.textWidth()-m.composerPromptWidth()))
	}
	layout := m.composerLayout()
	var rows []string
	for index := layout.scrollRow; index < min(len(layout.rows), layout.scrollRow+layout.visibleRows); index++ {
		rows = append(rows, m.renderComposerRow(layout.projection, layout.rows[index].Start, layout.rows[index].End))
	}
	return components.Hang(m.composerPrompt()+" ", strings.Join(rows, "\n"))
}

// composerCursor places the terminal's own cursor; top is the view row of the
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
	x := ansi.StringWidth(string(layout.projection.Runes[start:max(start, end)])) + m.composerPromptWidth()
	cursor := tea.NewCursor(x, top+row-layout.scrollRow)
	cursor.Blink = true
	return cursor
}
