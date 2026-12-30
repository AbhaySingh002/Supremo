package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/AbhaySingh002/supremo/internal/api"
)

type benchClient struct {
	api.Client
	snap api.SessionSnapshot
}

func (c *benchClient) GetSession(context.Context, string) (api.SessionSnapshot, error) {
	return c.snap, nil
}

// benchSnapshot is a saved chat of question, file read, and Markdown answer.
func benchSnapshot(turns int) api.SessionSnapshot {
	var ms []api.Message
	add := func(role, kind, text string, meta any) {
		raw, _ := json.Marshal(meta)
		ms = append(ms, api.Message{ID: fmt.Sprint("m", len(ms)), Sequence: int64(len(ms) + 1), Role: role, Parts: []api.MessagePart{{Kind: kind, Text: text, Metadata: raw}}})
	}
	for i := 0; i < turns; i++ {
		id := fmt.Sprint("c", i)
		add("user", "text", fmt.Sprintf("question %d about the code", i), nil)
		add("assistant", "assistant_tool_call", "", map[string]any{"id": id, "name": "read_file", "arguments": map[string]any{"path": "internal/ui/model.go", "start_line": 1, "end_line": 80}})
		add("tool", "tool_result", `{"path":"internal/ui/model.go","content":"package ui\nfunc main() {}\n"}`, map[string]any{"tool_name": "read_file", "tool_call_id": id})
		add("assistant", "text", "## Answer\n\nSome **bold** text with `code`.\n\n- one\n- two\n\n```go\nfunc main() {}\n```\n", nil)
	}
	return api.SessionSnapshot{Session: api.Session{ID: "s", Name: "s", ApprovalMode: "batman"}, Messages: ms, AsOfCursor: 1}
}

func benchModel(turns int) (tea.Model, *benchClient) {
	client := &benchClient{snap: benchSnapshot(turns)}
	model := New(client, ".", "s", Options{Trusted: true})
	var m tea.Model = model
	m, _ = m.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	m, _ = m.Update(clientReadyMsg{snapshot: client.snap, initialize: api.InitializeResult{Provider: "p", Model: "m", CredentialReady: true}, subscription: &behaviorStream{events: make(chan api.Event)}})
	return m, client
}

func benchEvent(cursor *int64, kind string, data any) clientEventMsg {
	*cursor++
	raw, _ := json.Marshal(data)
	return clientEventMsg{open: true, event: api.Event{Cursor: *cursor, SessionID: "s", RunID: "r", Type: kind, Data: raw}}
}

func startBenchRun(m tea.Model, cursor *int64) tea.Model {
	m, _ = m.Update(benchEvent(cursor, api.EventRunQueued, map[string]any{"run_id": "r"}))
	m, _ = m.Update(benchEvent(cursor, api.EventRunStart, map[string]any{"run_id": "r"}))
	return m
}

// BenchmarkTickFrame is one spinner frame during a run.
func BenchmarkTickFrame(b *testing.B) {
	for _, turns := range []int{10, 250} {
		b.Run(fmt.Sprint(turns, "turns"), func(b *testing.B) {
			m, _ := benchModel(turns)
			cursor := int64(10)
			m = startBenchRun(m, &cursor)
			root := m.(Model)
			b.ReportAllocs()
			for b.Loop() {
				tick := root.spinner.Tick()
				updated, _ := root.Update(tick)
				root = updated.(Model)
				_ = root.View()
			}
		})
	}
}

// BenchmarkKeyFrame is typing and erasing one character.
func BenchmarkKeyFrame(b *testing.B) {
	for _, turns := range []int{10, 250} {
		b.Run(fmt.Sprint(turns, "turns"), func(b *testing.B) {
			m, _ := benchModel(turns)
			b.ReportAllocs()
			for b.Loop() {
				m, _ = m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				_ = m.View()
				m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
				_ = m.View()
			}
		})
	}
}

// BenchmarkToolRoundTrip is one tool call and its result.
func BenchmarkToolRoundTrip(b *testing.B) {
	for _, turns := range []int{10, 250} {
		b.Run(fmt.Sprint(turns, "turns"), func(b *testing.B) {
			base, _ := benchModel(turns)
			cursor := int64(10)
			base = startBenchRun(base, &cursor)
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				id := fmt.Sprint("live", i)
				m := base
				m, _ = m.Update(benchEvent(&cursor, api.EventToolCall, api.ToolCall{Tool: "read_file", CallID: id, Arguments: `{"path":"a.go"}`}))
				m, _ = m.Update(benchEvent(&cursor, api.EventToolResult, api.ToolResult{Content: `{"content":"x"}`, ToolCallID: id, ToolName: "read_file"}))
				_ = m.View()
			}
		})
	}
}

// BenchmarkOpenChat is resuming a saved chat up to its first frame.
func BenchmarkOpenChat(b *testing.B) {
	for b.Loop() {
		m, _ := benchModel(250)
		_ = m.View()
	}
}
