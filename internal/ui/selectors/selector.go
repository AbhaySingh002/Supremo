package selectors

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// KeyMap defines the keybindings recognized by Selector.
type KeyMap struct {
	Up       key.Binding
	Down     key.Binding
	Select   key.Binding
	Dismiss  key.Binding
	Home     key.Binding
	End      key.Binding
	PageUp   key.Binding
	PageDown key.Binding
	Edit     key.Binding
	Delete   key.Binding
}

// DefaultKeyMap returns the default keybindings for Selector.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:       key.NewBinding(key.WithKeys("up", "ctrl+p", "ctrl+k"), key.WithHelp("↑", "up")),
		Down:     key.NewBinding(key.WithKeys("down", "ctrl+n", "ctrl+j"), key.WithHelp("↓", "down")),
		Select:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "select")),
		Dismiss:  key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "close")),
		Home:     key.NewBinding(key.WithKeys("home")),
		End:      key.NewBinding(key.WithKeys("end")),
		PageUp:   key.NewBinding(key.WithKeys("pgup")),
		PageDown: key.NewBinding(key.WithKeys("pgdown")),
		Edit:     key.NewBinding(key.WithKeys("e", "ctrl+e"), key.WithHelp("e", "edit")),
		Delete:   key.NewBinding(key.WithKeys("d", "ctrl+d"), key.WithHelp("d", "delete")),
	}
}

// Option is one choice displayed by Selector.
type Option struct {
	ID          string
	GroupID     string // provider that owns a model
	Group       string // section heading; options without one form a flat list
	Name        string
	Description string
	Active      bool
	Editable    bool
	Deletable   bool
}

// SelectedMsg is emitted when an option is confirmed. The parent decides how
// to persist or activate it, based on the surface it opened.
type SelectedMsg struct{ Option Option }

// EditMsg is emitted when the user wants to edit an option.
type EditMsg struct{ ID string }

// DeleteMsg is emitted once the user has confirmed a deletion.
type DeleteMsg struct{ Option Option }

// DismissedMsg is emitted instead of tea.Quit when the menu is dismissed, so
// an embedded selector cannot terminate its parent program.
type DismissedMsg struct{}

// Selector is a reusable single-choice picker with live search, optional
// grouping, and confirmed deletion. Providers, models, and chat sessions all
// use it.
type Selector struct {
	options    []Option
	search     textinput.Model
	cursor     int
	label      string
	width      int
	height     int
	KeyMap     KeyMap
	deleting   *Option
	notice     string
	keepActive bool // the active option may not be deleted
}

// NewProviderSelector creates a searchable provider picker.
func NewProviderSelector(providers []Option) Selector {
	selector := newSelector(providers, "providers")
	selector.keepActive = true
	return selector
}

// NewModelSelector presents models grouped by provider.
func NewModelSelector(models []Option) Selector { return newSelector(models, "models") }

// NewSessionSelector presents saved chats. Names are searched as they are
// typed, so only the ctrl chord deletes.
func NewSessionSelector(sessions []Option) Selector {
	selector := newSelector(sessions, "sessions")
	selector.KeyMap.Edit.SetEnabled(false)
	selector.KeyMap.Delete = key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "delete"))
	return selector
}

func newSelector(options []Option, label string) Selector {
	options = groupOptions(options)
	selector := Selector{
		options: options,
		search:  components.NewTextInput("Search  ", "type to filter "+label, 40),
		label:   label,
		KeyMap:  DefaultKeyMap(),
	}
	selector.search.Focus()
	for index, option := range options {
		if option.Active {
			selector.cursor = index
			break
		}
	}
	selector.SetSize(72, 18)
	return selector
}

// groupOptions keeps groups contiguous in first-seen order with the active
// option's group first, so rendering and navigation share one flat order.
func groupOptions(options []Option) []Option {
	groups := make(map[string][]Option)
	var order []string
	for _, option := range options {
		if option.Name == "" {
			option.Name = option.ID
		}
		if _, seen := groups[option.Group]; !seen {
			order = append(order, option.Group)
		}
		groups[option.Group] = append(groups[option.Group], option)
		if option.Active {
			for i, name := range order {
				if name == option.Group {
					copy(order[1:i+1], order[:i])
					order[0] = name
				}
			}
		}
	}
	out := make([]Option, 0, len(options))
	for _, name := range order {
		out = append(out, groups[name]...)
	}
	return out
}

// Init implements tea.Model.
func (m Selector) Init() tea.Cmd { return textinput.Blink }

func emit(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }

