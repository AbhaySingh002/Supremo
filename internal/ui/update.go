package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/commands"
	"github.com/AbhaySingh002/supremo/internal/ui/approval"
	"github.com/AbhaySingh002/supremo/internal/ui/composer"
	"github.com/AbhaySingh002/supremo/internal/ui/plan"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
	"github.com/AbhaySingh002/supremo/internal/ui/terminal"
)

type commandResultMsg struct {
	id             int
	input          string
	session        api.Session
	intent         commands.Intent
	snapshot       *api.SessionSnapshot
	initialize     *api.InitializeResult
	followupPrompt string
	switchSession  bool
	trustWorkspace bool
	output         string
	err            error
}

type workspaceStatusMsg struct{ info workspaceState }

type approvalModeChangedMsg struct {
	session api.Session
	err     error
}

type terminationDeadlineMsg struct{}

// exitWindow is how long the first Ctrl+C or Ctrl+D waits for the second.
const exitWindow = 2 * time.Second

// typingPause is how long the keyboard must rest before an approval that
// interrupted typing accepts keys, so half a sentence cannot approve a command.
const typingPause = 500 * time.Millisecond

// Update handles one message, then brings the conversation pane up to date.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	if m.quitting {
		return m, tea.Batch(cmd, tea.Quit)
	}
	cmd = tea.Batch(cmd, m.welcomeBrowser())
	m.refresh()
	if m.busy() {
		cmd = tea.Batch(cmd, m.startSpinner())
	}
	return m, cmd
}

// refresh fits the conversation pane to the space the rest of the screen
// leaves it.
func (m *Model) refresh() {
	m.refreshBrain(false)
	m.refreshChanges()
	if m.modal() {
		return
	}
	m.feedRows = m.screen().feedRows
	m.refreshFeed(m.feedRows)
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.updateKey(msg)
	case tea.PasteMsg:
		return m.updatePaste(msg)
	case terminal.ClipboardPasteMsg:
		if msg.Err != nil {
			m.hint = "Paste failed: " + msg.Err.Error()
			return m, nil
		}
		return m.updatePaste(tea.PasteMsg{Content: msg.Text})
	case InterruptMsg:
		return m.interrupt(msg.Terminate)
	case terminationDeadlineMsg:
		if m.quitWhenIdle {
			return m.quit()
		}
		return m, nil

	case tea.MouseMsg:
		return m.updateMouse(msg)
	case tea.WindowSizeMsg:
		if msg.Width != m.width {
			m.resetFeed()
		}
		m.width, m.height = msg.Width, msg.Height
		if m.surface == surfaceChanges && !m.sideBeside() {
			return m, m.closeSurface() // the panel has no room any more
		}
		m.layout()
		if m.surface == surfaceDiff && m.diffText != "" {
			return m, m.renderDiffCmd()
		}
		return m, nil
	case tea.BackgroundColorMsg:
		if applyTheme(msg) {
			m.restyle()
		}
		return m, nil
	case tea.FocusMsg:
		m.terminalFocused = true
		return m, nil
	case tea.BlurMsg:
		m.terminalFocused = false
		return m, nil
	case spinner.TickMsg:
		return m.updateSpinner(msg)
	case streamFlushMsg:
		m.deltas.ticking = false
		m.flushDeltas()
		return m, nil

	case clientReadyMsg, clientEventMsg, promptAcceptedMsg, cancelRunResultMsg, interactionResultMsg, snapshotRefreshMsg:
		return m.updateClient(msg)
	case commandResultMsg:
		return m.updateCommandResult(msg)
	case terminal.ShellResultMsg:
		return m.updateShellResult(msg)
	case approvalModeChangedMsg:
		if msg.err != nil {
			m.appendEntry(entryError, "set approval mode: "+msg.err.Error())
			return m, nil
		}
		m.session = msg.session
		return m, nil
	case workspaceStatusMsg:
		m.workspaceInfo = msg.info
		return m, nil

	case sessionsLoadedMsg, sessionDeletedMsg, sideAnswerMsg, kryptonResultMsg, workspaceDiffLoadedMsg, diffRenderedMsg, artifactLoadedMsg:
		return m.updateDialogResult(msg)
	case browserUndecidedMsg, browserStatusMsg, browserProgressMsg, browserDoneMsg:
		return m.updateBrowser(msg)
	case plan.PlanDecisionCompletedMsg:
		answers, _ := json.Marshal(answersFromMap(msg.Answers))
		interactionID := m.pendingInteraction
		if m.planQuestion != nil {
			for _, question := range m.planQuestion.Request().Questions {
				own := msg.Answers[question.ID]
				// What the user tells a stuck run is a message like any other.
				if question.ID == "continue" && own != "" && !slices.ContainsFunc(question.Options, func(o api.QuestionOption) bool { return o.Label == own }) {
					m.queue = append(m.queue, queuedMessage{text: own, prompt: own, sent: true})
				}
			}
		}
		cmds := []tea.Cmd{m.closeSurface(), respondInteractionCmd(m.ctx, m.client, api.RespondInteractionRequest{SessionID: m.session.ID, InteractionID: interactionID, Answers: answers})}
		return m, tea.Batch(cmds...)
	case plan.PlanDecisionCancelledMsg:
		focus := m.closeSurface()
		if m.active == nil {
			return m, focus
		}
		m, cmd := m.interrupt(false)
		return m, tea.Batch(focus, cmd)
	case steerResultMsg:
		return m.updateSteer(msg)
	case selectors.SelectedMsg, selectors.EditMsg, selectors.DeleteMsg, selectors.DismissedMsg:
		return m.updateSelection(msg)
	case modelCatalogMsg, credentialSubmittedMsg, credentialCancelledMsg, providerConfiguredMsg, providerDeletedMsg:
		return m.updateProvider(msg)
	case mentionCatalogMsg:
		m.mentionCatalog = msg.items
		if m.mentionOpen {
			m.filterMentions()
		}
		return m, nil
	}
	return m.updateFocused(msg)
}

