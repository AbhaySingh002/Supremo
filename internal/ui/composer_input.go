package ui

import (
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/composer"
)

type composerVisualRow = composer.VisualRow

type composerLayoutState struct {
	projection    composer.MentionProjection
	rows          []composerVisualRow
	cursorDisplay int
	scrollRow     int
	visibleRows   int
}

// resizeComposer refits the editor after its text or cursor changed.
func (m *Model) resizeComposer() {
	rows, cursorRow := composerMetrics(m.input)
	targetHeight := min(m.maxComposerRows(), max(1, rows))
	if targetHeight != m.input.Height() {
		m.layout()
		return
	}
	m.syncComposerOffset(rows, cursorRow)
}

func composerRows(input textarea.Model) int {
	rows, _ := composerMetrics(input)
	return rows
}

func composerMentionTokens(input textarea.Model) []composer.MentionToken {
	spans := composer.MentionTokens(input.Value())
	if active, ok := composer.ActiveMention(input.Value(), composerCursorOffset(input)); ok {
		kept := spans[:0]
		for _, span := range spans {
			if span.Start != active.Start || span.End != active.End {
				kept = append(kept, span)
			}
		}
		spans = kept
	}
	return spans
}

// composerLayout wraps the prompt and locates the cursor in it.
func composerLayout(input textarea.Model) composerLayoutState {
	projection := composer.ProjectMentions(input.Value(), composerMentionTokens(input))
	state := composerLayoutState{projection: projection, rows: composer.ComputeVisualRows(projection.Runes, input.Width())}
	if cursor := min(composerCursorOffset(input), len(projection.RawToDisplay)-1); cursor >= 0 {
		state.cursorDisplay = projection.RawToDisplay[cursor]
	}
	return state
}

func (m Model) composerLayout() composerLayoutState {
	state := composerLayout(m.input)
	state.scrollRow, state.visibleRows = m.inputOffset, max(1, m.input.Height())
	return state
}

func composerMetrics(input textarea.Model) (rows, cursorRow int) {
	layout := composerLayout(input)
	return len(layout.rows), composerCursorRow(layout)
}

// composerCursorRow finds the visual row that holds the cursor.
func composerCursorRow(layout composerLayoutState) int {
	display := min(max(0, layout.cursorDisplay), len(layout.projection.Runes))
	last := 0
	for row, target := range layout.rows {
		if display >= target.Start && display < target.End {
			return row
		}
		if display == target.End && (row == len(layout.rows)-1 || target.Start == target.End ||
			target.End < len(layout.projection.Runes) && layout.projection.Runes[target.End] == '\n') {
			last = row
		}
	}
	return last
}

func moveComposerCursor(input *textarea.Model, line int) {
	for input.Line() > line {
		input.CursorStart()
		input.CursorUp()
	}
	for input.Line() < line {
		input.CursorEnd()
		input.CursorDown()
	}
}

func (m *Model) realignComposer() {
	rows, cursorRow := composerMetrics(m.input)
	m.syncComposerOffset(rows, cursorRow)
}

func (m *Model) syncComposerOffset(rows, cursorRow int) {
	m.inputOffset = min(m.inputOffset, max(0, rows-m.input.Height()))
	if cursorRow < m.inputOffset {
		m.inputOffset = cursorRow
	} else if cursorRow >= m.inputOffset+m.input.Height() {
		m.inputOffset = cursorRow - m.input.Height() + 1
	}
}

func (m *Model) moveComposerVisualCursor(delta int) bool {
	if len(composerMentionTokens(m.input)) == 0 {
		return false
	}
	layout := composerLayout(m.input)
	_, current := composerMetrics(m.input)
	target := current + delta
	if target < 0 || target >= len(layout.rows) {
		return false
	}
	cursor := min(composerCursorOffset(m.input), len(layout.projection.RawToDisplay)-1)
	display := layout.projection.RawToDisplay[cursor]
	column := max(0, display-layout.rows[current].Start)
	display = min(layout.rows[target].End, layout.rows[target].Start+column)
	setComposerCursorOffset(&m.input, layout.projection.DisplayToRaw[display])
	m.resizeComposer()
	return true
}

func composerCursorOffset(input textarea.Model) int {
	offset := input.LineInfo().StartColumn + input.LineInfo().ColumnOffset
	for _, line := range strings.Split(input.Value(), "\n")[:input.Line()] {
		offset += len([]rune(line)) + 1
	}
	return offset
}

func setComposerCursorOffset(input *textarea.Model, offset int) {
	offset = max(0, offset)
	for line, text := range strings.Split(input.Value(), "\n") {
		width := len([]rune(text))
		if offset <= width {
			moveComposerCursor(input, line)
			input.SetCursorColumn(offset)
			updated, _ := input.Update(nil)
			*input = updated
			return
		}
		offset -= width + 1
	}
	input.CursorEnd()
	updated, _ := input.Update(nil)
	*input = updated
}

