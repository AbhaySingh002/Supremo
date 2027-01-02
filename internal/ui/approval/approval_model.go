package approval

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

// ApprovalActionMsg communicates the user's decision on a pending tool.
type ApprovalActionMsg struct {
	Action    string // "approve", "session", "deny", "edit"
	Tool      string
	Arguments string
}

// KeyMap defines the keybindings for tool approval actions.
type KeyMap struct {
	Approve key.Binding
	Deny    key.Binding
	Edit    key.Binding
	Session key.Binding
}

// DefaultKeyMap returns the canonical approval key bindings.
var DefaultKeyMap = KeyMap{
	Approve: key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "allow")),
	Deny:    key.NewBinding(key.WithKeys("n", "esc"), key.WithHelp("n/esc", "deny")),
	Edit:    key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit")),
	Session: key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "allow for this session")),
}

const (
	approvalAllow = iota
	approvalSession
	approvalEdit
	approvalDeny
)

// ApprovalModel is a standalone Bubble Tea sub-model managing tool authorization.
type ApprovalModel struct {
	tool      string
	arguments string
	session   string // what allowing it for the session covers
	deciding  bool
	editing   bool
	choice    int
	err       string
	input     textarea.Model
	body      viewport.Model
	styles    rendering.Styles
	keys      KeyMap
}

// NewApprovalModel creates a new Approval sub-model.
func NewApprovalModel(tool, arguments string, st rendering.Styles) *ApprovalModel {
	input := textarea.New()
	input.ShowLineNumbers = false
	input.Prompt = ""
	input.SetWidth(56)
	input.SetHeight(4)
	input.SetValue(arguments)
	styles := input.Styles()
	styles.Cursor.Blink = true
	input.SetStyles(styles)
	body := viewport.New(viewport.WithWidth(56), viewport.WithHeight(8))
	body.FillHeight = false
	return &ApprovalModel{
		tool:      tool,
		arguments: arguments,
		input:     input,
		body:      body,
		styles:    st,
		keys:      DefaultKeyMap,
		choice:    approvalAllow,
		session:   "Allow for this session",
	}
}

// SetSessionLabel says what allowing the action for the session covers.
func (m *ApprovalModel) SetSessionLabel(label string) {
	if label != "" {
		m.session = label
	}
}

// IsDeciding returns whether approval submission is in flight.
func (m *ApprovalModel) IsDeciding() bool { return m.deciding }

// SetDeciding sets the in-flight state.
func (m *ApprovalModel) SetDeciding(deciding bool) { m.deciding = deciding }

// IsEditing returns whether argument JSON editing is active.
func (m *ApprovalModel) IsEditing() bool { return m.editing }

// SetError sets the validation error message.
func (m *ApprovalModel) SetError(err string) { m.err = err }

// Select sets the highlighted decision for keyboard activation.
func (m *ApprovalModel) Select(choice int) {
	m.choice = min(approvalDeny, max(approvalAllow, choice))
}

