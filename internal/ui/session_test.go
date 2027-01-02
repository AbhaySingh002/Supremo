package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
)

func connected(u *uiTest) *behaviorStream {
	stream := &behaviorStream{events: make(chan api.Event)}
	u.m.subscription = stream
	return stream
}

// Every way of changing chats must drop the old event stream and connect the
// new chat, or the interface keeps listening to the wrong one.
func TestEveryChatSwitchReplacesTheEventStream(t *testing.T) {
	next := api.Session{ID: "next", Name: "Next"}
	for name, change := range map[string]func(*uiTest){
		"command": func(u *uiTest) { u.send(commandResultMsg{session: next, switchSession: true}) },
		"picker": func(u *uiTest) {
			u.m.openSessions()
			u.send(sessionsLoadedMsg{sessions: []api.Session{{ID: "next", Name: "Next", MessageCount: 1}}})
			u.send(selectors.SelectedMsg{Option: selectors.Option{ID: "next", Name: "Next"}})
		},
		"delete": func(u *uiTest) { u.send(sessionDeletedMsg{deleted: u.m.session, next: &next}) },
	} {
		t.Run(name, func(t *testing.T) {
			u := newUITest(t, 100, 30)
			stream := connected(u)
			u.m.queue = []queuedMessage{{text: "for the old chat"}}
			change(u)
			if !stream.closed || u.m.subscription != nil || u.m.session.ID != "next" || u.m.sessionEpoch != 1 || u.m.surface != surfaceNone || len(u.m.queue) != 0 {
				t.Fatalf("closed=%t session=%q epoch=%d surface=%v queue=%v", stream.closed, u.m.session.ID, u.m.sessionEpoch, u.m.surface, u.m.queue)
			}
			// A late answer for the old chat must not be shown, nor its stream kept.
			late := &behaviorStream{events: make(chan api.Event)}
			u.send(clientReadyMsg{epoch: 0, subscription: late, snapshot: benchSnapshot(1)})
			if !late.closed || u.m.subscription != nil || strings.Contains(u.chat(), "question 0") {
				t.Fatal("a stale connection was adopted")
			}
		})
	}
}

func TestSessionPickerListsUsedChatsNewestFirst(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	options := sessionOptions([]api.Session{
		{ID: "old", Name: "Old", MessageCount: 2, UpdatedAt: now.Add(-50 * time.Hour)},
		{ID: "empty", Name: "Never used", UpdatedAt: now},
		{ID: "new", Name: "New", MessageCount: 1, UpdatedAt: now.Add(-5 * time.Minute)},
		{ID: "current", Name: "Current", MessageCount: 4, UpdatedAt: now.Add(-3 * time.Hour)},
	}, "current", now)
	var got []string
	for _, option := range options {
		got = append(got, option.Name+" "+option.Description)
	}
	want := "New 1 message · 5m ago|Current 4 messages · 3h ago|Old 2 messages · 2d ago"
	if strings.Join(got, "|") != want || !options[1].Active {
		t.Fatalf("options = %q, want %q", got, want)
	}
}

func TestRunContextIsReleasedWhenTheRunEnds(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	run := u.m.active.ctx
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "completed"})
	if run.Err() == nil || u.m.active != nil {
		t.Fatal("a finished run kept its context registered")
	}
	u.m.startShell("sleep 1")
	shell := u.m.active.ctx
	u.m.beginTask(taskCommand, "")
	if shell.Err() == nil {
		t.Fatal("replacing a task kept its context registered")
	}
}

func TestReloadsCollapseIntoOneFollowUp(t *testing.T) {
	u := newUITest(t, 100, 30)
	if u.m.refreshSession() == nil {
		t.Fatal("first reload did not start")
	}
	for range 5 {
		if u.m.refreshSession() != nil {
			t.Fatal("a second reload started while one was in flight")
		}
	}
	updated, cmd := u.m.update(snapshotRefreshMsg{snapshot: api.SessionSnapshot{Session: u.m.session}})
	if cmd == nil || !updated.refreshing || updated.refreshAgain {
		t.Fatal("the waiting reloads should run once")
	}
}

