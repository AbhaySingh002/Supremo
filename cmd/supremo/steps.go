package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
)

// stepPrinter reports a command's steps in the look of the install scripts.
// Without a terminal it prints the same lines, plain and without the bar.
type stepPrinter struct {
	out    io.Writer
	live   bool
	styles rendering.Styles
}

func newStepPrinter(out io.Writer, live bool) stepPrinter {
	return stepPrinter{out: out, live: live, styles: rendering.NewStyles()}
}

func (p stepPrinter) print(line string) {
	p.clear()
	if !p.live {
		line = ansi.Strip(line)
	}
	fmt.Fprintln(p.out, strings.TrimRight("  "+line, " "))
}

func (p stepPrinter) title(text string) {
	p.print("")
	p.print(p.styles.Accent.Bold(true).Render("SUPREMO") + p.styles.Dim.Render(" · "+text))
	p.print("")
}

func (p stepPrinter) info(name, value string) {
	p.print(p.styles.Dim.Render(p.styles.Glyph("·", "-")+" "+name+" ") + value)
}

func (p stepPrinter) done(text string) {
	p.print(p.styles.Success.Render(p.styles.Glyph("✓", "+")) + " " + text)
}

// clear removes the line that is being redrawn.
func (p stepPrinter) clear() {
	if p.live {
		fmt.Fprint(p.out, "\r\033[K")
	}
}

// progress redraws one line: a bar when the size is known, and what is going
// on otherwise.
func (p stepPrinter) progress(text string, done, total int64) {
	if !p.live {
		return
	}
	line := p.styles.Accent.Render(p.styles.Glyph("→", ">")) + " " + text
	if total > 0 {
		const cells = 24
		filled := int(min(done, total) * cells / total)
		line += "  " + p.styles.Accent.Render(strings.Repeat(p.styles.Glyph("█", "#"), filled)) + p.styles.Faint.Render(strings.Repeat(p.styles.Glyph("░", "-"), cells-filled)) +
			fmt.Sprintf(" %3d%%", min(done, total)*100/total) + p.styles.Dim.Render(fmt.Sprintf("  %s of %s", megabytes(done), megabytes(total)))
	} else {
		line += p.styles.Dim.Render(p.styles.Glyph("…", "..."))
	}
	p.clear()
	fmt.Fprint(p.out, "  "+components.Truncate(line, 96))
}

func megabytes(bytes int64) string { return fmt.Sprintf("%.1f MB", float64(bytes)/1_000_000) }
