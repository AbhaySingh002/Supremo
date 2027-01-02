package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDiffRowsNumberAndMarkTheChange(t *testing.T) {
	u := newUITest(t, 80, 30)
	details := "--- a/x.go\n+++ b/x.go\n@@ -9,3 +9,3 @@\n func f() {\n-\treturn oldName(1)\n+\treturn newName(1)\n }\n@@ -40,1 +40,2 @@\n a\n+b"
	if added, removed := countDiff(details); added != 2 || removed != 1 {
		t.Fatalf("+%d -%d", added, removed)
	}
	var rows []string
	for _, row := range strings.Split(ansi.Strip(u.m.renderDiff(details, 40, 0)), "\n") {
		rows = append(rows, strings.TrimRight(row, " "))
	}
	want := " 9   func f() {\n10 -     return oldName(1)\n10 +     return newName(1)\n11   }\n ⋮\n40   a\n41 + b"
	if got := strings.Join(rows, "\n"); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	lines := parseDiff(details)
	for i, want := range map[int]string{1: "old", 2: "new", 0: "", 6: ""} {
		if from, to := changedWords(lines, i); lines[i].text[from:to] != want {
			t.Errorf("line %d: changed %q, want %q", i, lines[i].text[from:to], want)
		}
	}
	for _, width := range []int{1, 12, 40} { // wrapped rows never outgrow the pane
		for _, row := range strings.Split(u.m.renderDiff(details, width, 0), "\n") {
			if got := ansi.StringWidth(row); got > max(width, 13) {
				t.Errorf("width %d: a row is %d wide", width, got)
			}
		}
	}
	u.want("short preview", ansi.Strip(u.m.renderDiff(details, 40, 2)), "5 more lines")
}

func TestShellCommandsAreMarkedWhileTyping(t *testing.T) {
	u := newUITest(t, 80, 24)
	mark := u.m.styles.Shell.Render("!")
	u.m.input.SetValue("!git status")
	if !strings.Contains(u.m.composerBox(), mark) {
		t.Fatal("the ! has no colour of its own")
	}
	u.m.input.SetValue("watch out!")
	if strings.Contains(u.m.composerBox(), mark) {
		t.Fatal("an ordinary ! was coloured")
	}
}