func (m *Model) checkBackslashNewline() bool {
	val := m.input.Value()
	if strings.HasSuffix(val, "\\") {
		m.input.SetValue(strings.TrimSuffix(val, "\\") + "\n")
		m.input.CursorEnd()
		m.resizeComposer()
		return true
	}
	cursor := composerCursorOffset(m.input)
	runes := []rune(val)
	if cursor > 0 && cursor <= len(runes) && runes[cursor-1] == '\\' {
		newRunes := make([]rune, 0, len(runes))
		newRunes = append(newRunes, runes[:cursor-1]...)
		newRunes = append(newRunes, '\n')
		newRunes = append(newRunes, runes[cursor:]...)
		m.input.SetValue(string(newRunes))
		setComposerCursorOffset(&m.input, cursor)
		m.resizeComposer()
		return true
	}
	return false
}

// setPrompt replaces the prompt text with the cursor at its end.
func (m *Model) setPrompt(value string) tea.Cmd {
	m.input.SetValue(value)
	m.input.CursorEnd()
	m.resizeComposer()
	return tea.Batch(m.updatePalette(), m.updateMentionMenu())
}

// resetHistoryCursor ends history browsing once the prompt is edited.
func (m *Model) resetHistoryCursor() {
	m.historyIndex, m.historyDraft, m.historyQuery = len(m.inputHistory), "", ""
}

func (m *Model) resetComposer() {
	m.input.Reset()
	m.input.Placeholder = composerPlaceholder
	if m.planDraft {
		m.input.Placeholder = planPlaceholder
	}
	m.closeMentionMenu()
	m.paletteOpen, m.inputOffset = false, 0
	m.resetHistoryCursor()
	m.layout()
}

func (m *Model) setPlanDraft(enabled bool) {
	m.planDraft = enabled
	m.resetComposer()
	m.hint = map[bool]string{true: "Plan mode: describe the change you want to plan. Esc leaves.", false: "Plan mode cancelled."}[enabled]
}

// navigateInputHistory recalls earlier prompts when the cursor is already on
// the first or last row, as shells do.
func (m *Model) navigateInputHistory(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	browsing := m.historyIndex < len(m.inputHistory)
	switch {
	case keyIs(msg, "up"):
		info := m.input.LineInfo()
		if len(m.inputHistory) == 0 || !browsing && (m.input.Line() != 0 || info.RowOffset != 0) {
			return false, nil
		}
		if !browsing {
			m.historyDraft = m.input.Value()
		}
		m.historyIndex = max(0, m.historyIndex-1)
	case keyIs(msg, "down") && browsing:
		m.historyIndex++
	default:
		return false, nil
	}
	value := m.historyDraft
	if m.historyIndex < len(m.inputHistory) {
		value = m.inputHistory[m.historyIndex]
	}
	m.input.SetValue(value)
	m.input.CursorEnd()
	m.paletteOpen, m.historyQuery = false, ""
	m.resizeComposer()
	return true, nil
}

// searchHistory finds the next older prompt containing what was typed.
func (m *Model) searchHistory() {
	if m.historyQuery == "" {
		m.historyQuery, m.historyIndex = m.input.Value(), len(m.inputHistory)
	}
	query := strings.ToLower(m.historyQuery)
	for index := m.historyIndex - 1; index >= 0; index-- {
		if strings.Contains(strings.ToLower(m.inputHistory[index]), query) {
			m.historyIndex, m.paletteOpen = index, false
			m.input.SetValue(m.inputHistory[index])
			m.input.CursorEnd()
			m.resizeComposer()
			return
		}
	}
	m.hint = "No earlier matching prompt."
}

func (m *Model) completeSelectedCommand() tea.Cmd {
	command, ok := m.palette.Selected()
	if !ok {
		return nil
	}
	m.resetHistoryCursor()
	return m.setPrompt(command.Name + " ")
}

func (m Model) exactCommandInput() bool {
	input := strings.TrimSpace(m.input.Value())
	for _, command := range m.registry.List() {
		if input == command.Name {
			return true
		}
	}
	return false
}

// rememberInput adds a prompt to the history; commands are left out.
func (m *Model) rememberInput(input string) {
	input = strings.TrimSpace(input)
	if input != "" && !strings.HasPrefix(input, "/") && (len(m.inputHistory) == 0 || m.inputHistory[len(m.inputHistory)-1] != input) {
		m.inputHistory = append(m.inputHistory, input)
	}
	m.resetHistoryCursor()
}

