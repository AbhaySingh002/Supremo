// Package selectors contains reusable Bubble Tea selection and menu models.
package selectors

import (
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// Command is one command suggestion shown by CommandMenu.
type Command struct {
	Name        string
	Description string
}

type commandItem struct{ command Command }

func (i commandItem) Title() string       { return i.command.Name }
func (i commandItem) Description() string { return i.command.Description }
func (i commandItem) FilterValue() string { return i.command.Name + " " + i.command.Description }

// CommandMenu is a compact, externally controlled command suggestion list.
// It deliberately leaves text entry to its parent, whose composer drives it
// through SetQuery.
type CommandMenu struct {
	list     list.Model
	commands []Command
}

// NewCommandMenu creates a reusable command autocomplete component.
func NewCommandMenu(commands []Command) CommandMenu {
	titleWidth := 0
	for _, command := range commands {
		titleWidth = max(titleWidth, lipgloss.Width(command.Name)+3)
	}
	menu := CommandMenu{list: components.NewMenu(nil, titleWidth, 64, 8), commands: append([]Command(nil), commands...)}
	menu.list.SetFilteringEnabled(false)
	menu.SetQuery("")
	return menu
}

// Update moves the highlight.
func (m CommandMenu) Update(msg tea.Msg) (CommandMenu, tea.Cmd) {
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// SetQuery filters the suggestions and highlights the best match. Commands
// whose name starts with the query come before description matches.
func (m *CommandMenu) SetQuery(query string) tea.Cmd {
	query = strings.TrimSpace(strings.ToLower(query))
	var byName, byText []list.Item
	for _, command := range m.commands {
		item := commandItem{command: command}
		if strings.HasPrefix(strings.ToLower(command.Name), query) {
			byName = append(byName, item)
		} else if strings.Contains(strings.ToLower(item.FilterValue()), query) {
			byText = append(byText, item)
		}
	}
	cmd := m.list.SetItems(append(byName, byText...))
	m.list.Select(0)
	return cmd
}

// SetSize adjusts the list to fit the space allocated by its parent.
func (m *CommandMenu) SetSize(width, height int) {
	m.list.SetSize(max(1, width), max(1, height))
}

// Items exposes the current suggestions for callers that need to inspect them.
func (m CommandMenu) Items() []list.Item { return m.list.Items() }

// Selected returns the highlighted command, if there is one.
func (m CommandMenu) Selected() (Command, bool) {
	item, ok := m.list.SelectedItem().(commandItem)
	return item.command, ok
}

// View renders the visible suggestions.
func (m CommandMenu) View() string { return m.list.View() }
