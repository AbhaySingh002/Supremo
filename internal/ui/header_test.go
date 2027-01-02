package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
)

func hasBrain(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return r > 0x2800 && r <= 0x28ff })
}

func TestStartScreenFitsTheWindow(t *testing.T) {
	for _, test := range []struct {
		width, height int
		brain, logo   bool
	}{{156, 60, true, true}, {100, 36, true, true}, {80, 24, false, true}, {60, 16, false, false}} {
		u := newUITest(t, test.width, test.height)
		u.m.provider, u.m.modelName = "openrouter", "a-model"
		u.m.brain.since = time.Now().Add(-time.Minute)
		u.send(nil)
		if view := u.view(); hasBrain(view) != test.brain || test.logo && !strings.Contains(view, "░█▀▀░█░█") {
			t.Fatalf("%dx%d: brain=%t:\n%s", test.width, test.height, hasBrain(view), view)
		}
		if test.height < 24 {
			continue
		}
		u.want("start screen", u.view(), "SUPREMO", "openrouter · a-model", tagline, "ctrl+p commands", composerPlaceholder, "ASK RISKY")
	}
}

func TestTopBarStaysWhileTheChatScrolls(t *testing.T) {
	u := newUITest(t, 120, 36)
	u.m.provider, u.m.modelName, u.m.workspace = "openrouter", "a-model", "/work/app"
	u.m.session.Name = "Fix the rounding\nin checkout"
	longChat(u, 100)
	bar := strings.Join(u.rows()[:u.chatTop()], "\n")
	u.want("top bar", bar, "░█▀▀░█░█", "Fix the rounding in checkout", "openrouter · a-model", "/work/app")
	if u.chatTop() != 4 {
		t.Fatalf("the top bar is %d rows high, want 4:\n%s", u.chatTop(), bar)
	}
	if !hasBrain(bar) {
		t.Fatalf("the top bar has no brain:\n%s", bar)
	}
	u.m.session.Name = "Session 2027-01-02 20:25"
	u.want("unnamed chat", u.view(), "New chat")
	u.m.session.Name = "Fix the rounding\nin checkout"
	u.key("home")
	if got := strings.Join(u.rows()[:u.chatTop()], "\n"); got != bar {
		t.Fatalf("scrolling changed the top bar:\n%s", got)
	}
	u.want("chat", u.view(), "message 000.")
	u.send(sizeMsg(80, 20))
	if u.chatTop() != 2 || hasBrain(u.view()) {
		t.Fatalf("a short window needs the one-line bar:\n%s", u.view())
	}
}

func TestBrainFollowsTheRun(t *testing.T) {
	u := newUITest(t, 120, 36)
	if u.m.brainMood() != components.BrainDraw || !u.m.busy() {
		t.Fatal("the start screen should draw its brain")
	}
	u.m.brain.since = time.Now().Add(-time.Minute)
	if u.m.brainMood() != components.BrainThink || !u.m.busy() {
		t.Fatal("the brain should stay alive on the start screen")
	}
	u.send(tea.BlurMsg{})
	if u.m.brainMood() != components.BrainRest || u.m.busy() {
		t.Fatal("the brain should rest while the user is in another window")
	}
	u.send(tea.FocusMsg{})
	mood := func(want components.BrainMood) {
		t.Helper()
		if got := u.m.brainMood(); got != want {
			t.Fatalf("mood = %d, want %d", got, want)
		}
	}
	u.startRun()
	mood(components.BrainThink)
	before := strings.Join(u.m.brain.frame, "\n")
	u.m.brain.since = u.m.brain.since.Add(-time.Second)
	u.key("typing")
	if strings.Join(u.m.brain.frame, "\n") != before {
		t.Fatal("typing should not redraw the brain")
	}
	u.send(u.m.spinner.Tick())
	if strings.Join(u.m.brain.frame, "\n") == before {
		t.Fatal("the brain did not move on a tick")
	}
	data, _ := json.Marshal(api.ApprovalRequestData{Tool: "execute_command", Arguments: json.RawMessage(`{"command":"ls"}`)})
	u.m.openInteraction(api.Interaction{ID: "i", Kind: "approval", Data: data})
	mood(components.BrainAsk)
	u.m.closeSurface()
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "failed"})
	mood(components.BrainTroubled)
	u.m.brain.outcomeAt = time.Now().Add(-time.Minute)
	mood(components.BrainRest)
	if u.m.busy() {
		t.Fatal("an idle chat should not animate")
	}
}

func TestAnimationsCanBeTurnedOff(t *testing.T) {
	t.Setenv("SUPREMO_ANIMATIONS", "off")
	u := newUITest(t, 120, 36)
	if u.m.busy() || !hasBrain(u.view()) {
		t.Fatal("the start screen should show a finished, still brain")
	}
	u.startRun()
	before := u.m.brain.frame
	u.send(u.m.spinner.Tick())
	if strings.Join(before, "\n") != strings.Join(u.m.brain.frame, "\n") || u.m.spinner.Spinner.FPS < time.Second {
		t.Fatal("something still moves")
	}
}

func TestCommandMenuShortcut(t *testing.T) {
	u := newUITest(t, 100, 36)
	u.key("ctrl+p")
	u.want("menu", u.view(), "/activity", "❯ /")
	u.key("ctrl+p")
	if u.m.paletteOpen || u.m.input.Value() != "" {
		t.Fatal("ctrl+p should close the menu again")
	}
	u.key("a draft")
	u.key("ctrl+p")
	if u.m.input.Value() != "a draft" || u.m.paletteOpen {
		t.Fatal("ctrl+p must not lose a draft")
	}
	u.want("status line", u.view(), "ctrl+p")
	u.send(tea.KeyPressMsg{Code: tea.KeyEsc})
}
