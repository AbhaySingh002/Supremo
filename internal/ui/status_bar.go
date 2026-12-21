package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone"
)

// workspaceSummary formats git branch and uncommitted change metrics.
func workspaceSummary(branch string, changed int, ready bool, err string) string {
	if ready {
		state := "clean"
		if changed > 0 {
			state = fmt.Sprintf("%d changed", changed)
		}
		if branch == "" {
			return state
		}
		return fmt.Sprintf("%s · %s", branch, state)
	}
	if err != "" {
		return "not a git workspace"
	}
	return "workspace checking"
}

func formatTokens(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 10000 && n%1000 != 0 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%dk", (n+500)/1000)
}

// tokenSummary formats used and available context token counts.
func tokenSummary(inputTokens, outputTokens, contextLimit int) string {
	used := inputTokens + outputTokens
	usedStr := formatTokens(used)
	if contextLimit <= 0 {
		return fmt.Sprintf("%s / ?", usedStr)
	}
	pct := (used*100 + contextLimit/2) / contextLimit
	return fmt.Sprintf("%s / %s (%d%%)", usedStr, formatTokens(contextLimit), pct)
}

// approvalModeDescription returns the user-facing explanation for the current approval mode.
func approvalModeDescription(mode, planStatus string) string {
	plan := ""
	if planStatus != "" {
		plan = "  ·  " + planStatus
	}
	switch strings.ToLower(mode) {
	case "batman":
		return "ASK RISKY · reads run automatically · risky actions ask" + plan
	case "superman":
		return "AUTO-APPROVE · tools run without confirmation" + plan
	default:
		return "ASK CHANGES · reads run internally · changes and commands ask" + plan
	}
}

// HeaderView renders the top status bar adapting gracefully across terminal widths.
func (m Model) HeaderView() string {
	var leftParts []string
	leftParts = append(leftParts, m.styles.Title.Render("SUPREMO"))

	if !m.trusted {
		leftParts = append(leftParts, m.styles.Warning.Render("RESTRICTED"))
	}

	if m.workspace != "" {
		leftParts = append(leftParts, m.styles.Muted.Render(shortenPath(m.workspace)))
	}
	if info := m.workspaceInfo; info.ready || info.err != "" {
		leftParts = append(leftParts, m.styles.Muted.Render(workspaceSummary(info.branch, info.changed, info.ready, info.err)))
	}

	// Model, context usage, and approval mode live below the composer and in
	// the footer; the header carries identity, workspace, and live state.
	var rightParts []string
	if m.active != nil {
		label := m.phaseLabel()
		if label != "" {
			rightParts = append(rightParts, m.styles.Accent.Render(m.spinner.View()+" "+label))
		}
	}

	if badge := m.PhaseBadge(); badge != "" {
		rightParts = append(rightParts, badge)
	}
	if m.width >= 70 && !m.credentialReady {
		rightParts = append(rightParts, m.styles.Error.Render(m.glyph("×", "!")+" key needed"))
	}
	if m.session.DryRun {
		rightParts = append(rightParts, m.styles.Warning.Render("dry-run"))
	}
	if m.debug {
		rightParts = append(rightParts, m.styles.Muted.Render("debug"))
	}

	targetWidth := max(1, m.width-4)
	leftStr := strings.Join(leftParts, "  ")
	rightStr := strings.Join(rightParts, "  ")

	var line string
	if rightStr == "" {
		line = ansi.Truncate(leftStr, targetWidth, "…")
	} else {
		leftWidth := ansi.StringWidth(leftStr)
		rightWidth := ansi.StringWidth(rightStr)
		if leftWidth+rightWidth+1 <= targetWidth {
			gap := strings.Repeat(" ", targetWidth-leftWidth-rightWidth)
			line = leftStr + gap + rightStr
		} else if targetWidth > rightWidth+4 {
			truncatedLeft := ansi.Truncate(leftStr, targetWidth-rightWidth-1, "…")
			gap := strings.Repeat(" ", max(1, targetWidth-ansi.StringWidth(truncatedLeft)-rightWidth))
			line = truncatedLeft + gap + rightStr
		} else {
			line = ansi.Truncate(leftStr+"  "+rightStr, targetWidth, "…")
		}
	}
	return m.styles.Header.Width(max(1, m.width-2)).Render(line)
}

// phaseLabel returns the active run phase text, or reconnection state if retrying.
func (m Model) phaseLabel() string {
	if m.reconnecting {
		if m.retryAttempt > 0 {
			return fmt.Sprintf("Reconnecting… (%d)", m.retryAttempt)
		}
		return "Reconnecting…"
	}
	return phaseLabel(m.phase)
}

func shortenPath(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(p, home) {
		return filepath.Join("~", strings.TrimPrefix(p, home))
	}
	return p
}

// PhaseBadge returns a semantic, styled badge for the current planning/execution phase.
func (m Model) PhaseBadge() string {
	if m.surface == surfacePlanQuestion {
		return m.styles.PlanQuestion.Render("plan: decision")
	}
	if m.planDraft || m.session.PlanModeActive() {
		return m.styles.PlanActive.Render("plan mode")
	}
	if m.surface == surfaceApproval {
		return m.styles.Accent.Render("approval required")
	}
	return ""
}

