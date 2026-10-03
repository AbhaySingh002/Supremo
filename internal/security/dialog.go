package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ErrCanceled is returned by PromptWorkspaceTrust when the user aborts via Ctrl+C.
var ErrCanceled = errors.New("workspace trust prompt canceled")

const trustWarningText = "Supremo is opening a workspace you haven't trusted yet. Enabling full access allows the agent to read local configs, execute shell scripts, and load custom AI instructions. Do you trust the authors of the code in this folder?"

type trustChoice struct {
	title    string
	subtitle string
}

var trustChoices = [2]trustChoice{
	{
		title:    "Trust this folder",
		subtitle: "Enables full agent access: commands, edits, and project instructions.",
	},
	{
		title:    "Continue in Restricted Mode (Default)",
		subtitle: "Safe read-only exploration: shell commands, file edits, and custom instructions are disabled.",
	},
}

var (
	dialogBorderColor = lipgloss.Color("#E5C07B") // warm amber/gold
	dialogPathColor   = lipgloss.Color("#61AFEF") // soft cyan
	dialogMutedColor  = lipgloss.Color("#7F848E") // muted gray
	dialogActiveColor = lipgloss.Color("#E5C07B") // gold accent
	dialogBodyColor   = lipgloss.Color("#ABB2BF") // clean light text
	dialogDarkBg      = lipgloss.Color("#1E1E2E") // dark badge text background
	dialogRuleColor   = lipgloss.Color("#3E4451") // subtle divider

	dialogBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(dialogBorderColor).
			Padding(1, 2)

	dialogBadgeStyle = lipgloss.NewStyle().
				Bold(true).
				Background(dialogActiveColor).
				Foreground(dialogDarkBg).
				Padding(0, 1)

	dialogTitleStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(dialogActiveColor)

	dialogLabelStyle = lipgloss.NewStyle().
				Foreground(dialogMutedColor)

	dialogPathStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(dialogPathColor)

	dialogBodyStyle = lipgloss.NewStyle().
			Foreground(dialogBodyColor)

	dialogActiveOptionStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(dialogActiveColor)

	dialogInactiveOptionStyle = lipgloss.NewStyle().
					Foreground(dialogMutedColor)

	dialogRadioActiveStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(dialogActiveColor)

	dialogRadioInactiveStyle = lipgloss.NewStyle().
					Foreground(dialogMutedColor)

	dialogSubtitleStyle = lipgloss.NewStyle().
				Foreground(dialogMutedColor)

	dialogDividerStyle = lipgloss.NewStyle().
				Foreground(dialogRuleColor)

	dialogHintStyle = lipgloss.NewStyle().
			Foreground(dialogMutedColor)
)

// PromptWorkspaceTrust blocks on the terminal until the user decides whether
// to trust workspace. Non-interactive contexts (piped stdin, dumb terminals)
// are silently restricted — the safe default that never blocks scripts.
func PromptWorkspaceTrust(workspace string) (bool, error) {
	if os.Getenv("TERM") == "dumb" || !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return false, nil
	}
	dialog := newTrustDialog(workspace)
	if _, err := tea.NewProgram(dialog).Run(); err != nil {
		return false, err
	}
	if dialog.canceled {
		return false, ErrCanceled
	}
	return dialog.trusted, nil
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func shortenPath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if path == home {
			return "~"
		}
		if strings.HasPrefix(path, home+string(filepath.Separator)) {
			return "~" + path[len(home):]
		}
	}
	return path
}

type trustDialog struct {
	workspace string
	option    int
	trusted   bool
	canceled  bool
	width     int
	height    int
}

func newTrustDialog(workspace string) *trustDialog {
	// Default focus sits on Restricted Mode so Enter alone takes the safe path.
	return &trustDialog{workspace: workspace, option: 1}
}

func (d *trustDialog) Init() tea.Cmd { return nil }

func (d *trustDialog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		d.width = msg.Width
		d.height = msg.Height
		return d, nil
	case tea.InterruptMsg:
		d.canceled = true
		return d, tea.Quit
	case tea.KeyPressMsg:
		switch strings.ToLower(msg.String()) {
		case "up", "k":
			d.option = (d.option - 1 + len(trustChoices)) % len(trustChoices)
		case "down", "j", "tab":
			d.option = (d.option + 1) % len(trustChoices)
		case "1":
			return d.choose(0)
		case "2":
			return d.choose(1)
		case "enter":
			return d.choose(d.option)
		case "esc":
			d.trusted = false
			return d, tea.Quit
		case "ctrl+c":
			d.canceled = true
			return d, tea.Quit
		}
	}
	return d, nil
}

func (d *trustDialog) choose(index int) (tea.Model, tea.Cmd) {
	if index < 0 || index >= len(trustChoices) {
		return d, nil
	}
	d.option = index
	d.trusted = index == 0
	return d, tea.Quit
}

func (d *trustDialog) View() tea.View {
	cardWidth := 74
	if d.width > 0 && d.width < 78 {
		cardWidth = max(44, d.width-4)
	}
	contentWidth := cardWidth - 6 // accounting for border (2) + padding (4)

	var b strings.Builder

	// Header: Badge + Title (no emojis that cause cross-terminal column misalignments)
	header := dialogBadgeStyle.Render("SECURITY") + "  " + dialogTitleStyle.Render("Workspace Trust")
	b.WriteString(header)
	b.WriteString("\n\n")

	// Workspace path with clear metadata label
	pathLabel := dialogLabelStyle.Render("Workspace: ")
	pathVal := dialogPathStyle.Render(shortenPath(d.workspace))
	b.WriteString(pathLabel + pathVal)
	b.WriteString("\n\n")

	// Body warning text
	b.WriteString(dialogBodyStyle.Width(contentWidth).Render(trustWarningText))
	b.WriteString("\n\n")

	// Choices with radio glyphs and subtitles
	for i, choice := range trustChoices {
		var radio string
		var titleStyle lipgloss.Style
		if i == d.option {
			radio = dialogRadioActiveStyle.Render("●")
			titleStyle = dialogActiveOptionStyle
		} else {
			radio = dialogRadioInactiveStyle.Render("○")
			titleStyle = dialogInactiveOptionStyle
		}
		num := fmt.Sprintf("[%d]", i+1)
		b.WriteString(fmt.Sprintf("%s %s  %s\n", radio, num, titleStyle.Render(choice.title)))

		sub := dialogSubtitleStyle.Width(contentWidth - 6).Render(choice.subtitle)
		for _, line := range strings.Split(sub, "\n") {
			b.WriteString("      ")
			b.WriteString(line)
			b.WriteString("\n")
		}
		if i < len(trustChoices)-1 {
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")
	// Subtle divider rule line
	rule := dialogDividerStyle.Render(strings.Repeat("─", contentWidth))
	b.WriteString(rule)
	b.WriteString("\n")

	// Clean single-line keyboard hint
	b.WriteString(dialogHintStyle.Render("1/2 select  ·  ↑/↓ navigate  ·  Enter confirm  ·  Esc cancel"))

	card := dialogBoxStyle.Width(cardWidth).Render(b.String())

	var view tea.View
	if d.width > 0 && d.height > 0 {
		view = tea.NewView(lipgloss.Place(d.width, d.height, lipgloss.Center, lipgloss.Center, card))
	} else {
		view = tea.NewView(card)
	}
	view.AltScreen = true
	return view
}
