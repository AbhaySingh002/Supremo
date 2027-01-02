package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/approval"
	"github.com/AbhaySingh002/supremo/internal/ui/components"
	"github.com/AbhaySingh002/supremo/internal/ui/composer"
	"github.com/AbhaySingh002/supremo/internal/ui/plan"
)

var errBackendUnavailable = errors.New("backend is unavailable")

type clientReadyMsg struct {
	epoch        int
	initialize   api.InitializeResult
	snapshot     api.SessionSnapshot
	workspace    api.WorkspaceStatus
	usage        api.Usage
	subscription api.EventStream
	err          error
}

type clientEventMsg struct {
	epoch int
	event api.Event
	err   error
	open  bool
}

type promptAcceptedMsg struct {
	id      int
	prompt  string
	display string
	receipt api.Receipt
	err     error
}

type cancelRunResultMsg struct{ err error }

type interactionResultMsg struct {
	interactionID string
	err           error
}

type snapshotRefreshMsg struct {
	epoch    int
	snapshot api.SessionSnapshot
	err      error
}

func initializeClientCmd(ctx context.Context, client api.Client, sessionID string, epoch int) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return clientReadyMsg{epoch: epoch, err: errBackendUnavailable}
		}
		initialized, err := client.Initialize(ctx)
		if err != nil {
			return clientReadyMsg{epoch: epoch, err: err}
		}
		snapshot, err := client.GetSession(ctx, sessionID)
		if err != nil {
			return clientReadyMsg{epoch: epoch, initialize: initialized, err: err}
		}
		workspace, _ := client.WorkspaceStatus(ctx)
		usage, _ := client.ProviderUsage(ctx)
		subscription, err := client.Subscribe(ctx, api.SubscribeRequest{SessionID: sessionID, AfterCursor: snapshot.AsOfCursor})
		return clientReadyMsg{epoch: epoch, initialize: initialized, snapshot: snapshot, workspace: workspace, usage: usage, subscription: subscription, err: err}
	}
}

func waitClientEventCmd(stream api.EventStream, epoch int) tea.Cmd {
	if stream == nil {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-stream.Events()
		if !ok {
			return clientEventMsg{epoch: epoch, err: stream.Err()}
		}
		return clientEventMsg{epoch: epoch, event: event, open: true}
	}
}

func refreshSnapshotCmd(ctx context.Context, client api.Client, sessionID string, epoch int) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return snapshotRefreshMsg{epoch: epoch, err: errBackendUnavailable}
		}
		snapshot, err := client.GetSession(ctx, sessionID)
		return snapshotRefreshMsg{epoch: epoch, snapshot: snapshot, err: err}
	}
}

func submitPromptCmd(ctx context.Context, client api.Client, sessionID, prompt, display string, id int) tea.Cmd {
	key := idempotencyKey()
	return func() tea.Msg {
		if client == nil {
			return promptAcceptedMsg{id: id, prompt: prompt, display: display, err: errBackendUnavailable}
		}
		receipt, err := client.SubmitPrompt(ctx, api.SubmitPromptRequest{SessionID: sessionID, Prompt: prompt, IdempotencyKey: key})
		return promptAcceptedMsg{id: id, prompt: prompt, display: display, receipt: receipt, err: err}
	}
}

func cancelRunCmd(ctx context.Context, client api.Client, sessionID, runID string) tea.Cmd {
	return func() tea.Msg {
		if client == nil || runID == "" {
			return cancelRunResultMsg{err: errors.New("no active backend run")}
		}
		_, err := client.CancelRun(ctx, api.CancelRunRequest{SessionID: sessionID, RunID: runID})
		return cancelRunResultMsg{err: err}
	}
}

func respondInteractionCmd(ctx context.Context, client api.Client, request api.RespondInteractionRequest) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return interactionResultMsg{interactionID: request.InteractionID, err: errBackendUnavailable}
		}
		err := client.RespondInteraction(ctx, request)
		return interactionResultMsg{interactionID: request.InteractionID, err: err}
	}
}

func idempotencyKey() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err == nil {
		return hex.EncodeToString(data)
	}
	return fmt.Sprintf("tui-%d", time.Now().UnixNano())
}

