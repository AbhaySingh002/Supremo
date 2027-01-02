package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/composer"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

type entryKind int

const (
	entryUser entryKind = iota
	entryCommand
	entryStatus
	entryTool
	entryAssistant
	entryThought
	entryError
	entryTodos
	entryWork // what a finished run did, in one line
)

// transcriptEntry is one item of the conversation. Entries are append-only
// and stop changing once settled, so each is rendered once (see feed.go).
type transcriptEntry struct {
	kind       entryKind
	content    string
	streaming  bool // still receiving assistant or reasoning deltas
	flushed    int  // bytes of a streaming answer already rendered for good
	expanded   bool // opened with a click
	opened     bool // first of a folded step whose parts are shown
	tool       string
	toolStatus string
	toolCallID string
	artifactID string
	arguments  string
	details    string
	summary    string // short outcome such as "12 matches"
	startTime  time.Time
	duration   time.Duration
}

// settled reports whether the entry has reached its final form.
func (e transcriptEntry) settled() bool {
	return !e.streaming && !(e.kind == entryTool && e.toolStatus == "running")
}

// appendEntry adds a finished entry to the conversation.
func (m *Model) appendEntry(kind entryKind, content string) {
	m.addEntry(transcriptEntry{kind: kind, content: cleanText(content)})
}

func (m *Model) addEntry(entry transcriptEntry) {
	m.entries = append(m.entries, entry)
	m.dirty = true
	if last := len(m.entries) - 2; last >= 0 && m.midway(last) {
		m.redrawLast(last)
	}
}

// midway reports whether an assistant message was a remark on the way to an
// answer: the agent went on working right after it.
func (m Model) midway(index int) bool {
	if m.entries[index].kind != entryAssistant || index+1 >= len(m.entries) {
		return false
	}
	next := m.entries[index+1]
	return next.kind == entryThought || next.kind == entryTool && next.tool != "local_shell"
}

// activityRow reports whether an entry is a progress row of a turn.
func activityRow(entry transcriptEntry) bool {
	return entry.kind == entryThought || entry.kind == entryTool || entry.kind == entryStatus || entry.kind == entryWork
}

// gutter is the margin on both sides of the chat.
func (m Model) gutter() int {
	switch {
	case m.chatColumns() >= 80:
		return 2
	case m.chatColumns() >= 40:
		return 1
	}
	return 0
}

// textWidth is the width between the margins.
func (m Model) textWidth() int { return max(1, m.chatColumns()-2*m.gutter()) }

// composerWidth is the width inside the prompt's box.
func (m Model) composerWidth() int { return max(1, m.textWidth()-2*composerInset) }

// renderEntry draws one entry. expanded shows everything the compact
// conversation leaves out.
func (m Model) renderEntry(entry transcriptEntry, expanded bool) string {
	width := m.textWidth()
	hang := func(marker, body string) string {
		return components.Hang(marker+" ", components.Wrap(body, width-ansi.StringWidth(marker)-1))
	}
	switch entry.kind {
	case entryUser:
		prompt, files := composer.CleanUserPrompt(entry.content)
		body := m.renderMentionText(prompt)
		for _, file := range files {
			body += "\n" + m.styles.Info.Render(composer.MentionMarker(false)+" "+file)
		}
		return m.renderPrompt(body)
	case entryCommand:
		return hang(m.styles.User.Render(m.styles.Glyph("❯", ">")), m.styles.Muted.Render(entry.content))
	case entryStatus, entryWork:
		return hang(m.styles.Muted.Render(m.styles.Glyph("·", "-")), m.styles.Muted.Render(entry.content))
	case entryTool:
		return m.renderTool(entry, expanded)
	case entryAssistant:
		return m.renderAnswer(entry.content, true)
	case entryThought:
		return m.renderThought(entry, expanded)
	case entryError:
		return m.formatUserError(entry.content, width)
	case entryTodos:
		return components.Wrap(entry.content, width)
	}
	return components.Wrap(entry.content, width)
}