// updateFocused passes component-internal messages, such as cursor blinks, to
// whatever owns input.
func (m Model) updateFocused(msg tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case m.selector != nil:
		*m.selector, cmd = m.selector.Update(msg)
	case m.credential != nil:
		cmd = m.credential.Update(msg)
	case m.surface == surfaceSideQuestion:
		m.side.input, cmd = m.side.input.Update(msg)
	case m.surface == surfaceFind:
		m.find.input, cmd = m.find.input.Update(msg)
	case m.surface == surfaceKrypton:
		m.overlayInput, cmd = m.overlayInput.Update(msg)
	case m.surface == surfaceNone:
		m.input, cmd = m.input.Update(msg)
	}
	return m, cmd
}

func (m Model) updatePaste(msg tea.PasteMsg) (Model, tea.Cmd) {
	if m.surface == surfaceNone {
		return m, m.insertPastedText(msg.Content)
	}
	if m.surface == surfaceFind {
		return m.typeInFind(msg)
	}
	return m.updateFocused(msg)
}

func (m Model) updateSpinner(msg spinner.TickMsg) (Model, tea.Cmd) {
	m.spinnerTicking = false
	m.refreshBrain(true)
	if !m.busy() {
		return m, nil
	}
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	// A nil command means the spinner dropped a stale tick; its own loop is
	// still running, so do not start a second one.
	m.spinnerTicking = true
	// Running tools and an open thought show the working icon.
	for _, entry := range m.entries[min(m.settled, len(m.entries)):] {
		if entry.kind == entryTool && entry.toolStatus == "running" || entry.kind == entryThought && entry.streaming {
			m.dirty = true
		}
	}
	return m, cmd
}

