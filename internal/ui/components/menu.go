package components

import (
	"fmt"
	"io"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// MenuRow renders one selectable line: marker, label, and a right-hand note.
// Every picker and autocomplete menu draws its rows with it.
func MenuRow(label, note string, active, selected bool, width int) string {
	design := theme.Default()
	cursor, bullet := "  ", ""
	if selected {
		cursor = "❯ "
	}
	if active {
		bullet = "● "
	}
	if design.NoColor {
		cursor = map[bool]string{true: "> ", false: "  "}[selected]
		bullet = map[bool]string{true: "* ", false: ""}[active]
	}
	style, noteStyle := design.Base, design.Base.Foreground(design.Secondary)
	if selected {
		style = design.Base.Foreground(design.Accent).Bold(true)
	}
	return SplitLine(style.Render(cursor+bullet+label), noteStyle.Render(note), width)
}

// MenuItem is a list item that MenuRow can draw.
type MenuItem interface {
	list.Item
	Title() string
	Description() string
}

// menuDelegate draws one-line items. The description follows the title in a
// fixed column so commands line up.
type menuDelegate struct{ titleWidth int }

func (menuDelegate) Height() int                         { return 1 }
func (menuDelegate) Spacing() int                        { return 0 }
func (menuDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d menuDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	entry, ok := item.(MenuItem)
	if !ok {
		return
	}
	title := entry.Title()
	if description := entry.Description(); description != "" && d.titleWidth > 0 {
		title = lipgloss.NewStyle().Width(d.titleWidth).Render(Truncate(title, d.titleWidth-1)) + description
	}
	fmt.Fprint(w, MenuRow(title, "", false, index == m.Index(), m.Width())) //nolint:errcheck
}

// NewMenu builds the shared autocomplete list. The caller owns text entry;
// titleWidth reserves a column for titles when items carry descriptions.
func NewMenu(items []list.Item, titleWidth, width, height int) list.Model {
	menu := list.New(items, menuDelegate{titleWidth: titleWidth}, width, height)
	menu.SetShowTitle(false)
	menu.SetShowFilter(false)
	menu.SetShowStatusBar(false)
	menu.SetShowPagination(false)
	menu.SetShowHelp(false)
	menu.KeyMap.Quit.SetEnabled(false)
	menu.KeyMap.ForceQuit.SetEnabled(false)
	menu.KeyMap.CursorUp.SetKeys("up")
	menu.KeyMap.CursorDown.SetKeys("down")
	design := theme.Default()
	menu.Styles.NoItems = design.Base.Foreground(design.Secondary)
	return menu
}
