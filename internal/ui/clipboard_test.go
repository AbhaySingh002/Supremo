package ui

import "testing"

func TestCopyLastResponse(t *testing.T) {
	u := newUITest(t, 80, 24)
	if u.m.copyLastAssistantResponse() != nil {
		t.Fatal("nothing to copy yet")
	}
	u.want("status line", u.view(), "no response to copy")
	u.m.appendEntry(entryAssistant, "answer")
	u.m.appendEntry(entryStatus, "note")
	// The command writes the real clipboard, so it is not run here.
	if u.m.copyLastAssistantResponse() == nil {
		t.Fatal("copy command missing")
	}
	u.want("status line", u.view(), "Copied")
}