// Update handles keyboard navigation and editing for the approval dialog.
func (m *ApprovalModel) Update(msg tea.Msg) (*ApprovalModel, tea.Cmd) {
	if m.deciding {
		return m, nil
	}

	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}

	if m.editing {
		switch keyMsg.String() {
		case "esc":
			m.editing = false
			m.err = ""
			m.input.SetValue(m.arguments)
			m.input.Blur()
			return m, nil
		case "enter":
			edited := strings.TrimSpace(m.input.Value())
			if edited == "" {
				m.err = "Arguments cannot be empty."
				return m, nil
			}
			m.arguments = edited
			m.editing = false
			m.err = ""
			m.input.Blur()
			return m, func() tea.Msg {
				return ApprovalActionMsg{Action: "edit", Tool: m.tool, Arguments: edited}
			}
		default:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
	}

	switch keyMsg.String() {
	case "up", "k":
		m.Select(m.choice - 1)
		return m, nil
	case "down", "j":
		m.Select(m.choice + 1)
		return m, nil
	case "1", "2", "3", "4":
		m.Select(int(keyMsg.String()[0] - '1'))
		return m, nil
	case "enter":
		return m, m.choiceAction()
	case "home":
		m.body.GotoTop()
		return m, nil
	case "end":
		m.body.GotoBottom()
		return m, nil
	}
	switch {
	case key.Matches(keyMsg, m.keys.Approve):
		m.Select(approvalAllow)
		return m, m.choiceAction()
	case key.Matches(keyMsg, m.keys.Deny):
		m.Select(approvalDeny)
		return m, m.choiceAction()
	case key.Matches(keyMsg, m.keys.Edit):
		m.editing = true
		m.err = ""
		m.input.SetValue(m.arguments)
		return m, m.input.Focus()
	case key.Matches(keyMsg, m.keys.Session):
		m.Select(approvalSession)
		return m, m.choiceAction()
	}
	var cmd tea.Cmd
	m.body, cmd = m.body.Update(msg)
	return m, cmd
}

// Scroll moves the argument preview.
func (m *ApprovalModel) Scroll(lines int) { m.body.SetYOffset(m.body.YOffset() + lines) }

func (m *ApprovalModel) choiceAction() tea.Cmd {
	action := "deny"
	switch m.choice {
	case approvalAllow:
		action = "approve"
	case approvalSession:
		action = "session"
	case approvalEdit:
		action = "edit"
		m.editing = true
		m.err = ""
		m.input.SetValue(m.arguments)
		return m.input.Focus()
	}
	return func() tea.Msg {
		return ApprovalActionMsg{Action: action, Tool: m.tool, Arguments: m.arguments}
	}
}

// View renders the approval card in the composer's place. The card spans
// the available width; maxHeight caps its height so the transcript above
// stays visible, with long argument bodies scrolling inside the budget.
func (m *ApprovalModel) View(width, maxHeight int) string {
	cardWidth := max(20, width)
	innerWidth := max(16, cardWidth-m.styles.Modal.GetHorizontalFrameSize())

	promptText := FormatPrompt(m.tool, m.arguments)
	actionHeader := m.styles.Text.Bold(true).Render(promptText)

	choices := m.choiceView(innerWidth)
	footer := m.styles.Muted.Render("↑↓ select · 1-4 quick pick · enter confirm · esc deny")
	if m.deciding {
		footer = m.styles.Accent.Render("Submitting decision...")
	}

	fixed := 4 + lipgloss.Height(actionHeader) + lipgloss.Height(choices) + lipgloss.Height(footer)
	// Blank lines around the choices give way first in a short window.
	roomy := maxHeight-fixed >= 4
	if roomy {
		fixed += 2
	}
	availableBody := max(1, maxHeight-fixed)

	var argBody string
	if m.editing {
		m.input.SetWidth(innerWidth)
		m.input.SetHeight(max(2, min(6, availableBody-1)))
		argBody = m.styles.Muted.Render("Edit JSON arguments (Enter to confirm, Esc to cancel):") + "\n" + m.input.View()
	} else {
		content := FormatArguments(m.tool, m.arguments)
		if content == "" {
			content = m.tool
		}
		var styledLines []string
		for _, l := range strings.Split(content, "\n") {
			for _, row := range strings.Split(ansi.Hardwrap(l, innerWidth, true), "\n") {
				if strings.HasPrefix(row, "$ ") {
					styledLines = append(styledLines, m.styles.Accent.Render(row))
				} else {
					styledLines = append(styledLines, m.styles.Muted.Render(row))
				}
			}
		}
		m.body.SetWidth(innerWidth)
		m.body.SetHeight(min(availableBody, max(1, len(styledLines))))
		m.body.SetContentLines(styledLines)
		argBody = m.body.View()
	}

	bodyLines := []string{actionHeader, argBody}
	if roomy {
		bodyLines = append(bodyLines, "", choices, "", footer)
	} else {
		bodyLines = append(bodyLines, choices, footer)
	}
	if m.err != "" {
		bodyLines = append(bodyLines, m.styles.Error.Render("× "+m.err))
	}

	return components.Card(m.styles.Modal, cardWidth, m.styles.ApprovalDanger.Render("Permission required"), strings.Join(bodyLines, "\n"))
}

