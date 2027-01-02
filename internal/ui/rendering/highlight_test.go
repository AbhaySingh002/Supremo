package rendering

import "testing"

func TestHighlightLinesKeepsEveryLine(t *testing.T) {
	lines := HighlightLines("/* one\ntwo */\n\nfunc main() {}", "main.go")
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4: %v", len(lines), lines)
	}
	for i, want := range []string{"/* one", "two */", "", "func main() {}"} {
		got := ""
		for _, span := range lines[i] {
			got += span.Text
		}
		if got != want {
			t.Errorf("line %d = %q, want %q", i, got, want)
		}
	}
	if lines[1][0].Color == nil || lines[1][0].Color != lines[0][0].Color {
		t.Error("a comment loses its colour on its second line")
	}
	if lines[3][0].Color == nil || lines[3][0].Color == lines[0][0].Color {
		t.Error("a keyword has no colour of its own")
	}
	if HighlightLines("some words", "notes.unknown") != nil {
		t.Error("an unknown language should not be guessed")
	}
}
