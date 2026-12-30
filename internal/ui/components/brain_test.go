package components

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"charm.land/lipgloss/v2"
)

func TestBrainKeepsItsSize(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, columns := range []int{13, 22, 34} {
		for mood := BrainRest; mood <= BrainTroubled; mood++ {
			for _, at := range []float64{0, .7, 5, 123.4} {
				lines := Brain(columns, mood, at)
				if len(lines) != BrainRows(columns) {
					t.Fatalf("%d columns, mood %d: %d rows, want %d", columns, mood, len(lines), BrainRows(columns))
				}
				for _, line := range lines {
					if got := ansi.StringWidth(line); got != columns {
						t.Fatalf("%d columns, mood %d at %.1fs: line is %d wide", columns, mood, at, got)
					}
				}
			}
		}
	}
	dots := func(at float64) int {
		return len(strings.ReplaceAll(ansi.Strip(strings.Join(Brain(34, BrainDraw, at), "")), " ", ""))
	}
	if !(dots(0) < dots(1) && dots(1) < dots(BrainDrawSeconds)) {
		t.Fatal("the brain should draw itself bit by bit")
	}
	t.Setenv("NO_COLOR", "1")
	if Brain(34, BrainRest, 0) != nil {
		t.Fatal("plain terminals should not get braille")
	}
}

func TestShimmerNeverChangesTheText(t *testing.T) {
	for at := 0.0; at < 4; at += .05 {
		if got := ansi.Strip(Shimmer("Thinking…", lipgloss.NewStyle(), lipgloss.NewStyle().Bold(true), at)); got != "Thinking…" {
			t.Fatalf("at %.2fs: %q", at, got)
		}
	}
}

func BenchmarkBrain(b *testing.B) {
	for b.Loop() {
		Brain(34, BrainThink, 1)
	}
}
