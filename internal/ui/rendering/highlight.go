package rendering

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"
	chromastyles "github.com/alecthomas/chroma/v3/styles"

	"github.com/AbhaySingh002/supremo/internal/ui/theme"
)

// codeTheme names the syntax colours. Both stay readable on the terminal's
// background and on the tints behind changed lines.
func codeTheme() string {
	if theme.Light() {
		return "github"
	}
	return "github-dark"
}

// Span is a piece of code in one colour. Without a colour it is drawn in the
// terminal's own.
type Span struct {
	Text  string
	Color color.Color
}

// HighlightLines colours source code line by line. It returns nil when the
// file's language is unknown: a wrong guess is worse than plain text.
func HighlightLines(source, filename string) [][]Span {
	lexer := lexers.Match(filename)
	if lexer == nil {
		return nil
	}
	tokens, err := chroma.Coalesce(lexer).Tokenise(source)
	if err != nil {
		return nil
	}
	style := chromastyles.Get(codeTheme())
	plain := style.Get(chroma.Text).Colour
	var lines [][]Span
	for line := range chroma.SplitTokensIntoLines(tokens) {
		spans := make([]Span, 0, len(line))
		for _, token := range line {
			span := Span{Text: strings.TrimSuffix(token.Value, "\n")}
			if colour := style.Get(token.Type).Colour; colour.IsSet() && colour != plain {
				span.Color = lipgloss.Color(colour.String())
			}
			if span.Text != "" {
				spans = append(spans, span)
			}
		}
		lines = append(lines, spans)
	}
	return lines
}
