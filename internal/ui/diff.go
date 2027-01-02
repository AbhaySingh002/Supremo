package ui

import (
	"fmt"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

// diffLine is one line of a unified diff. sign is '+', '-', ' ', or 0 for the
// gap between two changes.
type diffLine struct {
	sign   byte
	number int // in the new file, or in the old one for a removed line
	text   string
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// parseDiff reads the unified diff inside a tool's details.
func parseDiff(details string) []diffLine {
	var lines []diffLine
	before, after, inHunk := 0, 0, false
	for _, line := range strings.Split(details, "\n") {
		if header := hunkHeader.FindStringSubmatch(line); header != nil {
			if inHunk {
				lines = append(lines, diffLine{})
			}
			fmt.Sscan(header[1], &before)
			fmt.Sscan(header[2], &after)
			inHunk = true
			continue
		}
		if !inHunk || line == "" {
			continue
		}
		text := strings.ReplaceAll(line[1:], "\t", "    ")
		switch line[0] {
		case '-':
			lines = append(lines, diffLine{'-', before, text})
			before++
		case '+':
			lines = append(lines, diffLine{'+', after, text})
			after++
		case ' ':
			lines = append(lines, diffLine{' ', after, text})
			before, after = before+1, after+1
		}
	}
	return lines
}

func countDiff(details string) (added, removed int) {
	for _, line := range parseDiff(details) {
		switch line.sign {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return added, removed
}

// renderDiff draws a diff of one file with line numbers, the code's own
// colours, a tinted band per changed line, and a stronger tint on the words
// that changed. limit 0 shows every line.
func (m Model) renderDiff(details, filename string, width, limit int) string {
	lines := parseDiff(details)
	if len(lines) == 0 {
		return ""
	}
	digits := 1
	for _, line := range lines {
		digits = max(digits, len(fmt.Sprint(line.number)))
	}
	room := max(8, width-digits-3)
	var code [][]rendering.Span
	if !m.styles.Ascii {
		code = highlightDiff(lines, filename)
	}
	var rows []string
	for i, line := range lines {
		band, strong, margin := m.styles.Text, m.styles.Text, m.styles.Faint
		switch line.sign {
		case 0:
			rows = append(rows, m.styles.Faint.Render(strings.Repeat(" ", digits-1)+m.styles.Glyph("⋮", ":")))
			continue
		case '+':
			band, strong = m.styles.AddedLine, m.styles.AddedWord
			margin = band.Foreground(m.styles.QuietAdded.GetForeground())
		case '-':
			band, strong = m.styles.RemovedLine, m.styles.RemovedWord
			margin = band.Foreground(m.styles.QuietRemoved.GetForeground())
		}
		spans := []rendering.Span{{Text: line.text}}
		if code != nil && code[i] != nil {
			spans = code[i]
		}
		from, to := changedWords(lines, i)
		text := paintLine(spans, from, to, band, strong)
		if components.Width(line.text) > room {
			text = lipgloss.Wrap(text, room, "")
		}
		gutter := fmt.Sprintf("%*d %c ", digits, line.number, line.sign)
		for _, part := range strings.Split(text, "\n") {
			if line.sign != ' ' {
				part += band.Render(strings.Repeat(" ", max(0, room-components.Width(part))))
			}
			rows = append(rows, margin.Render(gutter)+part)
			gutter = strings.Repeat(" ", len(gutter))
		}
	}
	if hidden := len(rows) - limit; limit > 0 && hidden > 0 {
		rows = append(rows[:limit], m.styles.Faint.Render(fmt.Sprintf("%s %s · click or ctrl+o", m.styles.Glyph("…", "..."), countOf(hidden, "more line"))))
	}
	return strings.Join(rows, "\n")
}

// paintLine draws one line of code on its band. The words from..to that
// changed keep the terminal's own text colour, which reads best on the
// stronger tint.
func paintLine(spans []rendering.Span, from, to int, band, strong lipgloss.Style) string {
	var out strings.Builder
	at := 0
	for _, span := range spans {
		style := band
		if span.Color != nil {
			style = band.Foreground(span.Color)
		}
		end := at + len(span.Text)
		a, b := min(max(from, at), end), min(max(to, at), end)
		for _, piece := range []struct {
			text  string
			style lipgloss.Style
		}{{span.Text[:a-at], style}, {span.Text[a-at : b-at], strong}, {span.Text[b-at:], style}} {
			if piece.text != "" {
				out.WriteString(piece.style.Render(piece.text))
			}
		}
		at = end
	}
	return out.String()
}

// highlightDiff colours the old and the new side of a diff as the code they
// are, so a comment or string that spans lines keeps its colour. Lines it
// cannot colour are nil.
func highlightDiff(lines []diffLine, filename string) [][]rendering.Span {
	code := make([][]rendering.Span, len(lines))
	for _, side := range []byte{'-', '+'} {
		var source []string
		var rows []int
		for i, line := range lines {
			if line.sign == side || line.sign == ' ' || line.sign == 0 {
				source, rows = append(source, line.text), append(rows, i)
			}
		}
		for n, spans := range rendering.HighlightLines(strings.Join(source, "\n"), filename) {
			var text strings.Builder
			for _, span := range spans {
				text.WriteString(span.Text)
			}
			if n < len(rows) && text.String() == source[n] {
				code[rows[n]] = spans
			}
		}
	}
	return code
}

// diffCount draws how many lines a change added and removed.
func (m Model) diffCount(added, removed int) string {
	return m.styles.QuietAdded.Render(fmt.Sprintf("+%d", added)) + " " + m.styles.QuietRemoved.Render(fmt.Sprintf("-%d", removed))
}

// renderWorkspaceDiff draws a git diff file by file.
func (m Model) renderWorkspaceDiff(diff string, width int) string {
	const start = "diff --git "
	if !strings.HasPrefix(diff, start) {
		return diff
	}
	var files []string
	for _, file := range strings.Split("\n"+diff, "\n"+start)[1:] {
		header, _, _ := strings.Cut(file, "\n@@ ")
		lines := strings.Split(strings.TrimSpace(header), "\n")
		_, name, _ := strings.Cut(lines[0], " b/")
		var notes []string
		for _, line := range lines[1:] {
			switch {
			case strings.HasPrefix(line, "+++ b/"):
				name = strings.TrimSpace(line[len("+++ b/"):])
			case strings.HasPrefix(line, "new file"):
				notes = append(notes, "new file")
			case strings.HasPrefix(line, "deleted file"):
				notes = append(notes, "deleted")
			case strings.HasPrefix(line, "rename from "):
				notes = append(notes, "was "+line[len("rename from "):])
			case strings.HasPrefix(line, "Binary files "):
				notes = append(notes, "binary file")
			}
		}
		title := m.styles.Title.Render(firstNonEmpty(strings.Trim(name, `"`), lines[0]))
		if added, removed := countDiff(file); added+removed > 0 {
			title += "  " + m.diffCount(added, removed)
		}
		title += m.styles.Muted.Render(strings.Join(append([]string{""}, notes...), " · "))
		files = append(files, strings.TrimRight(components.Truncate(title, width)+"\n"+m.renderDiff(file, name, width, 0), "\n"))
	}
	return strings.Join(files, "\n\n")
}

// changedWords returns the part of line i that differs from the line it
// replaces or is replaced by, or an empty range when they have little in common.
func changedWords(lines []diffLine, i int) (from, to int) {
	sign := lines[i].sign
	if sign != '+' && sign != '-' {
		return 0, 0
	}
	// A change is a run of removed lines followed by as many added ones.
	start := i
	for start > 0 && (lines[start-1].sign == '-' || lines[start-1].sign == '+' && sign == '+') {
		start--
	}
	removed := 0
	for start+removed < len(lines) && lines[start+removed].sign == '-' {
		removed++
	}
	added := 0
	for start+removed+added < len(lines) && lines[start+removed+added].sign == '+' {
		added++
	}
	if removed == 0 || removed != added {
		return 0, 0
	}
	other := i + removed
	if sign == '+' {
		other = i - removed
	}
	a, b := []rune(lines[i].text), []rune(lines[other].text)
	shorter, prefix, suffix := min(len(a), len(b)), 0, 0
	for prefix < shorter && a[prefix] == b[prefix] {
		prefix++
	}
	for suffix < shorter-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	if (prefix+suffix)*2 < shorter {
		return 0, 0
	}
	return len(string(a[:prefix])), len(string(a[:len(a)-suffix]))
}