func (m *ApprovalModel) choiceView(width int) string {
	labels := []string{
		"Allow once",
		m.session,
		"Edit command",
		"Deny",
	}
	if !strings.Contains(m.tool, "command") && !strings.Contains(m.tool, "shell") {
		labels[2] = "Edit arguments"
	}
	lines := make([]string, 0, len(labels))
	for index, label := range labels {
		lines = append(lines, components.MenuRow(fmt.Sprintf("%d. %s", index+1, label), "", false, index == m.choice, width))
	}
	return strings.Join(lines, "\n")
}

// FormatArguments presents the exact approval scope without exposing the
// transport JSON as a generic field table.
func FormatArguments(tool, arguments string) string {
	start := strings.Index(arguments, "{")
	if start < 0 {
		return strings.TrimSpace(arguments)
	}
	var values map[string]any
	if json.Unmarshal([]byte(arguments[start:]), &values) != nil {
		return strings.TrimSpace(arguments)
	}
	if tool == "execute_command" || tool == "local_shell" {
		command, _ := values["command"].(string)
		if rawArgs, ok := values["args"].([]any); ok {
			args := make([]string, 0, len(rawArgs))
			for _, value := range rawArgs {
				if text, ok := value.(string); ok {
					args = append(args, text)
				}
			}
			command = hostexec.QuoteArgs(command, args)
		}
		if command != "" {
			lines := []string{"Shell", "$ " + command}
			if directory, _ := values["directory"].(string); directory != "" {
				lines = append(lines, "in  "+directory)
			}
			return strings.Join(lines, "\n")
		}
	}
	order := []string{"path", "directory", "old_path", "new_path", "pattern", "query", "symbol", "url", "action", "name", "value", "site", "label", "scope"}
	seen := make(map[string]bool, len(order))
	lines := make([]string, 0, len(values))
	appendValue := func(key string, value any) {
		seen[key] = true
		label := strings.ReplaceAll(key, "_", " ")
		switch value := value.(type) {
		case string:
			if key == "content" || key == "replacement" || key == "prompt" || key == "message" {
				lines = append(lines, fmt.Sprintf("%s  %d characters", label, len(value)))
			} else if strings.TrimSpace(value) != "" {
				lines = append(lines, label+"  "+value)
			}
		case bool, float64:
			lines = append(lines, fmt.Sprintf("%s  %v", label, value))
		case []any:
			lines = append(lines, fmt.Sprintf("%s  %d items", label, len(value)))
		}
	}
	for _, key := range order {
		if value, ok := values[key]; ok {
			appendValue(key, value)
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		if !seen[key] && key != "api_key" && key != "key" && key != "environment" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		appendValue(key, values[key])
	}
	if len(lines) == 0 {
		return strings.ReplaceAll(tool, "_", " ")
	}
	return strings.Join(lines, "\n")
}

// FormatPrompt returns a friendly explanation of the tool being executed.
func FormatPrompt(tool, arguments string) string {
	switch tool {
	case "write_file", "replace_in_file":
		return "Write / modify file on disk?"
	case "delete_file":
		return "Delete file from disk?"
	case "rename_file":
		return "Rename file on disk?"
	case "execute_command":
		return "Run shell command?"
	case "browser_act":
		return "Do this on the web page?"
	case "web_fetch":
		return "Open this website?"
	case "read_file":
		return "Read this file? It may hold passwords or keys."
	default:
		return "Execute tool: " + tool + "?"
	}
}
