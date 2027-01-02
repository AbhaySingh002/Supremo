package ui

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/approval"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
)

type behaviorClient struct {
	api.Client
	submitErr  error
	keys       []string
	response   api.RespondInteractionRequest
	catalog    api.ModelCatalog
	configured api.ConfigureProviderRequest
	deleted    api.DeleteProviderRequest
	artifact   api.Artifact
}

type behaviorStream struct {
	events chan api.Event
	err    error
	closed bool
}

func (s *behaviorStream) Events() <-chan api.Event { return s.events }
func (s *behaviorStream) Err() error               { return s.err }
func (s *behaviorStream) Close()                   { s.closed = true }

func (c *behaviorClient) SubmitPrompt(_ context.Context, request api.SubmitPromptRequest) (api.Receipt, error) {
	c.keys = append(c.keys, request.IdempotencyKey)
	return api.Receipt{Accepted: c.submitErr == nil, RunID: "run-1", MessageID: "message-1", AcceptedCursor: 4}, c.submitErr
}

func (c *behaviorClient) RespondInteraction(_ context.Context, request api.RespondInteractionRequest) error {
	c.response = request
	return nil
}

func (c *behaviorClient) ListModels(_ context.Context, _ api.ListModelsRequest) (api.ModelCatalog, error) {
	return c.catalog, nil
}

func (c *behaviorClient) ConfigureProvider(_ context.Context, request api.ConfigureProviderRequest) (api.InitializeResult, error) {
	c.configured = request
	return api.InitializeResult{Provider: valueOr(request.Provider, "openai"), Model: valueOr(request.Model, "gpt-test"), CredentialReady: true}, nil
}

func (c *behaviorClient) DeleteProvider(_ context.Context, request api.DeleteProviderRequest) (api.InitializeResult, error) {
	c.deleted = request
	return api.InitializeResult{Provider: "gemini", Model: "gemini-3.6-flash", CredentialReady: true}, nil
}

func (c *behaviorClient) GetArtifact(_ context.Context, _ api.ArtifactRequest) (api.Artifact, error) {
	return c.artifact, nil
}

func valueOr(value *string, fallback string) string {
	if value != nil {
		return *value
	}
	return fallback
}

func TestPromptCommandReusesItsIdempotencyKey(t *testing.T) {
	client := &behaviorClient{}
	cmd := submitPromptCmd(context.Background(), client, "chat", "hello", "hello", 1)
	_ = cmd()
	_ = cmd()
	if len(client.keys) != 2 || client.keys[0] == "" || client.keys[0] != client.keys[1] {
		t.Fatalf("idempotency keys = %#v", client.keys)
	}
}

func TestIdleCancelDisablesPlanModeThroughAPI(t *testing.T) {
	session := api.Session{ID: "chat", Revision: 4, PlanMode: true}
	message := executeCommandCmd(context.Background(), sessionTestClient{}, New(nil, ".", "chat", Options{}).registry, session, true, "/cancel", 1)().(commandResultMsg)
	if message.err != nil || message.session.PlanMode || message.output != "Plan Mode cancelled." {
		t.Fatalf("idle cancel result = %#v", message)
	}
}

func TestInteractionCommandCarriesExactAuthority(t *testing.T) {
	client := &behaviorClient{}
	request := api.RespondInteractionRequest{SessionID: "chat", InteractionID: "interaction-7", Decision: "deny", Reason: "no"}
	message := respondInteractionCmd(context.Background(), client, request)().(interactionResultMsg)
	if message.err != nil || client.response.SessionID != "chat" || client.response.InteractionID != "interaction-7" {
		t.Fatalf("response authority = %#v, message=%#v", client.response, message)
	}
}

func TestPromptComposerClearsOnlyAfterAcceptance(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.key("keep this request")
	u.key("enter")
	if u.m.input.Value() == "" {
		t.Fatal("composer cleared before the backend accepted the prompt")
	}
	u.send(promptAcceptedMsg{id: u.m.active.id, display: "keep this request", err: errors.New("offline")})
	if got := u.m.input.Value(); got != "keep this request" || u.m.active != nil {
		t.Fatalf("failed submit left composer %q, active %v", got, u.m.active)
	}
	u.key("enter")
	u.send(promptAcceptedMsg{id: u.m.active.id, display: "keep this request", receipt: api.Receipt{Accepted: true, RunID: "run-2"}})
	if u.m.input.Value() != "" || u.m.active.runID != "run-2" {
		t.Fatalf("accepted submit left composer %q, run %q", u.m.input.Value(), u.m.active.runID)
	}
}

func TestStaleAndForeignEventsAreIgnored(t *testing.T) {
	u := newUITest(t, 80, 24)
	u.m.sessionEpoch, u.m.cursor = 2, 10
	u.m.beginTask(taskAgent, "current")
	payload, _ := json.Marshal(api.AssistantChunk{Event: api.StreamEvent{Type: "text_delta", TextDelta: "fresh"}})
	event := func(epoch int, cursor int64, session, run string) clientEventMsg {
		return clientEventMsg{epoch: epoch, open: true, event: api.Event{Cursor: cursor, SessionID: session, RunID: run, Type: api.EventAssistantChunk, Data: payload}}
	}
	u.send(event(1, 11, "chat", "current"), event(2, 10, "chat", "current"), event(2, 11, "other", "current"), event(2, 11, "chat", "stale"), streamFlushMsg{})
	if len(u.m.entries) != 0 || u.m.cursor != 10 {
		t.Fatalf("stale events reached the transcript: %#v", u.m.entries)
	}
	u.send(event(2, 11, "chat", "current"), streamFlushMsg{})
	if len(u.m.entries) != 1 || u.m.entries[0].content != "fresh" || u.m.cursor != 11 {
		t.Fatalf("cursor %d entries %#v", u.m.cursor, u.m.entries)
	}
}