func setApprovalModeCmd(ctx context.Context, client api.Client, session api.Session, mode string) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return approvalModeChangedMsg{err: errBackendUnavailable}
		}
		updated, err := client.UpdateSession(ctx, api.UpdateSessionRequest{SessionID: session.ID, ExpectedRevision: session.Revision, ApprovalMode: &mode})
		return approvalModeChangedMsg{session: updated, err: err}
	}
}

func workspaceStatusAPICmd(ctx context.Context, client api.Client) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return workspaceStatusMsg{info: workspaceState{err: errBackendUnavailable.Error()}}
		}
		status, err := client.WorkspaceStatus(ctx)
		if err != nil {
			return workspaceStatusMsg{info: workspaceState{err: err.Error()}}
		}
		return workspaceStatusMsg{info: workspaceState{branch: status.Branch, changed: status.Changed, ready: status.Ready, err: status.Error}}
	}
}

// refreshSession reloads the chat's metadata. Requests made while one is in
// flight collapse into a single follow-up.
func (m *Model) refreshSession() tea.Cmd {
	if m.refreshing {
		m.refreshAgain = true
		return nil
	}
	m.refreshing, m.refreshAgain = true, false
	return refreshSnapshotCmd(m.ctx, m.client, m.session.ID, m.sessionEpoch)
}

func (m Model) updateClient(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case clientReadyMsg:
		return m.updateReady(msg)
	case clientEventMsg:
		return m.updateEvent(msg)
	case snapshotRefreshMsg:
		if msg.epoch != m.sessionEpoch {
			return m, nil
		}
		m.refreshing = false
		if msg.err == nil {
			m.applySnapshot(msg.snapshot)
		}
		if m.refreshAgain {
			return m, m.refreshSession()
		}
	case promptAcceptedMsg:
		if m.active == nil || m.active.id != msg.id {
			return m, nil
		}
		if msg.err != nil {
			m.endTask()
			m.appendEntry(entryError, m.recoveryError(msg.err))
			return m, m.setPrompt(msg.display)
		}
		m.active.runID = msg.receipt.RunID
		if strings.TrimSpace(m.input.Value()) == strings.TrimSpace(msg.display) {
			m.resetComposer()
		}
	case cancelRunResultMsg:
		if msg.err != nil && m.active != nil {
			m.cancelling = false
			m.appendEntry(entryError, "Cancellation failed: "+msg.err.Error())
		}
	case interactionResultMsg:
		if msg.err != nil && msg.interactionID == m.pendingInteraction && m.approval != nil {
			m.approval.SetDeciding(false)
			m.approval.SetError(msg.err.Error())
		}
	}
	return m, nil
}

