package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

// workspaceSummary formats git branch and uncommitted change metrics.
func workspaceSummary(info workspaceState) string {
	if !info.ready {
		return ""
	}
	parts := make([]string, 0, 2)
	if info.branch != "" {
		parts = append(parts, info.branch)
	}
	if info.changed > 0 {
		parts = append(parts, fmt.Sprintf("%d changed", info.changed))
	}
	return strings.Join(parts, " · ")
}

func formatCount(n int) string { return strconv.Itoa(n) }

func formatElapsed(start time.Time) string {
	return max(0, time.Since(start)).Truncate(time.Second).String()
}

func formatTokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 10000 && n%1000 != 0 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%dk", (n+500)/1000)
}

// tokenSummary formats used and available context token counts.
func tokenSummary(inputTokens, outputTokens, contextLimit int) string {
	used := inputTokens + outputTokens
	if contextLimit <= 0 {
		if used == 0 {
			return ""
		}
		return formatTokens(used) + " tokens"
	}
	return fmt.Sprintf("%s / %s (%d%%)", formatTokens(used), formatTokens(contextLimit), (used*100+contextLimit/2)/contextLimit)
}

// approvalModeLabel names the active approval mode for the status line.
func approvalModeLabel(mode string) string {
	switch mode {
	case "batman":
		return "ask before risky actions"
	case "superman":
		return "auto-approve everything"
	default:
		return "ask before changes"
	}
}

// bannerText introduces a chat once, at the top of its scrollback.
func (m Model) bannerText() string {
	name := "Supremo"
	if m.version != "" && m.version != "dev" {
		name += " " + m.version
	}
	lines := []string{m.styles.Title.Render(name) + "  " + m.styles.Muted.Render(m.modelLabel())}
	place := shortenPath(m.workspace)
	if summary := workspaceSummary(m.workspaceInfo); summary != "" {
		place += " · " + summary
	}
	lines = append(lines, m.styles.Muted.Render(place))
	switch {
	case !m.credentialReady:
		lines = append(lines, m.styles.Warning.Render("No API key yet. Run /auth to add one, or /provider to pick a provider."))
	case !m.trusted:
		lines = append(lines, m.styles.Warning.Render("Restricted mode: read-only until you run /trust allow."))
	default:
		lines = append(lines, m.styles.Muted.Render("/ commands · @ files · ! shell · ctrl+o transcript · F1 help"))
	}
	return components.Hang(m.styles.Accent.Render(m.styles.Glyph("✻", "*"))+" ", strings.Join(lines, "\n"))
}

func (m Model) modelLabel() string {
	if m.modelName == "" {
		return m.provider
	}
	return m.provider + " · " + m.modelName
}

// statusLine is the one line under the composer: how tools are approved and
// what needs attention on the left, model and context use on the right.
func (m Model) statusLine() string {
	if m.hint != "" {
		return components.Truncate(m.styles.Warning.Render(m.hint), m.textWidth())
	}
	var left []string
	switch {
	case !m.trusted:
		left = append(left, m.styles.Warning.Render("restricted: /trust allow"))
	case m.session.ApprovalMode == "superman":
		left = append(left, m.styles.ApprovalDanger.Render(approvalModeLabel("superman")))
	default:
		left = append(left, m.styles.Muted.Render(approvalModeLabel(m.session.ApprovalMode)))
	}
	if m.planDraft || m.session.PlanModeActive() {
		left = append(left, m.styles.Accent.Render("plan mode"))
	}
	if m.session.DryRun {
		left = append(left, m.styles.Warning.Render("dry run"))
	}
	if !m.credentialReady && m.provider != "" {
		left = append(left, m.styles.Error.Render("key needed: /auth"))
	}
	if layout := m.composerLayout(); len(layout.rows) > layout.visibleRows {
		left = append(left, m.styles.Muted.Render(fmt.Sprintf("line %d of %d", composerCursorRow(layout)+1, len(layout.rows))))
	} else if len(left) == 1 && m.active == nil {
		left = append(left, m.styles.Dim.Render("shift+tab to change"))
	}
	right := make([]string, 0, 3)
	if m.debug {
		right = append(right, m.session.ID)
	}
	if label := m.modelLabel(); label != "" {
		right = append(right, label)
	}
	if usage := tokenSummary(m.inputTokens, m.outputTokens, m.contextLimit); usage != "" {
		right = append(right, usage)
	}
	joined := strings.Join(left, m.styles.Muted.Render(" · "))
	for ; len(right) > 0; right = right[1:] {
		status := strings.Join(right, " · ")
		if components.Width(joined)+components.Width(status)+2 <= m.textWidth() {
			return components.SplitLine(joined, m.styles.Muted.Render(status), m.textWidth())
		}
	}
	return components.Truncate(joined, m.textWidth())
}

// renderTodos draws the agent's checklist.
func (m Model) renderTodos(items []api.TodoItem) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		symbol, style := m.styles.Glyph("☐", "[ ]"), m.styles.Muted
		switch item.Status {
		case "completed":
			symbol, style = m.styles.Glyph("☒", "[x]"), m.styles.Dim
		case "in_progress":
			symbol, style = m.styles.Glyph("☐", "[>]"), m.styles.Title
		}
		lines = append(lines, style.Render(symbol+" "+strings.TrimSpace(item.Content)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) helpText() string {
	rows := [][2]string{
		{"enter", "send"}, {"ctrl+j, shift+enter", "new line"}, {"esc", "stop the run, close a dialog"},
		{"shift+tab", "change approval mode"}, {"ctrl+p", "toggle plan mode"}, {"ctrl+o", "full transcript"},
		{"↑ ↓", "previous prompts"}, {"ctrl+r", "search previous prompts"}, {"ctrl+l", "redraw the screen"},
		{"ctrl+c twice", "exit"}, {"/resume", "switch chats"}, {"/diff", "workspace changes"},
	}
	lines := make([]string, 0, len(rows)+1)
	for _, row := range rows {
		lines = append(lines, m.styles.Title.Width(22).Render(row[0])+m.styles.Muted.Render(row[1]))
	}
	return strings.Join(append(lines, m.styles.Muted.Render("esc close")), "\n")
}

// prettyPath renders a path relative to the workspace when it is inside the
// workspace, collapsing the home directory to ~ otherwise.
func prettyPath(p, workspace string) string {
	p = filepath.Clean(strings.TrimSpace(p))
	if filepath.IsAbs(p) && workspace != "" {
		if relative, err := filepath.Rel(workspace, p); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(relative)
		}
	}
	return filepath.ToSlash(shortenPath(p))
}

func shortenPath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rest, ok := strings.CutPrefix(p, home); ok && (rest == "" || rest[0] == filepath.Separator) {
		return "~" + rest
	}
	return p
}
