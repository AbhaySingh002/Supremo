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

// approvalModeLabel names the active approval mode, and approvalModeDetail
// spells out what it means.
func approvalModeLabel(mode string) string {
	switch mode {
	case "batman":
		return "ASK RISKY"
	case "superman":
		return "AUTO-APPROVE"
	default:
		return "ASK CHANGES"
	}
}

func approvalModeDetail(mode string) string {
	switch mode {
	case "batman":
		return "reads run automatically · risky actions ask first"
	case "superman":
		return "everything runs without asking"
	default:
		return "reads run automatically · changes and commands ask first"
	}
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
	if m.temporary {
		left = append(left, m.styles.Warning.Render("open in another window: chats not saved"))
	}
	if m.planDraft || m.session.PlanModeActive() {
		left = append(left, m.styles.Accent.Render("plan mode"))
	}
	if m.feed.expanded {
		left = append(left, m.styles.Info.Render("full detail: ctrl+o to close"))
	}
	if m.session.DryRun {
		left = append(left, m.styles.Warning.Render("dry run"))
	}
	if !m.credentialReady && m.provider != "" {
		left = append(left, m.styles.Error.Render("key needed: /auth"))
	}
	if layout := m.composerLayout(); len(layout.rows) > layout.visibleRows {
		left = append(left, m.styles.Muted.Render(fmt.Sprintf("line %d of %d", composerCursorRow(layout)+1, len(layout.rows))))
	}
	right := make([]string, 0, 3) // the first to go when space is short
	if m.debug {
		right = append(right, m.session.ID)
	}
	if usage := tokenSummary(m.inputTokens, m.outputTokens, m.contextLimit); usage != "" {
		if m.contextLimit > 0 {
			right = append(right, m.contextMeter()+" "+m.styles.Muted.Render(usage))
		}
		right = append(right, m.styles.Muted.Render(usage))
	}
	joined := strings.Join(left, m.styles.Muted.Render(" · "))
	if len(left) == 1 && m.trusted {
		detail := joined + m.styles.Muted.Render(" · "+approvalModeDetail(m.session.ApprovalMode))
		if len(right) > 0 && components.Width(detail)+components.Width(right[len(right)-1])+2 <= m.textWidth() || len(right) == 0 {
			joined = detail
		}
	}
	for _, status := range right {
		if components.Width(joined)+components.Width(status)+2 <= m.textWidth() {
			return components.SplitLine(joined, status, m.textWidth())
		}
	}
	return components.Truncate(joined, m.textWidth())
}

// contextMeter shows how full the model's context window is.
func (m Model) contextMeter() string {
	const cells = 10
	filled := min(cells, ((m.inputTokens+m.outputTokens)*cells+m.contextLimit/2)/m.contextLimit)
	style := m.styles.Accent
	if filled >= cells*8/10 {
		style = m.styles.Error
	}
	return style.Render(strings.Repeat(m.styles.Glyph("█", "#"), filled)) + m.styles.Dim.Render(strings.Repeat(m.styles.Glyph("░", "-"), cells-filled))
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
		{"shift+tab", "change approval mode"}, {"ctrl+p", "all commands"}, {"ctrl+t", "toggle plan mode"}, {"ctrl+o", "full detail of every step"},
		{"wheel, pgup, pgdn", "scroll the chat"}, {"ctrl+home, ctrl+end", "first or latest message"},
		{"drag", "copy text"}, {"click a step", "show its output"},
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