// renderPrompt draws what the user sent as a tinted band, so turns are easy to
// find while scrolling.
func (m Model) renderPrompt(body string) string {
	marker := m.styles.Glyph("❯", ">") + " "
	width := m.textWidth()
	room := max(1, width-components.Width(marker))
	lines := strings.Split(ansi.Strip(components.Wrap(body, room)), "\n")
	for i, line := range lines {
		lines[i] = m.styles.PromptMarker.Render(marker) + m.styles.Prompt.Width(room).Render(line)
		marker = "  "
	}
	return strings.Join(lines, "\n")
}

// renderAnswer draws assistant Markdown under a hanging marker. Only the
// first piece of a streamed answer carries the marker.
func (m Model) renderAnswer(content string, first bool) string {
	width := max(1, m.textWidth()-2)
	content = strings.TrimSpace(stripReasoningTags(content))
	if content == "" {
		return ""
	}
	body, err := rendering.RenderMarkdownContent(strings.ReplaceAll(content, "\t", "    "), width, min(100, width))
	if err != nil || body == "" {
		body = components.Wrap(content, width)
	}
	marker := "  "
	if first {
		marker = m.styles.Assistant.Render(m.styles.Glyph("●", "*")) + " "
	}
	return components.Hang(marker, body)
}

// thoughtPreviewLines is how many of the newest reasoning lines stay visible
// while the model is still thinking.
const thoughtPreviewLines = 3

// renderThought draws reasoning as a live preview, a one-line summary once
// finished, or in full when expanded.
func (m Model) renderThought(entry transcriptEntry, expanded bool) string {
	width := max(1, m.textWidth()-2)
	content := strings.TrimSpace(stripReasoningTags(entry.content))
	marker, label := m.styles.QuietAccent.Render(m.styles.Glyph("✻", "*"))+" ", "Thought"
	if entry.duration >= time.Second {
		label = "Thought for " + formatDuration(entry.duration)
	}
	header := marker + m.styles.Faint.Render(label)
	if content == "" && entry.streaming {
		return ""
	}
	if content == "" || !entry.streaming && !expanded {
		return header
	}
	var lines []string
	if expanded && !entry.streaming {
		if body, err := rendering.RenderMarkdownContent(content, width, width); err == nil {
			lines = strings.Split(ansi.Strip(body), "\n")
		}
	}
	if lines == nil {
		lines = strings.Split(components.Wrap(plainReasoning(content), width), "\n")
	}
	if !expanded && len(lines) > thoughtPreviewLines {
		lines = lines[len(lines)-thoughtPreviewLines:]
	}
	style := m.styles.Faint
	if entry.streaming {
		style = m.styles.Dim // what is happening now is a little louder
	}
	for i, line := range lines {
		lines[i] = style.Render(strings.TrimRight(line, " "))
	}
	body := strings.Join(lines, "\n")
	if entry.streaming && !expanded {
		// The status line already says "Thinking"; here the icon is enough.
		return components.Hang(m.styles.Accent.Render(m.spinner.View())+" ", body)
	}
	return header + "\n" + components.Hang("  ", body)
}

var reasoningTagPattern = regexp.MustCompile(`(?i)</?(thought|thinking|status)>`)

// stripReasoningTags removes the XML-style wrappers some models put around
// reasoning so they never reach the transcript.
func stripReasoningTags(text string) string {
	return reasoningTagPattern.ReplaceAllString(text, "")
}

var markdownEmphasis = strings.NewReplacer("**", "", "__", "", "`", "")

// plainReasoning is the cheap Markdown cleanup used for live previews:
// emphasis markers and heading hashes are dropped, wording is untouched.
func plainReasoning(text string) string {
	lines := strings.Split(markdownEmphasis.Replace(text), "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "#") {
			lines[i] = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		}
	}
	return strings.Join(lines, "\n")
}

// cleanText removes terminal escape sequences and control characters from
// untrusted text. Escapes go first: dropping only the ESC byte would leave
// their tails ("[31m") on screen.
func cleanText(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 && r != 0x7f && (r < 0x80 || r > 0x9f) {
			return r
		}
		return -1
	}, ansi.Strip(strings.ReplaceAll(value, "\r\n", "\n")))
}

// maxDetailCells bounds the tool output kept in memory per entry; the full
// result stays in the session's artifacts.
const maxDetailCells = 12_000

// safeText is cleanText bounded for tool output.
func safeText(value string) string { return components.Truncate(cleanText(value), maxDetailCells) }

func formatDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return d.Round(time.Second).String()
	}
}
