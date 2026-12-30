package ui

import (
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/composer"
)

type mentionCatalogMsg struct{ items []composer.MentionItem }

// updateMentionMenu opens, filters, or closes the @ menu for the token at the
// cursor. The workspace is walked in the background, so typing never waits.
func (m *Model) updateMentionMenu() tea.Cmd {
	token, active := composer.ActiveMention(m.input.Value(), composerCursorOffset(m.input))
	if !active {
		m.closeMentionMenu()
		return nil
	}
	if m.mentionOpen {
		if m.mentionQuery != token.Path {
			m.mentionQuery = token.Path
			m.filterMentions()
		}
		return nil
	}
	m.mentionOpen, m.paletteOpen, m.mentionQuery = true, false, token.Path
	m.filterMentions()
	workspace := m.workspace
	return func() tea.Msg { return mentionCatalogMsg{items: composer.MentionCatalog(workspace)} }
}

func (m *Model) filterMentions() {
	items, filter := composer.MentionSuggestions(m.mentionCatalog, m.mentionQuery)
	m.mentionMenu.ResetFilter()
	m.mentionMenu.SetItems(items)
	m.mentionMenu.Select(0)
	if filter != "" {
		m.mentionMenu.SetFilterText(filter)
	}
}

func (m *Model) closeMentionMenu() {
	if m.mentionOpen {
		m.mentionOpen, m.mentionQuery, m.mentionCatalog = false, "", nil
		m.mentionMenu.ResetFilter()
		m.mentionMenu.SetItems(nil)
	}
}

func (m *Model) updateMentionKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch {
	case keyIs(msg, "up", "down"):
		var cmd tea.Cmd
		m.mentionMenu, cmd = m.mentionMenu.Update(msg)
		return true, cmd
	case keyIs(msg, "tab", "enter"):
		if handled, cmd := m.selectMention(); handled {
			return true, cmd
		}
		m.closeMentionMenu()
		return false, nil
	case keyIs(msg, "esc"):
		m.closeMentionMenu()
		return true, nil
	}
	return false, nil
}

func (m *Model) selectMention() (bool, tea.Cmd) {
	item, ok := m.mentionMenu.SelectedItem().(composer.MentionItem)
	token, active := composer.ActiveMention(m.input.Value(), composerCursorOffset(m.input))
	if !ok || !active {
		return false, nil
	}
	runes := []rune(m.input.Value())
	replacement := []rune(composer.MentionReference(item.Path, item.IsDir))
	if !item.IsDir && (token.End == len(runes) || !unicode.IsSpace(runes[token.End])) {
		replacement = append(replacement, ' ')
	}
	m.input.SetValue(string(runes[:token.Start]) + string(replacement) + string(runes[token.End:]))
	setComposerCursorOffset(&m.input, token.Start+len(replacement))
	m.resizeComposer()
	if !item.IsDir {
		m.closeMentionMenu()
		return true, nil
	}
	return true, m.updateMentionMenu()
}