// updatePalette opens the command menu while a command name is being typed.
func (m *Model) updatePalette() tea.Cmd {
	value := strings.ToLower(m.input.Value())
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, " \n") {
		m.paletteOpen = false
		return nil
	}
	cmd := m.palette.SetQuery(value)
	m.paletteOpen = len(m.palette.Items()) > 0
	m.layout()
	return cmd
}

func (m *Model) insertPastedText(text string) tea.Cmd {
	m.input.InsertString(strings.ReplaceAll(cleanText(strings.ToValidUTF8(text, "")), "\r", "\n"))
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(nil)
	m.resetHistoryCursor()
	m.resizeComposer()
	return tea.Batch(cmd, m.updatePalette(), m.updateMentionMenu())
}

func (m Model) renderMentionText(value string) string {
	projection := composer.ProjectMentions(value, composer.MentionTokens(value))
	return m.renderComposerRow(projection, 0, len(projection.Runes))
}

func (m Model) renderComposerRow(projection composer.MentionProjection, start, end int) string {
	if start >= end {
		return ""
	}
	start = min(max(0, start), len(projection.Runes))
	end = min(max(start, end), len(projection.Runes))
	if start >= end {
		return ""
	}
	if m.styles.Ascii {
		return string(projection.Runes[start:end])
	}
	runes := projection.Runes[start:end]
	mentions := projection.Mention[start:end]

	var out strings.Builder
	i := 0
	for i < len(runes) {
		// 1. Mentions have highest precedence
		if mentions[i] {
			j := i
			for j < len(runes) && mentions[j] {
				j++
			}
			out.WriteString(m.styles.Accent.Render(string(runes[i:j])))
			i = j
			continue
		}

		// 2. Slash commands (/mode, /diff, /plan, /copy, etc.) at line start
		if start == 0 && i == 0 && runes[0] == '/' {
			j := i + 1
			for j < len(runes) && !unicode.IsSpace(runes[j]) {
				j++
			}
			out.WriteString(m.styles.Accent.Render(string(runes[i:j])))
			i = j
			continue
		}

		if start == 0 && i == 0 && runes[0] == '!' { // a shell command
			out.WriteString(m.styles.Shell.Render("!"))
			i++
			continue
		}

		// 3. Inline code `...`
		if runes[i] == '`' {
			j := i + 1
			for j < len(runes) && runes[j] != '`' && runes[j] != '\n' {
				j++
			}
			if j < len(runes) && runes[j] == '`' {
				out.WriteString(m.styles.Info.Render(string(runes[i : j+1])))
				i = j + 1
				continue
			}
		}

		// 4. Bold **...**
		if i+1 < len(runes) && runes[i] == '*' && runes[i+1] == '*' {
			j := i + 2
			for j+1 < len(runes) && !(runes[j] == '*' && runes[j+1] == '*') && runes[j] != '\n' {
				j++
			}
			if j+1 < len(runes) && runes[j] == '*' && runes[j+1] == '*' {
				out.WriteString(m.styles.Text.Bold(true).Render(string(runes[i : j+2])))
				i = j + 2
				continue
			}
		}

		// 5. Italic *...*
		if runes[i] == '*' {
			j := i + 1
			for j < len(runes) && runes[j] != '*' && runes[j] != '\n' {
				j++
			}
			if j < len(runes) && runes[j] == '*' {
				out.WriteString(m.styles.Text.Italic(true).Render(string(runes[i : j+1])))
				i = j + 1
				continue
			}
		}

		// 6. Heading prefix (# , ## , ### )
		if i == 0 && runes[0] == '#' {
			j := i
			for j < len(runes) && runes[j] == '#' {
				j++
			}
			if j < len(runes) && runes[j] == ' ' {
				out.WriteString(m.styles.Title.Render(string(runes[i : j+1])))
				i = j + 1
				continue
			}
		}

		// 7. List prefix (- , * )
		if i == 0 && (runes[0] == '-' || runes[0] == '*') && len(runes) > 1 && runes[1] == ' ' {
			out.WriteString(m.styles.Accent.Render(string(runes[:2])))
			i = 2
			continue
		}

		// 8. Blockquote prefix (> )
		if i == 0 && runes[0] == '>' && len(runes) > 1 && runes[1] == ' ' {
			out.WriteString(m.styles.Muted.Render(string(runes[:2])))
			i = 2
			continue
		}

		// Plain text run
		j := i + 1
		for j < len(runes) {
			if mentions[j] || runes[j] == '`' || (runes[j] == '*' && (j+1 >= len(runes) || runes[j+1] == '*')) {
				break
			}
			j++
		}
		out.WriteString(m.styles.Text.Render(string(runes[i:j])))
		i = j
	}
	return out.String()
}