// quit stops what is running and leaves.
func (m Model) quit() (Model, tea.Cmd) {
	m.flushDeltas()
	m.closeStream()
	for i := range m.entries {
		if m.entries[i].toolStatus == "running" {
			m.entries[i].toolStatus = "canceled"
		}
	}
	m.endTask()
	m.surface, m.quitting = surfaceNone, true
	if m.subscription != nil {
		m.subscription.Close()
		m.subscription = nil
	}
	return m, nil
}

// interrupt stops the active run. With nothing running it quits, asking for a
// second press first unless the process was told to terminate.
func (m Model) interrupt(terminate bool) (Model, tea.Cmd) {
	if m.active == nil {
		if terminate || time.Since(m.exitArmed) < exitWindow {
			return m.quit()
		}
		m.exitArmed = time.Now()
		m.hint = "Press Ctrl+C again to exit."
		return m, nil
	}
	m.flushDeltas()
	var cmd tea.Cmd
	if m.active.kind == taskAgent && m.active.runID != "" {
		cmd = cancelRunCmd(m.ctx, m.client, m.session.ID, m.active.runID)
	} else {
		m.active.cancel()
	}
	m.cancelling = true
	if terminate {
		m.quitWhenIdle = true
		cmd = tea.Batch(cmd, tea.Tick(exitWindow, func(time.Time) tea.Msg { return terminationDeadlineMsg{} }))
	}
	return m, cmd
}

func (m Model) updateKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	m.hint, m.feed.selection = "", nil
	if msg.String() == "ctrl+z" && key.Matches(msg, m.keys.Composer.Suspend) {
		return m, tea.Suspend
	}
	if m.surface != surfaceNone && m.surface != surfaceDiff && msg.String() == "ctrl+c" {
		if m.active != nil {
			return m.interrupt(false)
		}
		if m.surface == surfaceSideQuestion {
			return m, m.closeSide()
		}
		return m, m.closeSurface()
	}
	switch m.surface {
	case surfaceNone:
		return m.updateComposerKey(msg)
	case surfacePlanQuestion:
		var cmd tea.Cmd
		if m.planQuestion != nil {
			m.planQuestion, cmd = m.planQuestion.Update(msg)
		}
		return m, cmd
	case surfaceApproval:
		return m.updateApprovalKey(msg)
	case surfaceDiff:
		if key.Matches(msg, m.keys.Viewer.Close) {
			return m, m.closeSurface()
		}
		cmd := scrollViewer(&m.diffViewport, msg, m.keys.Viewer)
		return m, cmd
	case surfaceSideQuestion:
		return m.updateSideKey(msg)
	case surfaceFind:
		return m.updateFindKey(msg)
	case surfaceChanges:
		return m.updateChangesKey(msg)
	case surfaceKrypton:
		return m.updateOverlayKey(msg)
	case surfaceBrowser:
		return m.updateBrowserKey(msg)
	case surfaceHelp:
		if keyIs(msg, "esc", "f1", "q") {
			return m, m.closeSurface()
		}
		return m, nil
	}
	if m.selector == nil && m.credential == nil && keyIs(msg, "esc") {
		return m, m.closeSurface()
	}
	return m.updateFocused(msg)
}

// toggleDetail switches the conversation between compact rows and everything:
// full tool output, invocations, and reasoning.
func (m *Model) toggleDetail() tea.Cmd {
	m.feed.expanded = !m.feed.expanded
	m.resetFeed()
	if !m.feed.expanded {
		return nil
	}
	return m.loadMissingDetails(m.entries...)
}

// toggleCommands opens the list of every command, or closes it again.
func (m *Model) toggleCommands() tea.Cmd {
	switch value := m.input.Value(); {
	case m.paletteOpen:
		if m.paletteOpen = false; value == "/" {
			m.resetComposer()
		}
		return nil
	case value != "" && value != "/":
		m.hint = "Send or clear the prompt first, then press ctrl+p."
		return nil
	}
	return tea.Batch(m.setPrompt("/"), m.updatePalette())
}