func TestRestoredToolCallsMatchLiveOnes(t *testing.T) {
	messages := []api.Message{
		{ID: "assistant-1", Role: "assistant", Parts: []api.MessagePart{
			{Kind: "text", Text: "Looking."},
			{Kind: "assistant_tool_call", Metadata: json.RawMessage(`{"id":"call-1","name":"read_file","arguments":{"path":"main.go"}}`)},
			{Kind: "assistant_tool_call", Metadata: json.RawMessage(`{"id":"call-2","name":"grep","arguments":{"pattern":"TODO"}}`)},
		}},
		{Role: "tool", Parts: []api.MessagePart{{Kind: "tool_result", Text: "main.go\nlines 1-2 of 2", Metadata: json.RawMessage(`{"tool_name":"read_file","tool_call_id":"call-1"}`)}}},
		{Role: "tool", Parts: []api.MessagePart{{Kind: "tool_result", Text: "Error: aborted", Metadata: json.RawMessage(`{"tool_name":"grep","tool_call_id":"call-2"}`)}}},
	}
	u := newUITest(t, 80, 24)
	u.m.replaceTranscript(u.m.transcriptFromMessages(messages))
	u.send(nil)
	u.want("chat", u.chat(), "● Looking.", `✓ Searched once, read 1 file · main.go, "TODO" · 1 failed`)
}

func TestRetainedOutputLoadsWithTheTranscript(t *testing.T) {
	client := &behaviorClient{artifact: api.Artifact{Previewable: true, Content: []byte(`{"tool":"glob","result":{"artifact_id":"secret-hash","preview":"{\"entries\":[{\"name\":\"main.go\",\"path\":\"main.go\"}]}"}}`)}}
	u := newUITest(t, 80, 24)
	u.m.client = client
	u.m.addEntry(transcriptEntry{kind: entryTool, tool: "glob", toolStatus: "completed", artifactID: "hash", arguments: `{"pattern":"*"}`})
	cmd := u.m.toggleDetail()
	if cmd == nil {
		t.Fatal("opening the transcript did not load retained output")
	}
	u.send(cmd())
	u.want("transcript", u.view(), "main.go")
	u.reject("transcript", u.view(), "artifact_id", `"tool"`)
}

func TestModelPickerAppliesTheChoice(t *testing.T) {
	client := &behaviorClient{}
	u := newUITest(t, 80, 24)
	u.m.client = client
	u.m.input.SetValue("/model")
	u.key("enter")
	u.want("loading state", u.view(), "Refreshing configured providers")
	u.send(modelCatalogMsg{catalog: api.ModelCatalog{Providers: []api.Provider{{ID: "openai", Name: "OpenAI", Models: []api.Model{{ID: "gpt-test", Name: "GPT Test", ContextLength: 128000}}}}}})
	u.want("picker", u.view(), "OpenAI", "GPT Test", "128k")
	updated, cmd := u.m.update(selectors.SelectedMsg{Option: selectors.Option{ID: "gpt-test", GroupID: "openai"}})
	u.m = updated
	u.want("loading state", u.view(), "Refreshing")
	u.send(cmd())
	if *client.configured.Provider != "openai" || *client.configured.Model != "gpt-test" || u.m.surface != surfaceNone {
		t.Fatalf("configured %#v surface %v", client.configured, u.m.surface)
	}

	// A catalog that arrives after the picker was dismissed must not reopen it.
	u.m.input.SetValue("/model")
	u.key("enter")
	u.key("esc")
	u.send(modelCatalogMsg{catalog: client.catalog})
	if u.m.surface != surfaceNone {
		t.Fatal("a late catalog reopened the picker")
	}
}

func TestEditedApprovalUsesInteractionIDAndRevisedInput(t *testing.T) {
	client := &behaviorClient{}
	u := newUITest(t, 80, 24)
	u.m.client, u.m.pendingInteraction = client, "interaction-edit"
	u.m.approval = approval.NewApprovalModel("write_file", `{"path":"a.txt"}`, rendering.NewStyles())
	u.m.openSurface(surfaceApproval)
	u.key("e")
	updated, cmd := u.m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || !updated.approval.IsDeciding() {
		t.Fatal("edited approval did not submit")
	}
	_ = cmd()
	if client.response.InteractionID != "interaction-edit" || client.response.Decision != "edit" || string(client.response.RevisedInput) != `{"path":"a.txt"}` {
		t.Fatalf("edited approval response = %#v", client.response)
	}
}

func TestAllowForThisSessionKeepsTheMode(t *testing.T) {
	client := &behaviorClient{}
	u := newUITest(t, 80, 24)
	u.m.client = client
	u.m.openInteraction(api.Interaction{ID: "interaction-session", Kind: "approval", Data: json.RawMessage(`{"tool":"execute_command","arguments":{"command":"go test ./..."},"session_label":"Allow “go test …” for this session"}`)})
	u.want("dialog", u.view(), "2. Allow “go test …” for this session")
	_, cmd := u.m.update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if cmd == nil {
		t.Fatal("the choice was not sent")
	}
	if _, batch := cmd().(tea.BatchMsg); batch {
		t.Fatal("the choice also changed something else")
	}
	if client.response.Decision != "approve" || !client.response.ForSession {
		t.Fatalf("response = %#v", client.response)
	}
}