// updateReady opens the chat a connection was made for.
func (m Model) updateReady(msg clientReadyMsg) (Model, tea.Cmd) {
	if msg.epoch != m.sessionEpoch || m.quitting {
		if msg.subscription != nil {
			msg.subscription.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		m.appendEntry(entryError, "Backend connection failed: "+msg.err.Error())
		return m, nil
	}
	if m.subscription != nil {
		m.subscription.Close()
	}
	m.subscription = msg.subscription
	m.applyInitialize(msg.initialize)
	m.workspaceInfo = workspaceState{branch: msg.workspace.Branch, changed: msg.workspace.Changed, ready: msg.workspace.Ready, err: msg.workspace.Error}
	m.inputTokens, m.outputTokens, m.contextLimit = msg.usage.InputTokens, msg.usage.OutputTokens, msg.usage.ContextLimit
	if len(msg.snapshot.Runs) == 0 {
		m.inputTokens, m.outputTokens = 0, 0 // usage left over from another chat
	}
	history := m.transcriptFromMessages(msg.snapshot.Messages)
	m.used = m.used || len(msg.snapshot.Runs) > 0
	m.replaceTranscript(history)
	if m.resync {
		m.resync = false
	} else {
		for _, entry := range history {
			if entry.kind == entryUser {
				prompt, _ := composer.CleanUserPrompt(entry.content)
				m.rememberInput(prompt)
			}
		}
	}
	m.applySnapshot(msg.snapshot)
	m.noteLastRun(msg.snapshot.Runs)
	cmds := []tea.Cmd{waitClientEventCmd(m.subscription, m.sessionEpoch)}
	if m.pickSession {
		m.pickSession = false
		cmds = append(cmds, m.openSessions())
	}
	return m, tea.Batch(cmds...)
}

func (m Model) updateEvent(msg clientEventMsg) (Model, tea.Cmd) {
	if msg.epoch != m.sessionEpoch {
		return m, nil
	}
	if !msg.open {
		if msg.err == nil {
			return m, nil
		}
		var apiErr *api.Error
		if errors.As(msg.err, &apiErr) && apiErr.Code == api.CodeResyncRequired {
			if m.subscription != nil {
				m.subscription.Close()
				m.subscription = nil
			}
			m.flushDeltas()
			m.closeStream()
			m.sessionEpoch++
			m.resync, m.refreshing = true, false
			return m, initializeClientCmd(m.ctx, m.client, m.session.ID, m.sessionEpoch)
		}
		m.appendEntry(entryError, "Event stream stopped: "+msg.err.Error())
		return m, nil
	}
	next := waitClientEventCmd(m.subscription, m.sessionEpoch)
	event := msg.event
	stale := event.Cursor > 0 && event.Cursor <= m.cursor
	foreign := event.SessionID != "" && event.SessionID != m.session.ID
	otherRun := m.active != nil && m.active.runID != "" && event.RunID != "" && event.RunID != m.active.runID && runScopedEvent(event.Type)
	if stale || foreign || otherRun {
		return m, next
	}
	m.cursor = max(m.cursor, event.Cursor)
	m, cmd := m.applyAPIEvent(event)
	return m, tea.Batch(cmd, next)
}

func (m *Model) applyInitialize(value api.InitializeResult) {
	m.workspace = value.Workspace
	m.provider, m.modelName, m.providerEndpoint, m.credentialReady = value.Provider, value.Model, value.Endpoint, value.CredentialReady
	m.providers = append([]api.Provider(nil), value.Providers...)
	if m.provider == "" {
		m.provider = "unconfigured"
	}
}

// applySnapshot adopts a chat's metadata: settings, runs, agents, and pending
// questions. The conversation itself comes from events and is not touched, so
// a reload can never drop streamed text or redraw history.
func (m *Model) applySnapshot(snapshot api.SessionSnapshot) {
	m.session = snapshot.Session
	m.cursor = max(m.cursor, snapshot.AsOfCursor)
	m.agents = append([]api.Agent(nil), snapshot.Agents...)
	for _, run := range snapshot.Runs {
		if run.Status != "running" && run.Status != "queued" && run.Status != "cancelling" {
			if m.active != nil && m.active.runID == run.RunID && run.RunID != "" {
				m.finishRun(run)
			}
			continue
		}
		if m.active == nil {
			m.beginTask(taskAgent, run.RunID)
			m.todos = todosFromMessages(snapshot.Messages)
		} else if m.active.kind == taskAgent && m.active.runID == "" {
			m.active.runID = run.RunID
		}
	}
	if len(snapshot.PendingInteractions) > 0 && m.pendingInteraction == "" {
		m.openInteraction(snapshot.PendingInteractions[0])
	}
}

// noteLastRun tells a returning user how the previous run ended.
func (m *Model) noteLastRun(runs []api.Run) {
	if len(runs) == 0 || m.active != nil {
		return
	}
	switch last := runs[len(runs)-1]; last.Status {
	case "failed", "cancelled", "interrupted":
		m.addRunOutcome(last)
	}
}

func (m *Model) addRunOutcome(run api.Run) {
	switch run.Status {
	case "failed":
		message := strings.TrimSpace(run.Error)
		if message == "" {
			message = "Run failed."
		}
		m.appendEntry(entryError, message)
	case "cancelled":
		m.appendEntry(entryStatus, "Stopped. What should Supremo do instead?")
	case "interrupted":
		m.appendEntry(entryStatus, "The run was interrupted.")
	}
}

// addWorkSummary closes a run that changed files or ran commands with one line
// about what it did. Plain answers need none.
// shortcut: it is not saved, so a resumed chat does not show it; store it with the run if that is missed.
func (m *Model) addWorkSummary() {
	if m.active == nil {
		return
	}
	files, commands, added, removed := map[string]bool{}, 0, 0, 0
	for _, entry := range m.entries[min(m.active.first, len(m.entries)):] {
		if entry.kind != entryTool || entry.toolStatus == "running" {
			continue
		}
		switch family := toolFamilyFor(entry.tool); {
		case entry.tool == "execute_command":
			commands++
		case family == toolWrite && entry.toolStatus == "completed":
			files[prettyPath(parseToolArgs(entry.arguments).first("path"), m.workspace)] = true
			plus, minus := countDiff(entry.details)
			added, removed = added+plus, removed+minus
		}
	}
	if len(files)+commands == 0 {
		return
	}
	notes := []string{"Worked for " + firstNonEmpty(formatDuration(time.Since(m.active.started)), "0s")}
	if len(files) > 0 {
		notes = append(notes, fmt.Sprintf("edited %s (+%d -%d)", countOf(len(files), "file"), added, removed))
	}
	if commands > 0 {
		notes = append(notes, "ran "+countOf(commands, "command"))
	}
	if len(files) > 0 && m.workspaceInfo.branch != "" {
		notes = append(notes, "/diff to review")
	}
	m.appendEntry(entryWork, strings.Join(notes, " · "))
}

// finishRun settles everything the run left open and releases it.
func (m *Model) finishRun(run api.Run) {
	m.flushDeltas()
	m.closeStream()
	for i := m.settled; i < len(m.entries); i++ {
		if entry := &m.entries[i]; entry.kind == entryTool && entry.toolStatus == "running" {
			entry.toolStatus, entry.duration = "canceled", time.Since(entry.startTime)
		}
	}
	m.dirty = true
	if len(m.todos) > 0 {
		m.appendEntry(entryTodos, m.renderTodos(m.todos))
		m.entries[len(m.entries)-1].content = m.renderTodos(m.todos)
		m.todos = nil
	}
	m.addRunOutcome(run)
	if run.Status == "completed" {
		m.addWorkSummary()
	}
	m.endTask()
	switch run.Status {
	case "completed":
		m.brain.outcome, m.brain.outcomeAt = components.BrainDone, time.Now()
	case "failed":
		m.brain.outcome, m.brain.outcomeAt = components.BrainTroubled, time.Now()
	}
	m.pendingInteraction = ""
	if m.surface == surfaceApproval || m.surface == surfacePlanQuestion {
		m.closeSurface()
	}
}

// applyAPIEvent folds one backend event into the conversation.
func (m Model) applyAPIEvent(event api.Event) (Model, tea.Cmd) {
	if event.Type != api.EventAssistantChunk {
		// Keep buffered text ahead of whatever this event adds.
		m.flushDeltas()
	}
	switch event.Type {
	case api.EventAssistantChunk:
		chunk, _ := decodeEvent[api.AssistantChunk](event)
		m.retryAttempt = 0
		switch {
		case chunk.Event.Type == "text_delta" && chunk.Event.TextDelta != "":
			m.activityText = "Writing"
			return m, m.appendStreamingChunk(chunk.Event.TextDelta)
		case chunk.Event.Type == "reasoning_delta" && chunk.Event.ReasoningDelta != "":
			m.activityText = "Thinking"
			return m, m.appendThoughtChunk(chunk.Event.ReasoningDelta)
		}
	case api.EventUserMessage:
		// Prompts typed here are already shown; messages added during the run
		// appear where the run read them.
		if message, err := decodeEvent[api.CompletedMessage](event); err == nil && !m.readMessage(message.Content) && m.foreignRun {
			m.foreignRun = false
			m.appendEntry(entryUser, message.Content)
		}
	case api.EventAssistantMessage:
		message, _ := decodeEvent[api.CompletedMessage](event)
		m.finishAnswer(message.Content)
	case api.EventToolCall:
		if call, err := decodeEvent[api.ToolCall](event); err == nil {
			m.startTool(call.Tool, firstNonEmpty(event.CallID, call.CallID), call.Arguments)
		}
	case api.EventToolResult:
		if result, err := decodeEvent[api.ToolResult](event); err == nil {
			m.endTool(result)
		}
	case api.EventTodoWrite:
		if update, err := decodeEvent[api.TodoUpdate](event); err == nil {
			m.todos = update.Todos
		}
	case api.EventTurnStart, api.EventStepStart:
		m.activityText = "Thinking"
		return m, m.steer()
	case api.EventCompactionStart:
		m.activityText = "Summarizing older messages to make room"
	case api.EventCompactionEnd:
		m.activityText = "Thinking"
	case api.EventRetry:
		detail, _ := decodeEvent[api.RetryDetail](event)
		m.retryAttempt = max(1, detail.Attempt+1)
	case api.EventError:
		// Stopping a run surfaces as a provider error; the user asked for it.
		if detail, err := decodeEvent[api.ErrorDetail](event); err == nil && detail.Message != "" && !m.cancelling {
			m.retryAttempt = 0
			m.closeStream()
			m.appendEntry(entryError, detail.Message)
		}
	case api.EventRunQueued, api.EventRunStart:
		if m.active == nil {
			m.beginTask(taskAgent, event.RunID)
			m.foreignRun = event.Type == api.EventRunQueued
		} else if m.active.kind == taskAgent && m.active.runID == "" {
			m.active.runID = event.RunID
		}
	case api.EventRunEnd:
		run, _ := decodeEvent[api.Run](event)
		// The failure was already shown when its error event arrived.
		if last := len(m.entries) - 1; run.Status == "failed" && last >= 0 && m.entries[last].kind == entryError {
			run.Status = "reported"
		}
		var notice tea.Cmd
		if len(m.queue) == 0 && run.Status != "cancelled" {
			notice = m.notify(map[bool]string{true: "The answer is ready", false: "The run stopped with an error"}[run.Status == "completed"])
		}
		m.finishRun(run)
		return m.afterRun(tea.Batch(m.refreshSession(), workspaceStatusAPICmd(m.ctx, m.client), notice))
	case api.EventInteractionRequest:
		if request, err := decodeEvent[api.InteractionEvent](event); err == nil {
			m.openInteraction(api.Interaction{ID: request.InteractionID, SessionID: event.SessionID, RunID: request.RunID, Kind: request.Kind, Status: "pending", Data: request.Data})
			return m, m.notify("Waiting for your answer")
		}
	case api.EventInteractionResolve:
		if resolved, err := decodeEvent[api.InteractionEvent](event); err == nil && resolved.InteractionID == m.pendingInteraction {
			m.pendingInteraction = ""
			if m.surface == surfaceApproval || m.surface == surfacePlanQuestion {
				return m, m.closeSurface()
			}
		}
	case api.EventPlanMode:
		if update, err := decodeEvent[api.PlanModeUpdate](event); err == nil {
			m.session.PlanMode = update.Active
		}
	case api.EventUsage:
		if detail, err := decodeEvent[api.UsageDetail](event); err == nil {
			m.inputTokens, m.outputTokens = detail.Usage.InputTokens, detail.Usage.OutputTokens
			if detail.Usage.ContextLimit > 0 {
				m.contextLimit = detail.Usage.ContextLimit
			}
		}
	case api.EventSessionUpdated:
		if update, err := decodeEvent[api.SessionMetadata](event); err == nil && update.ID == m.session.ID {
			m.session.Name, m.session.Status, m.session.Revision, m.session.UpdatedAt = update.Name, update.Status, update.Revision, update.UpdatedAt
		}
	case api.EventSubagentDescriptor, api.EventSubagentQueued, api.EventSubagentRunStart, api.EventSubagentRunEnd:
		return m, m.refreshSession()
	}
	return m, nil
}

func (m *Model) startTool(tool, callID, arguments string) {
	m.retryAttempt = 0
	m.closeStream()
	if tool == "todo_write" {
		m.todos = components.ParseTodos(arguments)
		return
	}
	m.activityText = "Working"
	m.addEntry(newToolEntry(tool, callID, arguments))
}

func (m *Model) endTool(result api.ToolResult) {
	m.retryAttempt = 0
	if result.ToolName == "todo_write" {
		if items := components.ParseTodos(result.Content); len(items) > 0 {
			m.todos = items
		}
		return
	}
	index := m.runningTool(result.ToolName, result.ToolCallID)
	if index < 0 {
		m.closeStream()
		m.addEntry(newToolEntry(result.ToolName, result.ToolCallID, ""))
		index = len(m.entries) - 1
	}
	entry := &m.entries[index]
	entry.duration = time.Since(entry.startTime)
	status := "completed"
	if result.IsError || toolResultFailed(result.Content) {
		status = "failed"
	}
	finishTool(entry, status, result.Content)
	m.dirty = true
	switch toolFamilyFor(entry.tool) {
	case toolWrite, toolDelete, toolRename:
		if entry.toolStatus == "completed" {
			m.showChange()
		}
	}
}

// runningTool finds the open row of a call. Settled rows are never revisited.
func (m Model) runningTool(tool, callID string) int {
	for index := m.settled; index < len(m.entries); index++ {
		entry := m.entries[index]
		if entry.kind == entryTool && entry.toolStatus == "running" && (callID != "" && entry.toolCallID == callID || callID == "" && entry.tool == tool) {
			return index
		}
	}
	return -1
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func decodeEvent[T any](event api.Event) (T, error) {
	var value T
	err := json.Unmarshal(event.Data, &value)
	return value, err
}

func runScopedEvent(kind string) bool {
	switch kind {
	case api.EventAssistantMessage, api.EventAssistantChunk, api.EventToolCall, api.EventToolResult,
		api.EventTurnStart, api.EventTurnEnd, api.EventStepStart, api.EventStepEnd,
		api.EventUsage, api.EventRetry, api.EventError, api.EventFinish, api.EventCompactionStart, api.EventCompactionEnd,
		api.EventRunStart, api.EventRunEnd, api.EventInteractionRequest, api.EventInteractionResolve:
		return true
	default:
		return false
	}
}

// openInteraction asks the user what a paused run is waiting for.
func (m *Model) openInteraction(interaction api.Interaction) {
	switch interaction.Kind {
	case "approval":
		var data api.ApprovalRequestData
		if json.Unmarshal(interaction.Data, &data) != nil {
			return
		}
		arguments := string(data.Arguments)
		var encoded string
		if json.Unmarshal(data.Arguments, &encoded) == nil && strings.TrimSpace(encoded) != "" {
			arguments = encoded
		}
		m.closeSurface()
		m.approval = approval.NewApprovalModel(data.Tool, cleanText(approvalJSON(arguments)), m.styles)
		m.approval.SetSessionLabel(cleanText(data.SessionLabel))
		m.openSurface(surfaceApproval)
	case "question":
		var request api.QuestionRequest
		if json.Unmarshal(interaction.Data, &request) != nil {
			return
		}
		m.closeSurface()
		m.planQuestion = plan.NewPlanQuestionModel(request, m.styles, m.textWidth())
		m.openSurface(surfacePlanQuestion)
	default:
		return
	}
	m.pendingInteraction = interaction.ID
	m.dirty = true
}

func toolResultFailed(content string) bool {
	var value any
	if json.Unmarshal([]byte(content), &value) != nil {
		return strings.HasPrefix(content, "Error: ")
	}
	var failed func(any) (bool, bool)
	failed = func(value any) (bool, bool) {
		object, ok := value.(map[string]any)
		if !ok {
			return false, false
		}
		if success, ok := object["success"].(bool); ok {
			return !success, true
		}
		if status, ok := object["status"].(string); ok {
			switch strings.ToLower(status) {
			case "failed", "denied", "canceled", "cancelled", "timed_out":
				return true, true
			case "completed", "success", "succeeded":
				return false, true
			}
		}
		for _, key := range []string{"result", "data", "payload"} {
			if nested, exists := object[key]; exists {
				if result, known := failed(nested); known {
					return result, true
				}
			}
		}
		return false, false
	}
	result, _ := failed(value)
	return result
}

func todosFromMessages(messages []api.Message) []api.TodoItem {
	var latest []api.TodoItem
	for _, message := range messages {
		if message.Role != "tool" {
			continue
		}
		if items := components.ParseTodos(messageText(message)); len(items) > 0 {
			latest = items
		}
	}
	return latest
}
