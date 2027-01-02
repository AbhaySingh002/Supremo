package ui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
)

// steerClient is a run that takes messages until it is closed.
type steerClient struct {
	behaviorClient
	closed  bool
	waiting []string
}

func (c *steerClient) SteerRun(_ context.Context, request api.SteerRunRequest) (api.SteerResult, error) {
	if c.closed {
		return api.SteerResult{}, nil
	}
	if request.Withdraw {
		last := len(c.waiting) - 1
		if last < 0 || c.waiting[last] != request.Message {
			return api.SteerResult{}, nil
		}
		c.waiting = c.waiting[:last]
		return api.SteerResult{Accepted: true}, nil
	}
	c.waiting = append(c.waiting, request.Message)
	return api.SteerResult{Accepted: true}, nil
}

// press sends a key and carries out the steering it causes.
func (u *uiTest) press(key tea.KeyPressMsg) {
	u.Helper()
	next, cmd := u.m.update(key)
	u.m = next
	u.settle(cmd)
}

func (u *uiTest) settle(cmd tea.Cmd) {
	for cmd != nil {
		msg, ok := cmd().(steerResultMsg)
		if !ok {
			return
		}
		u.m, cmd = u.m.update(msg)
	}
}

func (u *uiTest) say(text string) {
	u.m.input.SetValue(text)
	u.press(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestTheRunGetsMessagesInOrderAndTheChatShowsThemWhenRead(t *testing.T) {
	client := &steerClient{}
	u := newUITest(t, 100, 30)
	u.m.client = client
	u.startRun()
	u.text("Working on a.go")
	u.say("use b.go instead")
	u.say("and run the tests")
	if len(client.waiting) != 2 || client.waiting[0] != "use b.go instead" {
		t.Fatalf("the run got %q", client.waiting)
	}
	u.want("waiting", u.view(), "❯ use b.go instead", "❯ and run the tests", "Supremo reads these at its next step")
	u.reject("chat", u.chat(), "use b.go instead")

	u.press(tea.KeyPressMsg{Code: tea.KeyUp})
	if u.m.input.Value() != "and run the tests" || len(client.waiting) != 1 || len(u.m.queue) != 1 {
		t.Fatalf("not taken back: %q, run has %q", u.m.input.Value(), client.waiting)
	}
	u.m.resetComposer()

	u.event(api.EventAssistantMessage, api.CompletedMessage{Content: "Working on a.go"})
	u.event(api.EventUserMessage, api.CompletedMessage{Content: "use b.go instead"})
	u.want("chat", u.chat(), "Working on a.go", "❯ use b.go instead")
	u.reject("below the chat", u.view(), "at its next step")
	if len(u.m.queue) != 0 {
		t.Fatalf("still waiting: %v", u.m.queue)
	}
}

func TestAMessageTooLateForARunStartsTheNextOne(t *testing.T) {
	client := &steerClient{}
	u := newUITest(t, 100, 30)
	u.m.client = client
	u.startRun()
	u.say("seen too late")
	client.closed = true
	u.press(tea.KeyPressMsg{Code: tea.KeyUp})
	if u.m.input.Value() != "" || u.m.hint != "Supremo has already read that message." {
		t.Fatalf("took back a message that was read: %q, hint %q", u.m.input.Value(), u.m.hint)
	}
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	if len(u.m.queue) != 0 || u.m.active == nil {
		t.Fatal("the unread message was lost")
	}
	u.want("chat", u.chat(), "❯ seen too late")
}

func TestARefusedMessageIsOfferedAgainAtTheNextStep(t *testing.T) {
	client := &steerClient{closed: true}
	u := newUITest(t, 100, 30)
	u.m.client = client
	u.startRun()
	u.say("early")
	client.closed = false
	if cmd := u.m.steer(); cmd == nil || u.m.queue[0].sent {
		t.Fatal("a refused message is not offered again")
	} else {
		u.settle(cmd)
	}
	if len(client.waiting) != 1 || !u.m.queue[0].sent {
		t.Fatalf("run got %q", client.waiting)
	}
}

func TestSummarizingIsVisible(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.event(api.EventCompactionStart, map[string]string{})
	u.want("status", u.view(), "Summarizing older messages to make room")
	u.event(api.EventCompactionEnd, map[string]string{})
	u.want("status", u.view(), "Thinking")
}

func TestWhatTheUserTellsAStuckRunStaysVisible(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.m.openInteraction(api.Interaction{ID: "q", Kind: "question", Data: []byte(`{"questions":[{"id":"continue","header":"Stuck","question":"The last 8 steps all failed. What should Supremo do?","options":[{"label":"Keep trying"},{"label":"Stop here"}]}]}`)})
	u.want("dialog", u.view(), "STUCK", "1. Keep trying", "2. Stop here", "3. Write your own answer")
	u.key("3")
	u.key("look in docs")
	next, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	u.m = next
	u.send(cmd())
	u.want("waiting", u.view(), "❯ look in docs")
	u.event(api.EventUserMessage, api.CompletedMessage{Content: "look in docs"})
	u.want("chat", u.chat(), "❯ look in docs")
}
