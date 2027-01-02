package ui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

func (u *uiTest) edit(id, path, before, after string) {
	u.Helper()
	u.look(id, "replace_in_file", fmt.Sprintf(`{"path":%q}`, path), fmt.Sprintf(`{"path":%q,"diff":"@@ -1 +1 @@\n-%s\n+%s"}`, path, before, after))
}

func TestChangesAppearBesideTheChat(t *testing.T) {
	u := newUITest(t, 160, 34)
	u.m.appendEntry(entryUser, "fix it")
	u.startRun()
	if u.m.sideBeside() {
		t.Fatal("the panel opened before anything changed")
	}
	u.edit("a", "one.go", "first", "second")
	u.want("first edit", u.view(), "Changes in this chat", "1 file", "one.go  +1 -1", "1 - first")
	u.reject("the chat does not repeat it", u.chat(), "1 - first")
	u.edit("b", "two.go", "x", "y")
	u.edit("c", "one.go", "second", "third")
	panel := ansi.Strip(fmt.Sprint(u.m.changes.lines))
	u.want("panel", panel, "one.go  +2 -2", "1 + third", "1 + second", "two.go  +1 -1")
	if u.m.changes.files != 2 || ansi.Strip(u.m.changes.lines[0])[:6] != "one.go" {
		t.Fatalf("the newest change is not first: %s", panel)
	}
	for _, row := range u.rows() {
		if ansi.StringWidth(row) > 160 {
			t.Fatalf("too wide: %q", row)
		}
	}
	u.key("tab")
	u.want("focused", u.view(), "↑↓ scroll")
	u.key("tab")
	u.key("typed")
	if u.m.input.Value() != "typed" {
		t.Fatal("tab did not give the keyboard back")
	}
	u.m.input.SetValue("")
	u.command("/changes")
	u.reject("closed", u.view(), "Changes in this chat")
	u.want("the chat shows it again", u.chat(), "1 - first")
	u.edit("d", "three.go", "x", "y")
	u.reject("still closed", u.view(), "Changes in this chat")
	u.command("/changes")
	u.want("opened again", u.view(), "three.go", "3 files")
}

func TestChangesPanelScrollsAndYields(t *testing.T) {
	u := newUITest(t, 150, 30)
	u.startRun()
	for i := range 20 {
		u.edit(fmt.Sprint(i), fmt.Sprintf("f%02d.go", i), "a", "b")
	}
	u.send(tea.MouseWheelMsg{X: 140, Y: 15, Button: tea.MouseWheelDown})
	if u.m.changes.scroll != wheelLines {
		t.Fatalf("the wheel moved the panel by %d", u.m.changes.scroll)
	}
	u.key("tab")
	u.key("end")
	u.want("end", u.view(), "f00.go")
	u.key("down")
	u.want("past the end", u.view(), "f00.go")
	u.send(sizeMsg(90, 30)) // no room for it any more
	if u.m.surface != surfaceNone {
		t.Fatal("a hidden panel keeps the keyboard")
	}
	u.command("/changes")
	u.command("/changes")
	u.want("narrow", u.view(), "needs a window 110 columns wide")
	u.send(sizeMsg(150, 30))
	u.command("/changes")
	u.command("/btw why?")
	u.want("a question goes on top", u.view(), "By the way")
	u.key("esc")
	u.want("and gives the place back", u.view(), "Changes in this chat")
	u.m.switchSession(api.Session{ID: "other"})
	if u.m.changes.open {
		t.Fatal("another chat shows this chat's changes")
	}
}