func TestMessagesTypedDuringARunWaitAndCanBeTakenBack(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.key("first follow-up")
	u.key("enter")
	u.key("second")
	u.key("enter")
	u.want("screen", u.view(), "❯ first follow-up", "❯ second", "reads these at its next step · ↑ to take it back")
	if u.m.input.Value() != "" {
		t.Fatalf("composer kept %q", u.m.input.Value())
	}
	u.key("up")
	if u.m.input.Value() != "second" || len(u.m.queue) != 1 {
		t.Fatalf("up should take back the last queued message: %q %v", u.m.input.Value(), u.m.queue)
	}
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "cancelled"})
	if len(u.m.queue) != 0 || u.m.active == nil || u.m.active.kind != taskAgent {
		t.Fatalf("run end did not start the queued message: queue=%v active=%#v", u.m.queue, u.m.active)
	}
	u.want("chat", u.chat(), "❯ first follow-up")
	if u.m.input.Value() != "second" {
		t.Fatal("starting a queued message lost the draft")
	}
}

func TestInterruptStopsARunAndQuitsOnlyWhenAskedTwice(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.text("partial answer")
	u.key("esc")
	if !u.m.cancelling || u.m.active == nil || u.m.quitting {
		t.Fatal("esc should stop the run and stay open")
	}
	u.event(api.EventError, api.ErrorDetail{Message: "stream: context canceled"})
	u.event(api.EventRunEnd, api.Run{RunID: "run", Status: "cancelled"})
	u.want("chat", u.chat(), "partial answer", "Stopped.")
	u.reject("chat", u.chat(), "context canceled")

	u.key("draft")
	u.key("ctrl+c")
	if u.m.input.Value() != "" || u.m.quitting {
		t.Fatal("ctrl+c should clear a draft first")
	}
	u.key("ctrl+c")
	u.want("status line", u.view(), "again to exit")
	if u.m.quitting {
		t.Fatal("one ctrl+c should not quit")
	}
	u.key("ctrl+c")
	if !u.m.quitting {
		t.Fatal("the second ctrl+c should quit")
	}
	u.reject("final frame", u.view(), composerPlaceholder)
}

func TestTerminateStopsTheRunThenQuits(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.startRun()
	u.text("unfinished")
	u.send(InterruptMsg{Terminate: true})
	if u.m.quitting || !u.m.quitWhenIdle {
		t.Fatal("termination should let the run stop first")
	}
	u.send(terminationDeadlineMsg{})
	if !u.m.quitting {
		t.Fatal("termination deadline did not quit")
	}
	u.want("chat", u.chat(), "unfinished")
	if _, cmd := u.m.Update(nil); cmd == nil {
		t.Fatal("quit command missing")
	}

	idle := newUITest(t, 80, 24)
	idle.m.input.SetValue("/exit")
	idle.key("enter")
	if !idle.m.quitting {
		t.Fatal("/exit did not quit an idle session")
	}
}

func TestSessionReportsWhetherItWasUsed(t *testing.T) {
	u := newUITest(t, 80, 24)
	if _, used := u.m.Session(); used {
		t.Fatal("a fresh chat is not worth resuming")
	}
	u.key("hello")
	u.key("enter")
	if _, used := u.m.Session(); !used {
		t.Fatal("a chat with a prompt is worth resuming")
	}
}

func TestApprovalModeCycles(t *testing.T) {
	model := newUITest(t, 100, 30).m
	model.client = sessionTestClient{}
	model.session.ApprovalMode = "strict"
	for _, want := range []string{"batman", "superman", "strict"} {
		updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
		msg := cmd()
		for {
			batch, ok := msg.(tea.BatchMsg)
			if !ok {
				break
			}
			msg = batch[0]()
		}
		updated, _ = updated.Update(msg)
		model = updated.(Model)
		if model.session.ApprovalMode != want {
			t.Fatalf("mode = %q, want %q", model.session.ApprovalMode, want)
		}
	}
}

func TestTrustCommand(t *testing.T) {
	u := newUITest(t, 100, 30)
	u.m.trusted = false
	u.want("status line", u.view(), "restricted", "/trust allow")
	result := executeCommandCmd(context.Background(), nil, u.m.registry, u.m.session, false, "/trust", 0)().(commandResultMsg)
	if result.trustWorkspace || !strings.Contains(result.output, "RESTRICTED") {
		t.Fatalf("/trust = %#v", result)
	}
	called := false
	u.m.trustWorkspace = func() error { called = true; return nil }
	u.send(executeCommandCmd(context.Background(), nil, u.m.registry, u.m.session, false, "/trust allow", 0)())
	if !called || !u.m.trusted {
		t.Fatal("/trust allow did not trust the workspace")
	}
	u.reject("status line", u.view(), "restricted")
}
