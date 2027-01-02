package rendering

import (
	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// Styles holds the semantic, theme-aware Lip Gloss styles used across the
// Supremo terminal UI. The interface is drawn on the user's own terminal
// colours; only sent prompts carry a tint.
type Styles struct {
	Ascii          bool
	Overlay        lipgloss.Style
	Modal          lipgloss.Style
	Title          lipgloss.Style
	Text           lipgloss.Style
	Muted          lipgloss.Style
	Dim            lipgloss.Style
	Faint          lipgloss.Style
	QuietAdded     lipgloss.Style
	QuietRemoved   lipgloss.Style
	QuietAccent    lipgloss.Style
	AddedLine      lipgloss.Style
	RemovedLine    lipgloss.Style
	AddedWord      lipgloss.Style
	RemovedWord    lipgloss.Style
	Shell          lipgloss.Style // the ! of a command the user runs
	Accent         lipgloss.Style
	Assistant      lipgloss.Style
	User           lipgloss.Style
	Info           lipgloss.Style
	Success        lipgloss.Style
	Warning        lipgloss.Style
	Error          lipgloss.Style
	ApprovalDanger lipgloss.Style
	Rule           lipgloss.Style
	Added          lipgloss.Style
	Removed        lipgloss.Style
	Selected       lipgloss.Style
	Composer       lipgloss.Style
	Prompt         lipgloss.Style
	PromptMarker   lipgloss.Style
}

// NewStyles constructs a new Styles struct from the active theme.
func NewStyles() Styles {
	design := theme.Default()
	base := design.Base
	border := lipgloss.RoundedBorder()
	if design.NoColor {
		border = lipgloss.ASCIIBorder()
	}
	card := base.Border(border).Padding(0, 1)
	return Styles{
		Ascii:          design.NoColor,
		Overlay:        card.BorderForeground(design.Accent),
		Modal:          card.BorderForeground(design.Warning),
		Title:          base.Bold(true),
		Text:           base,
		Muted:          base.Foreground(design.Secondary),
		Dim:            base.Foreground(design.Dim),
		Faint:          base.Foreground(design.Faint),
		QuietAdded:     base.Foreground(design.QuietAdded),
		QuietRemoved:   base.Foreground(design.QuietRemoved),
		QuietAccent:    base.Foreground(design.QuietAccent),
		AddedLine:      base.Background(design.AddedLine),
		RemovedLine:    base.Background(design.RemovedLine),
		AddedWord:      base.Background(design.AddedWord),
		RemovedWord:    base.Background(design.RemovedWord),
		Shell:          base.Bold(true).Foreground(design.Shell),
		Accent:         base.Bold(true).Foreground(design.Accent),
		Assistant:      base.Foreground(design.Assistant),
		User:           base.Bold(true).Foreground(design.User),
		Info:           base.Foreground(design.Info),
		Success:        base.Foreground(design.Success),
		Warning:        base.Foreground(design.Warning),
		Error:          base.Bold(true).Foreground(design.Error),
		ApprovalDanger: base.Bold(true).Foreground(design.ApprovalDanger),
		Rule:           base.Foreground(design.Border),
		Added:          base.Foreground(design.Success),
		Removed:        base.Foreground(design.Error),
		Selected:       base.Bold(true).Foreground(design.Accent),
		Composer:       card.BorderForeground(design.Border),
		Prompt:         base.Background(design.Surface),
		PromptMarker:   base.Bold(true).Foreground(design.User).Background(design.Surface),
	}
}

// Glyph returns symbol, or its plain fallback in ASCII mode.
func (s Styles) Glyph(symbol, fallback string) string {
	if s.Ascii {
		return fallback
	}
	return symbol
}
