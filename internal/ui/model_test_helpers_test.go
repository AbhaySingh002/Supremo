package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/AbhaySingh002/supremo/internal/api"
)

type sessionTestClient struct{ api.Client }

func (sessionTestClient) UpdateSession(_ context.Context, request api.UpdateSessionRequest) (api.Session, error) {
	session := api.Session{ID: request.SessionID, Revision: request.ExpectedRevision + 1, ApprovalMode: "batman", Checklist: true, ProviderRetry: true}
	if request.ApprovalMode != nil {
		session.ApprovalMode = *request.ApprovalMode
	}
	if request.DryRun != nil {
		session.DryRun = *request.DryRun
	}
	if request.PlanMode != nil {
		session.PlanMode = *request.PlanMode
	}
	return session, nil
}

// uiTest drives a model the way the program does.
type uiTest struct {
	*testing.T
	m      Model
	cursor int64
}

func newUITest(t *testing.T, width, height int) *uiTest {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	u := &uiTest{T: t, m: New(nil, ".", "chat", Options{Context: ctx, Trusted: true})}
	u.m.credentialReady = true
	u.send(tea.WindowSizeMsg{Width: width, Height: height})
	return u
}

// send applies messages and refreshes the screen, without running commands.
func (u *uiTest) send(msgs ...tea.Msg) {
	u.Helper()
	for _, msg := range msgs {
		u.m, _ = u.m.update(msg)
		u.m.refresh()
	}
}

func (u *uiTest) event(kind string, data any) {
	u.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		u.Fatal(err)
	}
	u.cursor++
	u.send(clientEventMsg{epoch: u.m.sessionEpoch, open: true, event: api.Event{Cursor: u.cursor, SessionID: u.m.session.ID, RunID: "run", Type: kind, Data: raw}})
}

func (u *uiTest) startRun() {
	u.Helper()
	u.event(api.EventRunQueued, map[string]string{"run_id": "run"})
	u.m.foreignRun = false
}

func (u *uiTest) text(delta string) {
	u.Helper()
	u.event(api.EventAssistantChunk, api.AssistantChunk{Event: api.StreamEvent{Type: "text_delta", TextDelta: delta}})
	u.send(streamFlushMsg{})
}

func (u *uiTest) think(delta string) {
	u.Helper()
	u.event(api.EventAssistantChunk, api.AssistantChunk{Event: api.StreamEvent{Type: "reasoning_delta", ReasoningDelta: delta}})
	u.send(streamFlushMsg{})
}

func (u *uiTest) key(name string) {
	u.Helper()
	named := map[string]tea.KeyPressMsg{
		"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEsc}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown},
		"tab": {Code: tea.KeyTab}, "pgup": {Code: tea.KeyPgUp}, "pgdown": {Code: tea.KeyPgDown}, "home": {Code: tea.KeyHome}, "end": {Code: tea.KeyEnd}, "shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
	}
	if press, ok := named[name]; ok {
		u.send(press)
		return
	}
	if letter, ok := strings.CutPrefix(name, "ctrl+"); ok {
		u.send(tea.KeyPressMsg{Code: rune(letter[0]), Mod: tea.ModCtrl})
		return
	}
	for _, r := range name {
		u.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// chat is every rendered line of the conversation, visible or not.
func (u *uiTest) chat() string {
	lines := make([]string, u.m.feed.len())
	for i := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(u.m.feed.line(i).text), " ")
	}
	return strings.Join(lines, "\n")
}

func (u *uiTest) view() string { return ansi.Strip(u.m.View().Content) }

func (u *uiTest) rows() []string { return strings.Split(u.view(), "\n") }

// chatTop is the screen row where the conversation starts.
func (u *uiTest) chatTop() int { return len(u.m.screen().top) }

func (u *uiTest) want(where, got string, parts ...string) {
	u.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			u.Fatalf("%s is missing %q:\n%s", where, part, got)
		}
	}
}

func (u *uiTest) reject(where, got string, parts ...string) {
	u.Helper()
	for _, part := range parts {
		if strings.Contains(got, part) {
			u.Fatalf("%s should not contain %q:\n%s", where, part, got)
		}
	}
}

func sizeMsg(width, height int) tea.WindowSizeMsg {
	return tea.WindowSizeMsg{Width: width, Height: height}
}
