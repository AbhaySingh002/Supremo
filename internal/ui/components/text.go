package components

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Truncate shortens one line to width cells. A non-positive width leaves the
// value untouched.
func Truncate(value string, width int) string {
	if width <= 0 {
		return value
	}
	return ansi.TruncateWc(value, width, "…")
}

// Hang prefixes the first line of body with first and aligns the remaining
// lines under it: the one shape used for prompts, answers, and tool output.
func Hang(first, body string) string {
	indent := strings.Repeat(" ", ansi.StringWidth(first))
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		switch {
		case i == 0:
			lines[i] = first + line
		case line != "":
			lines[i] = indent + line
		}
	}
	return strings.Join(lines, "\n")
}

// SplitLine places left and right at the two ends of a width-cell line. The
// left side is truncated first; right is dropped when it cannot fit at all.
func SplitLine(left, right string, width int) string {
	width = max(1, width)
	rightWidth := ansi.StringWidth(right)
	if right == "" || rightWidth+4 > width {
		return Truncate(left, width)
	}
	left = Truncate(left, width-rightWidth-2)
	return left + strings.Repeat(" ", width-ansi.StringWidth(left)-rightWidth) + right
}

// Wrap fits text to width: words wrap where possible, and anything longer
// than a line (code, URLs) is broken so it can never overflow the terminal.
func Wrap(text string, width int) string {
	return ansi.Wrap(strings.ReplaceAll(text, "\t", "    "), max(1, width), "")
}

// TrimLines removes the padding styled renderers leave at line ends, so text
// copied out of the terminal has no trailing spaces, plus outer blank lines.
func TrimLines(text string) string {
	lines := strings.Split(text, "\n")
	first, last := -1, -1
	for i, line := range lines {
		plain := ansi.Strip(line)
		trimmed := strings.TrimRight(plain, " ")
		if trimmed == "" {
			lines[i] = ""
			continue
		}
		if len(trimmed) != len(plain) {
			lines[i] = ansi.Truncate(line, ansi.StringWidth(trimmed), "")
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		return ""
	}
	return strings.Join(lines[first:last+1], "\n")
}

// Width is the number of terminal cells one line occupies.
func Width(value string) int { return ansi.StringWidth(value) }

// Join joins the parts that hold text.
func Join(separator string, parts ...string) string {
	var filled []string
	for _, part := range parts {
		if ansi.Strip(part) != "" {
			filled = append(filled, part)
		}
	}
	return strings.Join(filled, separator)
}