func (m Model) updateComposerKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	empty := m.input.Value() == ""
	switch {
	case msg.String() == "ctrl+c":
		if m.active == nil && !empty {
			m.resetComposer()
			return m, nil
		}
		return m.interrupt(false)
	case msg.String() == "ctrl+d" && empty:
		if m.active != nil {
			m.hint = "Stop the run with Esc before leaving."
			return m, nil
		}
		return m.interrupt(false)
	case key.Matches(msg, m.keys.Composer.Transcript):
		return m, m.toggleDetail()
	case key.Matches(msg, m.keys.Composer.Redraw):
		return m, tea.ClearScreen
	case key.Matches(msg, m.keys.Composer.Commands):
		return m, m.toggleCommands()
	case key.Matches(msg, m.keys.Composer.Plans) && !m.paletteOpen && !m.mentionOpen:
		return m, setPlanModeCmd(m.ctx, m.client, m.session, !m.session.PlanModeActive())
	case key.Matches(msg, m.keys.Composer.ToggleMode):
		return m, m.cycleApprovalMode()
	case key.Matches(msg, m.keys.Composer.Help):
		m.openSurface(surfaceHelp)
		return m, nil
	case key.Matches(msg, m.keys.Composer.History):
		m.searchHistory()
		return m, nil
	case key.Matches(msg, m.keys.Composer.Find):
		return m, m.openFind("")
	case key.Matches(msg, m.input.KeyMap.Paste):
		return m, terminal.ReadClipboardCmd()
	case key.Matches(msg, m.keys.Composer.PgUp):
		m.scrollBy(-max(1, m.feedRows-2))
		return m, nil
	case key.Matches(msg, m.keys.Composer.PgDown):
		m.scrollBy(max(1, m.feedRows-2))
		return m, nil
	case key.Matches(msg, m.keys.Composer.Oldest), empty && msg.String() == "home":
		m.scrollToOldest()
		return m, nil
	case key.Matches(msg, m.keys.Composer.Newest), empty && msg.String() == "end":
		m.scrollToNewest()
		return m, nil
	}
	if m.mentionOpen {
		if handled, cmd := m.updateMentionKey(msg); handled {
			return m, cmd
		}
	}
	if m.paletteOpen {
		switch {
		case keyIs(msg, "up", "down"):
			var cmd tea.Cmd
			m.palette, cmd = m.palette.Update(msg)
			return m, cmd
		case keyIs(msg, "tab"), keyIs(msg, "enter") && !m.exactCommandInput():
			cmd := m.completeSelectedCommand()
			if _, _, err := m.registry.Parse(m.input.Value()); keyIs(msg, "enter") && err == nil {
				return m.submitInput() // nothing more to fill in
			}
			return m, cmd
		case keyIs(msg, "esc"):
			m.paletteOpen = false
			return m, nil
		}
	}
	switch {
	case keyIs(msg, "esc"):
		if m.active != nil {
			return m.interrupt(false)
		}
		if m.feed.reading {
			m.scrollToNewest()
		} else if m.planDraft {
			m.setPlanDraft(false)
		}
		return m, nil
	case keyIs(msg, "up") && empty && len(m.queue) > 0:
		return m, m.takeBack()
	case isNewlineKey(msg, m.keys):
		m.input.InsertString("\n")
		m.resizeComposer()
		return m, tea.Batch(m.updatePalette(), m.updateMentionMenu())
	case key.Matches(msg, m.keys.Composer.Submit), keyIs(msg, "enter"):
		if m.checkBackslashNewline() {
			return m, tea.Batch(m.updatePalette(), m.updateMentionMenu())
		}
		return m.submitInput()
	case keyIs(msg, "tab"):
		if m.sideBeside() {
			return m, m.focusPanel()
		}
		return m, nil
	}
	if handled, cmd := m.navigateInputHistory(msg); handled {
		return m, cmd
	}
	if keyIs(msg, "up") && m.moveComposerVisualCursor(-1) || keyIs(msg, "down") && m.moveComposerVisualCursor(1) {
		return m, nil
	}
	value := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.resizeComposer()
	if m.input.Value() == value {
		return m, tea.Batch(cmd, m.updateMentionMenu())
	}
	m.lastTyped = time.Now()
	m.resetHistoryCursor()
	return m, tea.Batch(cmd, m.updatePalette(), m.updateMentionMenu())
}