// Update handles search, navigation, and the edit and delete shortcuts.
func (m Selector) Update(msg tea.Msg) (Selector, tea.Cmd) {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.updateSearch(msg)
	}
	if m.deleting != nil {
		switch strings.ToLower(press.String()) {
		case "y", "enter":
			option := *m.deleting
			m.deleting = nil
			return m, emit(DeleteMsg{Option: option})
		case "n", "esc":
			m.deleting = nil
		}
		return m, nil
	}
	m.notice = ""
	visible := m.visible()
	selected, hasSelection := m.Selected()
	// Bare letters are shortcuts only while nothing has been typed.
	shortcut := m.search.Value() == "" || press.Mod.Contains(tea.ModCtrl)
	last := max(0, len(visible)-1)
	switch {
	case hasSelection && selected.Editable && shortcut && key.Matches(press, m.KeyMap.Edit):
		return m, emit(EditMsg{ID: selected.ID})
	case hasSelection && selected.Deletable && shortcut && key.Matches(press, m.KeyMap.Delete):
		if selected.Active && m.keepActive {
			m.notice = "Cannot delete the active provider. Switch first with /provider."
			return m, nil
		}
		m.deleting = &selected
	case key.Matches(press, m.KeyMap.Dismiss):
		if m.search.Value() == "" {
			return m, emit(DismissedMsg{})
		}
		m.search.Reset()
		m.cursor = 0
	case key.Matches(press, m.KeyMap.Select):
		if hasSelection {
			return m, emit(SelectedMsg{Option: selected})
		}
	case key.Matches(press, m.KeyMap.Up):
		m.cursor = max(0, m.cursor-1)
	case key.Matches(press, m.KeyMap.Down):
		m.cursor = min(last, m.cursor+1)
	case key.Matches(press, m.KeyMap.Home):
		m.cursor = 0
	case key.Matches(press, m.KeyMap.End):
		m.cursor = last
	case key.Matches(press, m.KeyMap.PageUp):
		m.cursor = max(0, m.cursor-5)
	case key.Matches(press, m.KeyMap.PageDown):
		m.cursor = min(last, m.cursor+5)
	default:
		return m.updateSearch(msg)
	}
	return m, nil
}

func (m Selector) updateSearch(msg tea.Msg) (Selector, tea.Cmd) {
	before := m.search.Value()
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	if m.search.Value() != before {
		m.cursor = 0
	}
	return m, cmd
}

// SetSize sets the space the picker may use.
func (m *Selector) SetSize(width, height int) {
	m.width, m.height = max(1, width), max(1, height)
	m.search.SetWidth(max(4, m.width-lipgloss.Width(m.search.Prompt)-1))
}

// Selected returns the highlighted option without committing it.
func (m Selector) Selected() (Option, bool) {
	visible := m.visible()
	if m.cursor < 0 || m.cursor >= len(visible) {
		return Option{}, false
	}
	return visible[m.cursor], true
}

func (m Selector) visible() []Option {
	query := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m.search.Value())), "/")
	if query == "" {
		return m.options
	}
	matched := make([]Option, 0, len(m.options))
	for _, option := range m.options {
		for _, field := range []string{option.Name, option.ID, option.Group, option.GroupID, option.Description} {
			if strings.Contains(strings.ToLower(field), query) {
				matched = append(matched, option)
				break
			}
		}
	}
	return matched
}

// View renders the picker as plain lines that fit the size set by SetSize.
func (m Selector) View() string {
	design := theme.Default()
	muted := design.Base.Foreground(design.Secondary)
	visible := m.visible()
	rows, selectedRow, group := make([]string, 0, len(visible)), 0, ""
	for index, option := range visible {
		if option.Group != group {
			if len(rows) > 0 {
				rows = append(rows, "")
			}
			group = option.Group
			rows = append(rows, components.Truncate(design.Base.Foreground(design.Plan).Bold(true).Render(group), m.width))
		}
		if index == m.cursor {
			selectedRow = len(rows)
		}
		rows = append(rows, components.MenuRow(option.Name, option.Description, option.Active, index == m.cursor, m.width))
	}
	if len(rows) == 0 {
		rows = append(rows, muted.Render(components.Truncate("  No "+m.label+" matching \""+m.search.Value()+"\"", m.width)))
	}

	bodyHeight := max(1, m.height-3)
	offset := min(max(0, selectedRow-bodyHeight/2), max(0, len(rows)-bodyHeight))
	shown := rows[offset:min(len(rows), offset+bodyHeight)]
	if m.height < 4 {
		return strings.Join(shown, "\n")
	}
	lines := append([]string{components.Truncate(m.search.View(), m.width), ""}, shown...)
	return strings.Join(append(lines, m.footer(len(rows) > bodyHeight, len(visible))), "\n")
}

func (m Selector) footer(overflow bool, total int) string {
	design := theme.Default()
	if m.deleting != nil {
		text := fmt.Sprintf("Are you sure you want to delete %s? (y/n)", components.Truncate(m.deleting.Name, max(8, m.width-42)))
		return design.Base.Foreground(design.Error).Bold(true).Render(components.Truncate(text, m.width))
	}
	if m.notice != "" {
		return design.Base.Foreground(design.Warning).Render(components.Truncate(m.notice, m.width))
	}
	hints := []string{"↑↓ navigate", "enter select"}
	if overflow {
		hints = append([]string{fmt.Sprintf("%d/%d", m.cursor+1, total)}, hints...)
	}
	if selected, ok := m.Selected(); ok {
		for _, action := range []struct {
			enabled bool
			binding key.Binding
		}{{selected.Editable, m.KeyMap.Edit}, {selected.Deletable, m.KeyMap.Delete}} {
			if action.enabled && action.binding.Enabled() {
				hints = append(hints, action.binding.Help().Key+" "+action.binding.Help().Desc)
			}
		}
	}
	return design.Base.Foreground(design.Secondary).Render(components.Truncate(strings.Join(append(hints, "esc close"), " · "), m.width))
}
