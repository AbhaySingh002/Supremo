package components

import (
	"charm.land/bubbles/v2/textinput"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// NewTextInput builds the single-line input every dialog shares.
func NewTextInput(prompt, placeholder string, width int) textinput.Model {
	input := textinput.New()
	input.Prompt, input.Placeholder = prompt, placeholder
	input.SetWidth(width)
	StyleTextInput(&input)
	return input
}

// StyleTextInput applies the active theme to an input.
func StyleTextInput(input *textinput.Model) {
	design := theme.Default()
	styles := input.Styles()
	styles.Focused.Prompt = design.Base.Foreground(design.Accent).Bold(true)
	styles.Blurred.Prompt = design.Base.Foreground(design.Secondary)
	styles.Focused.Text, styles.Blurred.Text = design.Base, design.Base
	styles.Focused.Placeholder = design.Base.Foreground(design.Secondary)
	styles.Blurred.Placeholder = styles.Focused.Placeholder
	styles.Cursor.Blink = true
	styles.Cursor.Color = nil
	if !design.NoColor {
		styles.Cursor.Color = design.Accent
	}
	input.SetStyles(styles)
}
