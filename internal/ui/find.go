package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// A terminal's own search cannot see the messages a full-screen program has
// scrolled away, so the chat has one of its own. It searches what the chat
// shows; ctrl+o brings folded steps and output into view first.

// findBar is the search that stands in the prompt's place.
type findBar struct {
	input   textinput.Model
	matches []textSelection // oldest first
	at      int             // the match in view
}

func (m *Model) openFind(text string) tea.Cmd {
	if len(m.entries) == 0 {
		m.hint = "There is nothing to search yet."
		return nil
	}
	m.find = findBar{input: components.NewTextInput("Find ", "a word in this chat", 10)}
	m.find.input.SetValue(text)
	m.openSurface(surfaceFind)
	m.search()
	return m.find.input.Focus()
}

func (m Model) updateFindKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	switch {
	case keyIs(msg, "esc"):
		return m, m.closeSurface()
	case keyIs(msg, "enter", "up"), key.Matches(msg, m.keys.Composer.Find):
		m.showMatch(-1)
	case keyIs(msg, "down"), msg.String() == "shift+enter":
		m.showMatch(1)
	case msg.String() == "pgup":
		m.scrollBy(-max(1, m.feedRows-2))
	case msg.String() == "pgdown":
		m.scrollBy(max(1, m.feedRows-2))
	default:
		return m.typeInFind(msg)
	}
	return m, nil
}

// typeInFind edits the search text and shows the newest match for it.
func (m Model) typeInFind(msg tea.Msg) (Model, tea.Cmd) {
	m.lastTyped = time.Now() // an approval that opens now must not take these keys
	before := m.find.input.Value()
	var cmd tea.Cmd
	m.find.input, cmd = m.find.input.Update(msg)
	if m.find.input.Value() != before {
		m.search()
	}
	return m, cmd
}

func (m *Model) search() {
	m.find.at = -1
	m.showMatch(0)
}

// showMatch moves by step matches, starting over at either end. The chat may
// have grown or been redrawn since the last key, so it is searched again.
func (m *Model) showMatch(step int) {
	m.renderOlder(m.feed.first)
	m.find.matches = m.findMatches(m.find.input.Value())
	count := len(m.find.matches)
	if count == 0 {
		m.find.at = -1
		return
	}
	if m.find.at < 0 {
		m.find.at, step = count-1, 0
	}
	m.find.at = (min(m.find.at, count-1) + step + count) % count
	match := m.find.matches[m.find.at]
	m.feed.selection = &match
	height := m.screen().feedRows
	m.scrollTo(match.anchor.line-height/2, height)
}

// findMatches looks for text in the rendered chat, ignoring case. Words that
// were wrapped onto the next line still match.
func (m Model) findMatches(text string) []textSelection {
	want := strings.Map(unicode.ToLower, strings.TrimSpace(text))
	if want == "" {
		return nil
	}
	var matches []textSelection
	// add records a match given in bytes of the lower-case lines.
	add := func(line, from, endLine, to int) {
		matches = append(matches, textSelection{
			anchor: feedPoint{line, m.cellAt(line, from)}, head: feedPoint{endLine, m.cellAt(endLine, to)},
		})
	}
	previous, entry := "", -1
	for i := range m.feed.len() {
		line := m.feed.line(i)
		lower := strings.Map(unicode.ToLower, ansi.Strip(line.text))
		if line.entry == entry {
			body := strings.TrimLeft(lower, " ")
			for at := range want {
				if want[at] == ' ' && strings.HasSuffix(previous, want[:at]) && strings.HasPrefix(body, want[at+1:]) {
					add(i-1, len(previous)-at, i, len(lower)-len(body)+len(want)-at-1)
				}
			}
		}
		for from := 0; ; {
			at := strings.Index(lower[from:], want)
			if at < 0 {
				break
			}
			add(i, from+at, i, from+at+len(want))
			from += at + len(want)
		}
		previous, entry = strings.TrimRight(lower, " "), line.entry
	}
	return matches
}

// cellAt is the screen column of a byte of the lower-case form of a line,
// which has the same characters but not always the same bytes.
func (m Model) cellAt(line, offset int) int {
	plain := ansi.Strip(m.feed.line(line).text)
	lower := strings.Map(unicode.ToLower, plain)
	return ansi.StringWidth(string([]rune(plain)[:utf8.RuneCountInString(lower[:offset])]))
}

func (m Model) findView() string {
	count := ""
	switch {
	case strings.TrimSpace(m.find.input.Value()) == "":
	case len(m.find.matches) == 0:
		count = m.styles.Warning.Render("not found")
	default:
		count = m.styles.Muted.Render(fmt.Sprintf("%d of %d", m.find.at+1, len(m.find.matches)))
	}
	style := m.styles.Composer.BorderForeground(m.styles.Accent.GetForeground())
	width := m.textWidth() - style.GetHorizontalFrameSize()
	m.find.input.SetWidth(max(1, width-components.Width(count)-9))
	return style.Width(m.textWidth()).Render(components.SplitLine(m.find.input.View(), count, width)) + "\n" +
		m.styles.Muted.Render(components.Truncate("enter or ↑ older · ↓ newer · esc close", m.textWidth()))
}
