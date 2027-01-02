// Package theme contains Supremo's shared terminal color tokens.
package theme

import (
	"image/color"
	"os"
	"sync/atomic"

	"charm.land/lipgloss/v2"
)

// Theme keeps reusable Bubble Tea components visually consistent without
// making them depend on Supremo's root model.
type Theme struct {
	Base           lipgloss.Style
	Background     color.Color // contrast colour for text on an accent fill; never painted on its own
	Surface        color.Color // tint behind the user's own messages
	Primary        color.Color
	Secondary      color.Color
	Dim            color.Color
	Faint          color.Color
	QuietAdded     color.Color
	QuietRemoved   color.Color
	QuietAccent    color.Color
	AddedLine      color.Color // tint behind a changed line of a diff
	RemovedLine    color.Color
	AddedWord      color.Color // stronger tint behind the words that changed
	RemovedWord    color.Color
	Border         color.Color
	Accent         color.Color
	Assistant      color.Color
	User           color.Color
	Plan           color.Color
	Shell          color.Color
	Success        color.Color
	Warning        color.Color
	Error          color.Color
	Info           color.Color
	ApprovalDanger color.Color
	NoColor        bool
}

var lightTerminal atomic.Bool

// SetLight records whether the terminal has a light background and reports
// whether that changed. Styles built afterwards use the matching palette.
func SetLight(light bool) bool { return lightTerminal.Swap(light) != light }

// Light reports whether the light palette is active.
func Light() bool { return lightTerminal.Load() }

// Default is Supremo's "Ink + Signal" palette. Body text uses the terminal's
// own foreground and background, so the interface sits in the user's terminal
// theme; restrained colours keep stable semantic roles.
func Default() Theme {
	base := lipgloss.NewStyle()
	no := lipgloss.NoColor{}
	if os.Getenv("NO_COLOR") != "" {
		return Theme{
			Base: base, Background: no, Surface: no, Primary: no, Secondary: no, Dim: no, Faint: no, QuietAdded: no, QuietRemoved: no, QuietAccent: no, AddedLine: no, RemovedLine: no, AddedWord: no, RemovedWord: no, Border: no, Accent: no,
			Assistant: no, User: no, Plan: no, Shell: no, Success: no, Warning: no, Error: no, Info: no,
			ApprovalDanger: no, NoColor: true,
		}
	}
	pick := lipgloss.LightDark(!lightTerminal.Load())
	tone := func(light, dark string) color.Color { return pick(lipgloss.Color(light), lipgloss.Color(dark)) }
	accent, failure := tone("#8A6100", "#E8B84A"), tone("#B93445", "#E27682")
	return Theme{
		Base:           base,
		Background:     tone("#FFFFFF", "#090B0F"),
		Surface:        tone("#EDEFF3", "#2B303A"),
		Primary:        no,
		Secondary:      tone("#5B6270", "#A7ADB8"),
		Dim:            tone("#747B87", "#858C98"),
		Faint:          tone("#8A919D", "#6A717D"),
		QuietAdded:     tone("#3C8259", "#6DB188"),
		QuietRemoved:   tone("#B5505E", "#CC7580"),
		QuietAccent:    tone("#8F6D1F", "#BE9A52"),
		AddedLine:      tone("#E4F3E8", "#17301F"),
		RemovedLine:    tone("#FAE6E8", "#391D22"),
		AddedWord:      tone("#B9E2C6", "#285C3D"),
		RemovedWord:    tone("#F3C1C7", "#6E333D"),
		Border:         tone("#B4BAC4", "#5A6475"),
		Accent:         accent,
		Assistant:      accent,
		User:           tone("#1F6FB8", "#70ADEC"),
		Plan:           tone("#6D5BC0", "#A99BE0"),
		Shell:          tone("#B3206E", "#FF6FB5"),
		Success:        tone("#2E7D4F", "#70C991"),
		Warning:        tone("#8A6100", "#D8AD5D"),
		Error:          failure,
		Info:           tone("#1D7A96", "#66B8D4"),
		ApprovalDanger: failure,
	}
}
