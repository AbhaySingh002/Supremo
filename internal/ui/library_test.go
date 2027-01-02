package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestTheTerminalHearsWhatSupremoIsDoing(t *testing.T) {
	u := newUITest(t, 100, 30)
	state := func() tea.ProgramState { return u.m.View().ProgramStatus.State }
	if state() != tea.ProgramStateIdle || u.m.View().ProgramResume != nil {
		t.Fatal("an unused chat is working or can be resumed")
	}
	u.startRun()
	if state() != tea.ProgramStateWorking {
		t.Fatalf("state during a run = %v", state())
	}
	u.m.openSurface(surfaceApproval)
	if state() != tea.ProgramStateBlocked {
		t.Fatalf("state while asking = %v", state())
	}
	u.m.used = true
	if resume := u.m.View().ProgramResume; resume == nil || resume.Args[2] != u.m.session.ID || resume.Dir != u.m.workspace {
		t.Fatalf("resume = %+v", resume)
	}
	if u.m.notify("done") != nil {
		t.Fatal("notified someone who is looking at the terminal")
	}
	u.send(tea.BlurMsg{})
	if u.m.notify("done") == nil {
		t.Fatal("did not notify someone in another window")
	}
}
