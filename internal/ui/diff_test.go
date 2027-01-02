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
	for _, row := range strings.Split(ansi.Strip(u.m.renderDiff(details, "x.go", 40, 0)), "\n") {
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
		for _, row := range strings.Split(u.m.renderDiff(details, "x.go", width, 0), "\n") {
			if got := ansi.StringWidth(row); got > max(width, 13) {
				t.Errorf("width %d: a row is %d wide", width, got)
			}
		}
	}
	u.want("short preview", ansi.Strip(u.m.renderDiff(details, "x.go", 40, 2)), "5 more lines")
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

func TestDiffKeepsTheColoursOfCode(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	u := newUITest(t, 80, 30)
	details := "@@ -1,2 +1,2 @@\n-\treturn \"a\"\n+\treturn \"b\"\n // done"
	go1, text := u.m.renderDiff(details, "x.go", 60, 0), u.m.renderDiff(details, "x.unknown", 60, 0)
	if go1 == text || ansi.Strip(go1) != ansi.Strip(text) {
		t.Fatalf("colours must change and the text must not:\n%q\n%q", go1, text)
	}
	if !strings.Contains(go1, u.m.styles.AddedWord.Render("b")) {
		t.Fatalf("the changed word lost its mark: %q", go1)
	}
}

func TestWorkspaceDiffNamesEveryFile(t *testing.T) {
	u := newUITest(t, 80, 30)
	got := ansi.Strip(u.m.renderWorkspaceDiff("diff --git a/a.go b/a.go\nindex 1..2 100644\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"+
		"diff --git a/gone.go b/gone.go\ndeleted file mode 100644\n--- a/gone.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n"+
		"diff --git a/p.png b/p.png\nnew file mode 100644\nBinary files /dev/null and b/p.png differ\n", 60))
	u.want("workspace diff", got, "a.go  +1 -1\n", "1 - old", "1 + new", "\n\ngone.go  +0 -1 · deleted", "\n\np.png · new file · binary file")
	u.reject("workspace diff", got, "index 1..2", "@@", "/dev/null")
}
