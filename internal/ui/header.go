package ui

import (
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// wordmark is Supremo's logo.
var wordmark = strings.Join([]string{
	"░█▀▀░█░█░█▀█░█▀▄░█▀▀░█▄█░█▀█",
	"░▀▀█░█░█░█▀▀░█▀▄░█▀▀░█░█░█░█",
	"░▀▀▀░▀▀▀░▀░░░▀░▀░▀▀▀░▀░▀░▀▀▀",
}, "\n")

const (
	tagline = "Agentic coding in your local workspace"
	// barBrainColumns is the size of the brain in the top bar.
	barBrainColumns = 10
	// outcomeGlow is how long the brain shows how a run ended.
	outcomeGlow = 3 * time.Second
)

// brainView is the animated brain: large on the start screen, small in the
// top bar. Its frame is kept between ticks, so typing does not redraw it.
type brainView struct {
	still     bool // animations are turned off
	since     time.Time
	outcome   components.BrainMood // how the last run ended
	outcomeAt time.Time
	frame     []string
	shown     brainFrame
	ticks     int
}

// brainFrame is what a frame was drawn for.
type brainFrame struct {
	columns int
	mood    components.BrainMood
	light   bool
}

// animationsOff reports whether the user asked for a still interface.
func animationsOff() bool {
	switch strings.ToLower(os.Getenv("SUPREMO_ANIMATIONS")) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}

// atHome reports whether the chat is empty, so the start screen is shown.
func (m Model) atHome() bool { return len(m.entries) == 0 && m.active == nil }

func (m Model) brainMood() components.BrainMood {
	switch {
	case m.surface == surfaceApproval || m.surface == surfacePlanQuestion:
		return components.BrainAsk
	case m.active != nil:
		return components.BrainThink
	case time.Since(m.brain.outcomeAt) < outcomeGlow:
		return m.brain.outcome
	case m.introRunning():
		return components.BrainDraw
	case m.homeAlive():
		return components.BrainThink
	}
	return components.BrainRest
}

// introRunning reports whether the start screen is still drawing its brain.
func (m Model) introRunning() bool {
	return !m.brain.still && m.atHome() && time.Since(m.brain.since).Seconds() < components.BrainDrawSeconds
}

// homeAlive reports whether the start screen's brain keeps moving. It rests
// while the user is in another window, so an idle Supremo costs nothing there.
func (m Model) homeAlive() bool {
	return !m.brain.still && m.atHome() && m.terminalFocused && !m.modal() && !m.quitting
}

// brainMoving reports whether the brain needs another frame.
func (m Model) brainMoving() bool {
	return m.introRunning() || m.homeAlive() || time.Since(m.brain.outcomeAt) < outcomeGlow
}

// refreshBrain draws the brain when its size, mood, or theme changed, or when
// the animation clock ticked.
func (m *Model) refreshBrain(ticked bool) {
	want := brainFrame{columns: m.brainColumns(), mood: m.brainMood(), light: theme.Light()}
	if ticked {
		m.brain.ticks++
		// Nobody waits on the start screen, so half the frames are enough.
		if m.homeAlive() && !m.introRunning() && m.brain.ticks%2 == 0 {
			ticked = false
		}
	}
	if want == m.brain.shown && !(ticked && m.brainAnimated(want.mood)) {
		return
	}
	m.brain.shown, m.brain.frame = want, nil
	if want.columns > 0 {
		at := time.Since(m.brain.since).Seconds()
		if m.brain.still {
			at = 1
		}
		m.brain.frame = components.Brain(want.columns, want.mood, at)
	}
}

func (m Model) brainAnimated(mood components.BrainMood) bool {
	return !m.brain.still && (mood == components.BrainDraw || mood == components.BrainThink || mood == components.BrainAsk)
}

// brainColumns is the width of the brain the current screen has room for, or
// zero.
func (m Model) brainColumns() int {
	if m.styles.Ascii {
		return 0
	}
	if !m.atHome() {
		if m.tallBar() {
			return barBrainColumns
		}
		return 0
	}
	room := m.height - homeTextRows - 7 // header, prompt, and status
	for _, columns := range []int{34, 28, 22} {
		if components.BrainRows(columns)+1 <= room && columns <= m.textWidth() {
			return columns
		}
	}
	return 0
}

// tallBar reports whether the top bar has room for the logo and the brain.
func (m Model) tallBar() bool { return !m.styles.Ascii && m.height >= 26 && m.width >= 72 }

func (m Model) placeLabel() string {
	place := shortenPath(m.workspace)
	if summary := workspaceSummary(m.workspaceInfo); summary != "" {
		place += "  " + summary
	}
	return place
}

func (m Model) versionLabel() string {
	if m.version == "dev" {
		return ""
	}
	return m.version
}

// chatTitle is the chat's name, or "" while it only has the date it began.
func (m Model) chatTitle() string {
	_, err := time.Parse("Session 2006-01-02 15:04", m.session.Name)
	if err == nil || m.session.Name == m.session.ID {
		return ""
	}
	return strings.Join(strings.Fields(cleanText(m.session.Name)), " ")
}

// topRows is the bar that stays at the top while the chat scrolls: what the
// chat is about, who answers, and where.
func (m Model) topRows() []string {
	m.side.open, m.changes.open = false, false // the bar spans the chat and the panel beside it
	if m.height < 12 {
		return nil
	}
	width := m.textWidth()
	rule := func(width int) string { return m.styles.Rule.Render(strings.Repeat(m.styles.Glyph("─", "-"), width)) }
	if m.atHome() {
		left := m.styles.Title.Render("SUPREMO") + "  " + m.styles.Muted.Render(m.placeLabel())
		return []string{components.SplitLine(left, m.styles.Dim.Render(m.versionLabel()), width), rule(width)}
	}
	title := firstNonEmpty(m.chatTitle(), "New chat")
	if !m.tallBar() {
		about := components.Join("  ", m.styles.Title.Render(title), m.styles.Muted.Render(m.modelLabel()), m.styles.Dim.Render(m.placeLabel()))
		return []string{components.Truncate(m.styles.Accent.Render("SUPREMO")+"  "+about, width), rule(width)}
	}
	left := width - barBrainColumns - 2
	rows := strings.Split(wordmark, "\n")
	for i, about := range []string{m.styles.Title.Render(title), m.styles.Muted.Render(m.modelLabel()), m.styles.Dim.Render(m.placeLabel())} {
		rows[i] = components.Truncate(m.styles.Accent.Render(rows[i])+"   "+about, left)
	}
	rows = append(rows, rule(left))
	for i := range min(len(rows), len(m.brain.frame)) { // the brain sits at the end of the rule
		rows[i] += strings.Repeat(" ", max(0, width-barBrainColumns-components.Width(rows[i]))) + m.brain.frame[i]
	}
	return rows
}

// homeTextRows is the height of the start screen without the brain.
const homeTextRows = 8

// homeView greets an empty chat in the space the conversation will take.
func (m Model) homeView(height int) string {
	blocks := []string{m.styles.Title.Render("Supremo")}
	if !m.styles.Ascii && m.textWidth() >= lipgloss.Width(wordmark) {
		blocks[0] = m.styles.Accent.Render(wordmark)
	}
	// An open menu needs the brain's room.
	if brain := len(m.brain.frame); brain > 0 && brain+1+homeTextRows <= height {
		blocks[0] = strings.Join(m.brain.frame, "\n") + "\n\n" + blocks[0]
	}
	about := m.styles.Muted.Render(m.modelLabel())
	switch {
	case m.provider == "":
		about = m.styles.Muted.Render("Connecting…")
	case !m.credentialReady:
		about = m.styles.Warning.Render("No API key yet") + m.styles.Muted.Render(" · /auth adds one, /provider picks a provider")
	case !m.trusted:
		about = m.styles.Warning.Render("Restricted mode") + m.styles.Muted.Render(" · read-only until you run /trust allow")
	}
	hints := make([]string, 0, 5)
	for _, hint := range [][2]string{{"enter", "send"}, {"ctrl+p", "commands"}, {"shift+tab", "mode"}, {"@", "files"}, {"F1", "help"}} {
		hints = append(hints, m.styles.Title.Render(hint[0])+" "+m.styles.Muted.Render(hint[1]))
	}
	shortcuts := strings.Join(hints, m.styles.Dim.Render("  ·  "))
	if lipgloss.Width(shortcuts) > m.textWidth() {
		shortcuts = strings.Join(hints, "  ")
	}
	blocks = append(blocks, about+"\n"+m.styles.Text.Render(tagline), shortcuts)
	// A short window drops the shortcuts first, then the lines above them.
	for len(blocks) > 1 && lipgloss.Height(strings.Join(blocks, "\n\n")) > height {
		blocks = blocks[:len(blocks)-1]
	}
	var lines []string
	for i, block := range blocks {
		if i > 0 {
			lines = append(lines, "")
		}
		for _, line := range strings.Split(lipgloss.JoinVertical(lipgloss.Center, strings.Split(block, "\n")...), "\n") {
			lines = append(lines, components.Truncate(line, m.textWidth()))
		}
	}
	return lipgloss.JoinVertical(lipgloss.Center, lines...)
}
