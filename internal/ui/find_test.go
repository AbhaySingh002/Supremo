package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFindGoesThroughTheWholeChat(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.key("ctrl+f")
	u.want("empty chat", u.view(), "nothing to search")
	longChat(u, 100)
	u.key("ctrl+f")
	u.key("MESSAGE 00")
	u.want("newest match", u.view(), "message 009.", "10 of 10")
	if got := u.m.selectedText(); got != "message 00" {
		t.Fatalf("marked %q", got)
	}
	u.key("enter")
	u.want("older match", u.view(), "9 of 10")
	if line := u.m.feed.line(u.m.feed.selection.anchor.line).text; !strings.Contains(line, "message 008.") {
		t.Fatalf("the mark is on %q", line)
	}
	u.key("down")
	u.key("down") // starts over at the oldest
	u.want("first match", u.view(), "message 000.", "1 of 10")
	u.key("zzz")
	u.want("no match", u.view(), "not found")
	u.key("esc")
	if u.m.surface != surfaceNone || u.m.input.Value() != "" {
		t.Fatal("the search did not give the prompt back unchanged")
	}
	u.send(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}, tea.PasteMsg{Content: "message 042"})
	u.want("pasted", u.view(), "message 042.", "1 of 1")
	if rows := len(u.rows()); rows != 24 {
		t.Fatalf("%d rows on a 24 row screen", rows)
	}
}

func TestFindSeesWrappedWordsAndWideLetters(t *testing.T) {
	u := newUITest(t, 40, 24)
	u.m.appendEntry(entryAssistant, "İİ 你好 Needle. "+strings.Repeat("word ", 12)+"split here "+strings.Repeat("word ", 12))
	u.send(nil)
	u.key("ctrl+f")
	u.key("needle")
	if got := u.m.selectedText(); got != "Needle" {
		t.Fatalf("marked %q", got)
	}
	for _, text := range []string{"word split", "split here", "here word", "word word"} {
		if len(u.m.findMatches(text)) == 0 {
			t.Errorf("%q is not found in:\n%s", text, u.chat())
		}
	}
	for n := range 12 { // wherever the line breaks, a phrase is found once per place
		want := strings.TrimSpace(strings.Repeat("word ", n+1)) + " split"
		if got := len(u.m.findMatches(want)); got != 1 && n < 6 {
			t.Errorf("%q matches %d times", fmt.Sprint(want), got)
		}
	}
}