// FooterView renders the contextual bottom keyboard hint bar.
func (m Model) FooterView() string {
	if m.surface == surfaceProvider || m.surface == surfaceModel {
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.Selector.ShortHelp()))
	}
	if m.surface == surfaceCredential {
		return m.styles.Footer.Render("Enter continue  ·  Esc cancel")
	}
	if m.diffOpen() {
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.Viewer.ShortHelp()))
	}
	if m.surface == surfaceApproval && m.approval != nil {
		if m.approval.IsDeciding() {
			return m.styles.Footer.Render(m.spinner.View() + " submitting approval…")
		}
		return m.styles.Footer.Render("↑↓ select · enter confirm · esc deny")
	}
	if m.surface == surfaceHelp {
		return m.styles.Footer.Render("Esc return to prompt · Ctrl+P plans")
	}
	if m.surface >= surfaceSessions && m.surface <= surfaceKrypton {
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.Overlay.ShortHelp()))
	}
	if m.selection.active() {
		hint := "selecting"
		if !m.selection.dragging {
			hint = "ctrl+c copy"
		}
		if m.selection.copied {
			hint = "copied"
		}
		if m.selection.input {
			hint += "  ·  backspace/delete remove"
		}
		return m.styles.Footer.Render(hint + "  ·  esc clear")
	}
	if m.surface == surfacePlanQuestion && m.planQuestion != nil {
		if m.planQuestion.CustomAnswer() {
			return m.styles.Footer.Render("Enter submit · Esc cancel")
		}
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.PlanQuestion.ShortHelp()))
	}
	if m.transcriptMode {
		return m.footerWithStatus(m.styles.Accent.Render("transcript") + m.styles.Muted.Render("  ·  ctrl+o/esc back · pgup/pgdn scroll"))
	}
	if m.active != nil {
		return m.footerWithStatus(m.help.ShortHelpView(m.keys.Streaming.ShortHelp()))
	}
	if m.planDraft {
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.PlanDraft.ShortHelp()))
	}
	if m.mentionOpen || m.paletteOpen {
		return m.styles.Footer.Render(m.help.ShortHelpView(m.keys.Selector.ShortHelp()))
	}
	if m.transcriptFocused() {
		hints := m.help.ShortHelpView(m.keys.Feed.ShortHelp())
		if m.newOutput > 0 {
			pill := zone.Mark("unread-pill", m.styles.Warning.Render(fmt.Sprintf("%d new", m.newOutput)))
			hints = pill + " · " + hints
		}
		return m.styles.Footer.Render(hints)
	}
	if !m.followTail && m.newOutput > 0 {
		pill := zone.Mark("unread-pill", m.styles.Warning.Render(fmt.Sprintf("%d new updates · click or End to follow", m.newOutput)))
		return m.styles.Footer.Render(pill)
	}

	return m.footerWithStatus(m.help.ShortHelpView(m.keys.Composer.ShortHelp()))
}

// footerWithStatus puts key hints on the left and the session's model and
// context usage on the right. The status shrinks before the hints do: model
// first, then usage, then the hints are truncated.
func (m Model) footerWithStatus(hints string) string {
	available := max(1, m.width-m.styles.Footer.GetHorizontalFrameSize())
	hintsWidth := ansi.StringWidth(hints)
	for _, status := range m.footerStatusCandidates() {
		if gap := available - hintsWidth - ansi.StringWidth(status); gap >= 2 {
			return m.styles.Footer.Render(hints + strings.Repeat(" ", gap) + status)
		}
	}
	return m.styles.Footer.Render(ansi.Truncate(hints, available, m.glyph("…", "...")))
}

func (m Model) footerStatusCandidates() []string {
	usage := m.styles.Muted.Render(tokenSummary(m.inputTokens, m.outputTokens, m.contextLimit))
	if m.width >= 80 {
		percent := 0.0
		if m.contextLimit > 0 {
			used := m.inputTokens + m.outputTokens
			percent = min(1.0, max(0.0, float64(used)/float64(m.contextLimit)))
		}
		usage = m.tokenBar.ViewAs(percent) + " " + usage
	}
	model := m.provider
	if m.modelName != "" {
		model += " · " + m.modelName
	}
	if strings.TrimSpace(model) == "" {
		return []string{usage}
	}
	return []string{m.styles.Muted.Render(model) + "  " + usage, usage}
}

// ApprovalModeView renders the authorization status indicator line.
func (m Model) ApprovalModeView() string {
	if !m.trusted {
		desc := "RESTRICTED · untrusted (type /trust to enable)"
		if plan := m.planModeStatus(); plan != "" {
			desc += "  ·  " + plan
		}
		return m.styles.Warning.Render(desc)
	}
	modeStr := string(m.session.ApprovalMode)
	desc := approvalModeDescription(modeStr, m.planModeStatus())
	switch strings.ToLower(modeStr) {
	case "batman":
		return m.styles.Muted.Render(desc)
	case "superman":
		return m.styles.ApprovalDanger.Render(desc)
	default:
		return m.styles.Success.Render(desc)
	}
}
