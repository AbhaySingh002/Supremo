package ui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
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

// renderDiff draws a diff with line numbers, a tinted band per changed line,
// and a stronger tint on the words that changed. limit 0 shows every line.
func (m Model) renderDiff(details string, width, limit int) string {
	lines := parseDiff(details)
	if len(lines) == 0 {
		return ""
	}
	digits := 1
	for _, line := range lines {
		digits = max(digits, len(fmt.Sprint(line.number)))
	}
	room := max(8, width-digits-3)
	var rows []string
	for i, line := range lines {
		style, strong := m.styles.Faint, m.styles.Faint
		switch line.sign {
		case 0:
			rows = append(rows, m.styles.Faint.Render(strings.Repeat(" ", digits-1)+m.styles.Glyph("⋮", ":")))
			continue
		case '+':
			style, strong = m.styles.AddedLine, m.styles.AddedWord
		case '-':
			style, strong = m.styles.RemovedLine, m.styles.RemovedWord
		}
		gutter := fmt.Sprintf("%*d %c ", digits, line.number, line.sign)
		// shortcut: a line that wraps gets no word marks; add them if long lines are common.
		if from, to := changedWords(lines, i); to > from && components.Width(line.text) <= room {
			rows = append(rows, style.Render(gutter+line.text[:from])+strong.Render(line.text[from:to])+
				style.Render(line.text[to:]+strings.Repeat(" ", room-components.Width(line.text))))
			continue
		}
		for _, part := range strings.Split(components.Wrap(line.text, room), "\n") {
			if line.sign != ' ' {
				part += strings.Repeat(" ", max(0, room-components.Width(part)))
			}
			rows = append(rows, style.Render(gutter+part))
			gutter = strings.Repeat(" ", len(gutter))
		}
	}
	if hidden := len(rows) - limit; limit > 0 && hidden > 0 {
		rows = append(rows[:limit], m.styles.Faint.Render(fmt.Sprintf("%s %s · click or ctrl+o", m.styles.Glyph("…", "..."), countOf(hidden, "more line"))))
	}
	return strings.Join(rows, "\n")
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