// isNewlineKey accepts every way terminals report a modified Enter.
func isNewlineKey(msg tea.KeyPressMsg, keys KeyMap) bool {
	if key.Matches(msg, keys.Composer.Newline) || msg.Code == '\n' || msg.Text == "\n" {
		return true
	}
	return msg.Code == tea.KeyEnter && msg.Mod&(tea.ModShift|tea.ModAlt|tea.ModCtrl|tea.ModSuper|tea.ModMeta) != 0
}

func (m *Model) cycleApprovalMode() tea.Cmd {
	next := map[string]string{"strict": "batman", "batman": "superman"}[m.session.ApprovalMode]
	if next == "" {
		next = "strict"
	}
	return setApprovalModeCmd(m.ctx, m.client, m.session, next)
}

func (m Model) updateApprovalKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	if m.approval == nil {
		return m, nil
	}
	if time.Since(m.lastTyped) < typingPause {
		m.lastTyped = time.Now()
		return m, nil
	}
	if m.approval.IsDeciding() {
		if keyIs(msg, "esc") {
			m.approval.SetDeciding(false)
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.approval, cmd = m.approval.Update(msg)
	if cmd == nil || m.approval.IsEditing() {
		return m, cmd
	}
	action, ok := cmd().(approval.ApprovalActionMsg)
	if !ok {
		return m, cmd
	}
	request := api.RespondInteractionRequest{SessionID: m.session.ID, InteractionID: m.pendingInteraction, Decision: "approve"}
	switch action.Action {
	case "edit":
		var object map[string]any
		if err := json.Unmarshal([]byte(action.Arguments), &object); err != nil {
			m.approval.SetError("Arguments must be a JSON object: " + err.Error())
			return m, nil
		}
		request.Decision, request.RevisedInput = "edit", json.RawMessage(action.Arguments)
	case "deny":
		request.Decision, request.Reason = "deny", "denied in Supremo TUI"
	}
	request.ForSession = action.Action == "session"
	m.approval.SetDeciding(true)
	return m, respondInteractionCmd(m.ctx, m.client, request)
}

func approvalJSON(arguments string) string {
	if start := strings.Index(arguments, "{"); start >= 0 {
		return arguments[start:]
	}
	return "{}"
}

func (m Model) submitInput() (Model, tea.Cmd) {
	input := strings.TrimSpace(m.input.Value())
	if input == "" {
		return m, nil
	}
	m.rememberInput(input)
	m.scrollToNewest()
	if commandIs(input, "/exit") {
		m.resetComposer()
		return m.interrupt(true)
	}
	if m.active != nil {
		return m.submitWhileRunning(input)
	}
	if m.planDraft {
		switch {
		case input == "/cancel":
			m.setPlanDraft(false)
			return m, nil
		case !strings.HasPrefix(input, "/") && !strings.HasPrefix(input, "!"):
			input = "/plan " + input
		}
		if planObjectiveCommand(input) {
			m.planDraft = false
			return m, m.startCommand(input)
		}
	}
	if command, ok := strings.CutPrefix(input, "!"); ok {
		if command = strings.TrimSpace(command); command == "" {
			m.hint = "Type a shell command after !"
			return m, nil
		}
		return m, m.startShell(command)
	}
	if !strings.HasPrefix(input, "/") {
		return m, m.startTask(input)
	}
	if handled, cmd := m.localCommand(input); handled {
		return m, cmd
	}
	return m, m.startCommand(input)
}

// submitWhileRunning gives messages to the active run and allows the
// commands that make sense during one.
func (m Model) submitWhileRunning(input string) (Model, tea.Cmd) {
	respond := func(request api.RespondInteractionRequest) tea.Cmd {
		request.SessionID, request.InteractionID = m.session.ID, m.pendingInteraction
		return respondInteractionCmd(m.ctx, m.client, request)
	}
	if !strings.HasPrefix(input, "/") && !strings.HasPrefix(input, "!") {
		m.resetComposer()
		return m, m.addMessage(input)
	}
	switch strings.Fields(input)[0] {
	case "/cancel":
		m.resetComposer()
		return m.interrupt(false)
	case "/approve":
		m.resetComposer()
		return m, respond(api.RespondInteractionRequest{Decision: "approve"})
	case "/deny":
		m.resetComposer()
		return m, respond(api.RespondInteractionRequest{Decision: "deny", Reason: strings.TrimSpace(strings.TrimPrefix(input, "/deny"))})
	case "/btw", "/help", "/diff", "/changes", "/find", "/quiet", "/copy", "/tasks", "/browser":
		if handled, cmd := m.localCommand(input); handled {
			return m, cmd
		}
	case "/strict", "/batman", "/superman", "/mode", "/activity", "/tools", "/usage", "/context", "/doctor", "/debug", "/export":
		m.resetComposer()
		m.appendEntry(entryCommand, input)
		return m, executeCommandCmd(m.ctx, m.client, m.registry, m.session, m.trusted, input, 0)
	}
	m.paletteOpen = false
	m.hint = strings.Fields(input)[0] + " has to wait for the current run. Press esc to stop it."
	if _, _, err := m.registry.Parse(input); err != nil {
		m.hint = parseUserError(err.Error()).Title
	}
	return m, nil
}

// localCommand runs commands that only open a dialog in this frontend.
func (m *Model) localCommand(input string) (bool, tea.Cmd) {
	fields := strings.Fields(input)
	alone := len(fields) == 1
	switch {
	case fields[0] == "/auth":
		provider, ok := m.providerChoice(m.provider)
		if !ok {
			m.hint = "Select a provider with /provider before adding a credential."
			return true, nil
		}
		m.resetComposer()
		return true, m.openCredential(newCredentialSetup(provider, m.styles))
	case input == "/plan":
		m.setPlanDraft(!m.planDraft)
		return true, nil
	case fields[0] == "/resume" && alone, input == "/session", input == "/session list":
		m.resetComposer()
		return true, m.openSessions()
	case input == "/delete-session":
		m.resetComposer()
		open := m.openSessions()
		m.catalogNote = "Move to a chat and press ctrl+d to delete it."
		return true, open
	case input == "/tasks":
		m.resetComposer()
		m.appendEntry(entryCommand, input)
		m.appendEntry(entryStatus, m.tasksText())
		return true, nil
	case fields[0] == "/btw":
		m.resetComposer()
		return true, m.openSide(strings.TrimSpace(strings.TrimPrefix(input, "/btw")))
	case input == "/krypton":
		m.resetComposer()
		m.openSurface(surfaceKrypton)
		m.overlayInput.Placeholder = "Type KRYPTON to confirm"
		return true, m.overlayInput.Focus()
	case fields[0] == "/provider" && alone:
		m.resetComposer()
		m.openProviderSelector()
		return true, nil
	case fields[0] == "/provider" && strings.EqualFold(fields[1], customProviderID):
		m.resetComposer()
		return true, m.openCredential(newCustomCredentialSetup(m.styles))
	case fields[0] == "/provider":
		provider, ok := m.providerChoice(fields[1])
		if !ok || provider.Configured {
			return false, nil
		}
		if len(fields) >= 3 {
			provider.Endpoint = fields[2]
		}
		m.resetComposer()
		return true, m.openCredential(newCredentialSetup(provider, m.styles))
	case input == "/copy":
		m.resetComposer()
		return true, m.copyLastAssistantResponse()
	case input == "/browser":
		m.resetComposer()
		return true, m.openBrowser()
	case fields[0] == "/browser" && len(fields) == 2 && browserCommands[fields[1]] != "":
		m.resetComposer()
		changed, cmd := m.runBrowser(browserCommands[fields[1]])
		*m = changed
		return true, cmd
	case input == "/changes":
		m.resetComposer()
		return true, m.toggleChanges()
	case input == "/quiet":
		m.resetComposer()
		m.feed.quiet, m.feed.expanded = !m.feed.quiet, false
		m.resetFeed()
		return true, nil
	case fields[0] == "/find":
		m.resetComposer()
		return true, m.openFind(strings.TrimSpace(strings.TrimPrefix(input, "/find")))
	case input == "/diff":
		m.resetComposer()
		return true, loadWorkspaceDiffCmd(m.ctx, m.client)
	case input == "/mode":
		m.resetComposer()
		return true, m.cycleApprovalMode()
	case input == "/help":
		m.resetComposer()
		m.openSurface(surfaceHelp)
		return true, nil
	case input == "/model" || input == "/models" || input == "/models refresh":
		m.resetComposer()
		m.openSurface(surfaceModel)
		m.catalogBusy, m.catalogNote = true, ""
		return true, listModelsCmd(m.ctx, m.client, true)
	}
	return false, nil
}

func planObjectiveCommand(input string) bool {
	parts := strings.Fields(input)
	if len(parts) < 2 || parts[0] != "/plan" {
		return false
	}
	if len(parts) > 2 {
		return true
	}
	switch parts[1] {
	case "status", "show", "execute", "resume", "cancel":
		return false
	}
	return true
}

func (m *Model) startTask(input string) tea.Cmd {
	if m.client != nil && !m.credentialReady {
		m.appendEntry(entryError, "A valid API key is required. Run /auth to enter one securely.")
		return nil
	}
	attachments, warnings := composer.LoadMentionAttachments(m.workspace, composer.MentionPaths(input))
	task := m.beginTask(taskAgent, "")
	m.todos, m.used = nil, true
	m.activityText = "Thinking"
	m.appendEntry(entryUser, input)
	for _, warning := range warnings {
		m.appendEntry(entryStatus, "@ "+warning)
	}
	return submitPromptCmd(task.ctx, m.client, m.session.ID, composer.PromptWithAttachments(input, attachments), input, task.id)
}

func (m *Model) startCommand(input string) tea.Cmd {
	task := m.beginTask(taskCommand, "")
	m.resetComposer()
	m.appendEntry(entryCommand, input)
	return executeCommandCmd(task.ctx, m.client, m.registry, m.session, m.trusted, input, task.id)
}

func (m *Model) startShell(command string) tea.Cmd {
	task := m.beginTask(taskShell, "")
	m.resetComposer()
	m.activityText = "Running"
	arguments, _ := json.Marshal(map[string]string{"command": command})
	m.addEntry(newToolEntry("local_shell", "", string(arguments)))
	return terminal.RunShellCmd(task.ctx, m.workspace, command, task.id)
}

func (m Model) updateShellResult(msg terminal.ShellResultMsg) (Model, tea.Cmd) {
	if m.active == nil || m.active.id != msg.ID {
		return m, nil
	}
	m.endTask()
	status, details := "completed", ""
	switch {
	case msg.Err != nil:
		status, details = "failed", msg.Err.Error()
	default:
		var parts []string
		for _, stream := range [][]byte{msg.Output.Stdout, msg.Output.Stderr} {
			if text := strings.TrimRight(string(stream), "\n"); text != "" {
				parts = append(parts, text)
			}
		}
		details = strings.Join(append(parts, fmt.Sprintf("exit %d", msg.Output.ExitCode)), "\n")
		if msg.Output.Canceled {
			status = "canceled"
		} else if msg.Output.TimedOut {
			status = "timed out"
		} else if msg.Output.ExitCode != 0 {
			status = "failed"
		}
	}
	if index := m.runningTool("local_shell", ""); index >= 0 {
		entry := &m.entries[index]
		entry.toolStatus, entry.details, entry.duration = status, safeText(details), time.Since(entry.startTime)
		m.dirty = true
	}
	return m.afterRun(workspaceStatusAPICmd(m.ctx, m.client))
}

// afterRun continues with whatever was waiting for the finished work.
func (m Model) afterRun(cmd tea.Cmd) (Model, tea.Cmd) {
	if m.quitWhenIdle {
		return m.quit()
	}
	if len(m.queue) == 0 || m.active != nil { // a command used during a run ends no run
		return m, cmd
	}
	next := m.queue[0]
	m.queue = m.queue[1:]
	for i := range m.queue {
		m.queue[i].sent = false // the run ended without reading them
	}
	return m, tea.Batch(cmd, m.startTask(next.text))
}

func (m Model) updateCommandResult(msg commandResultMsg) (Model, tea.Cmd) {
	if msg.id != 0 {
		if m.active == nil || m.active.id != msg.id {
			return m, nil
		}
		m.endTask()
	}
	if msg.initialize != nil {
		m.applyInitialize(*msg.initialize)
	}
	if msg.session.ID != "" && !msg.switchSession {
		m.session = msg.session
	}
	if msg.err != nil {
		m.appendEntry(entryError, m.recoveryError(msg.err))
		return m.afterRun(nil)
	}
	if msg.trustWorkspace {
		if m.trustWorkspace != nil {
			if err := m.trustWorkspace(); err != nil {
				m.appendEntry(entryError, "trust workspace: "+err.Error())
				return m, nil
			}
		}
		m.trusted = true
	}
	if msg.switchSession {
		return m, m.switchSession(msg.session)
	}
	if msg.snapshot != nil {
		// The conversation itself changed: /clear and /reset.
		m.applySnapshot(*msg.snapshot)
		m.replaceTranscript(m.transcriptFromMessages(msg.snapshot.Messages))
		m.inputTokens, m.outputTokens = 0, 0
	}
	if msg.output != "" {
		m.appendEntry(entryStatus, msg.output)
	}
	if msg.followupPrompt != "" {
		return m, m.startTask(msg.followupPrompt)
	}
	return m.afterRun(workspaceStatusAPICmd(m.ctx, m.client))
}

func (m *Model) copyLastAssistantResponse() tea.Cmd {
	for i := len(m.entries) - 1; i >= 0; i-- {
		if m.entries[i].kind == entryAssistant {
			m.hint = "Copied the last response."
			return terminal.CopyTextCmd(m.entries[i].content)
		}
	}
	m.hint = "There is no response to copy yet."
	return nil
}

func (m Model) recoveryError(err error) string {
	message := strings.ToLower(err.Error())
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case api.CodeProviderAuth:
			return "The provider rejected the configured credential. Run /auth to replace it securely."
		case api.CodeProviderDown, api.CodeProviderRateLimit:
			return "The provider is temporarily unavailable. Retry or switch providers. Details: " + apiErr.Message
		case api.CodeContextLimit:
			return "The request exceeded the model context limit after compaction. Details: " + apiErr.Message
		case api.CodeCancelled:
			return "Run cancelled."
		}
	}
	if strings.Contains(message, "invalid response") {
		return "Supremo rejected malformed model output after one safe format-repair retry; no new tool ran. Try again or switch models with /provider. Details: " + err.Error()
	}
	return err.Error()
}

func commandIs(input, name string) bool {
	parts := strings.Fields(input)
	return len(parts) > 0 && parts[0] == name
}

func answersFromMap(answers map[string]string) api.QuestionAnswers {
	out := api.QuestionAnswers{Answers: make([]api.QuestionAnswer, 0, len(answers))}
	for id, selected := range answers {
		item := api.QuestionAnswer{ID: id}
		if selected != "" {
			item.Selected = []string{selected}
		}
		out.Answers = append(out.Answers, item)
	}
	return out
}
