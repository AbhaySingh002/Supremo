package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/rendering"
	"github.com/AbhaySingh002/supremo/internal/ui/selectors"
)

type sessionsLoadedMsg struct {
	sessions []api.Session
	err      error
}

type sessionDeletedMsg struct {
	deleted api.Session
	next    *api.Session // set when the open chat was deleted
	err     error
}

type sideAnswerMsg struct {
	answer string
	err    error
}

type kryptonResultMsg struct{ err error }

type workspaceDiffLoadedMsg struct {
	diff    string
	summary string
	err     error
}

type diffRenderedMsg struct{ rendered string }

// openSessions shows the saved chats of this workspace.
func (m *Model) openSessions() tea.Cmd {
	m.openSurface(surfaceSessions)
	m.catalogBusy = true
	return loadSessionsCmd(m.ctx, m.client)
}

// switchSession opens another chat. It is the only way to change chats: the
// old event stream is closed and the new one subscribed, and results still in
// flight for the old chat are ignored through the epoch.
func (m *Model) switchSession(session api.Session) tea.Cmd {
	if m.subscription != nil {
		m.subscription.Close()
		m.subscription = nil
	}
	m.endTask()
	m.sessionEpoch++
	m.session, m.cursor = session, 0
	m.queue, m.todos, m.agents = nil, nil, nil
	m.deltas.text, m.deltas.reasoning = "", ""
	m.refreshing, m.refreshAgain, m.resync = false, false, false
	m.pendingInteraction, m.used = "", false
	m.resetFeed()
	return tea.Batch(m.closeSurface(), initializeClientCmd(m.ctx, m.client, session.ID, m.sessionEpoch))
}

func (m *Model) openSideQuestion(query string) tea.Cmd {
	m.openSurface(surfaceSideQuestion)
	m.sideAnswer = ""
	m.overlayInput.Placeholder = "Ask about this chat without taking action"
	if query == "" {
		return m.overlayInput.Focus()
	}
	m.overlayInput.SetValue(query)
	m.sideLoading = true
	return sideAnswerCmd(m.ctx, m.client, m.session.ID, query)
}

func loadSessionsCmd(ctx context.Context, client api.Client) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return sessionsLoadedMsg{err: errBackendUnavailable}
		}
		sessions, err := client.ListSessions(ctx)
		return sessionsLoadedMsg{sessions: sessions, err: err}
	}
}

func deleteSessionCmd(ctx context.Context, client api.Client, target, current api.Session) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return sessionDeletedMsg{deleted: target, err: errBackendUnavailable}
		}
		if err := client.DeleteSession(ctx, target.ID); err != nil {
			return sessionDeletedMsg{deleted: target, err: err}
		}
		if target.ID != current.ID {
			return sessionDeletedMsg{deleted: target}
		}
		next, err := client.CreateSession(ctx, api.CreateSessionRequest{})
		return sessionDeletedMsg{deleted: target, next: &next, err: err}
	}
}

func sideAnswerCmd(ctx context.Context, client api.Client, sessionID, question string) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return sideAnswerMsg{err: errBackendUnavailable}
		}
		answer, err := client.AnswerSideQuestion(ctx, api.SideQuestionRequest{SessionID: sessionID, Question: question})
		return sideAnswerMsg{answer: answer.Answer, err: err}
	}
}

func kryptonCmd(ctx context.Context, purge func(context.Context) error) tea.Cmd {
	return func() tea.Msg {
		if purge == nil {
			return kryptonResultMsg{err: errors.New("workspace purge is unavailable in this frontend")}
		}
		return kryptonResultMsg{err: purge(ctx)}
	}
}

func loadWorkspaceDiffCmd(ctx context.Context, client api.Client) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return workspaceDiffLoadedMsg{err: errBackendUnavailable}
		}
		diff, err := client.WorkspaceDiff(ctx)
		return workspaceDiffLoadedMsg{diff: diff.Content, summary: diff.Summary, err: err}
	}
}

// sessionOptions lists chats that hold a conversation, newest activity first.
func sessionOptions(sessions []api.Session, current string, now time.Time) []selectors.Option {
	sessions = append([]api.Session(nil), sessions...)
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt) })
	options := make([]selectors.Option, 0, len(sessions))
	for _, session := range sessions {
		if session.MessageCount == 0 {
			continue
		}
		note := countOf(session.MessageCount, "message") + " · " + formatAge(now.Sub(session.UpdatedAt))
		options = append(options, selectors.Option{ID: session.ID, Name: session.Name, Description: note, Active: session.ID == current, Deletable: true})
	}
	return options
}

func formatAge(age time.Duration) string {
	switch {
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", int(age.Minutes()))
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(age.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(age.Hours()/24))
	}
}

func (m Model) updateDialogResult(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case sessionsLoadedMsg:
		if m.surface != surfaceSessions {
			return m, nil
		}
		m.catalogBusy = false
		options := sessionOptions(msg.sessions, m.session.ID, time.Now())
		if msg.err != nil || len(options) == 0 {
			focus := m.closeSurface()
			m.hint = "No saved chats in this workspace yet."
			if msg.err != nil {
				m.hint = "Could not load chats: " + msg.err.Error()
			}
			return m, focus
		}
		m.setSelector(selectors.NewSessionSelector(options))
	case sessionDeletedMsg:
		if msg.err != nil {
			m.catalogBusy = false
			m.overlayError = "Could not delete the chat: " + msg.err.Error()
			if m.surface != surfaceSessions {
				m.appendEntry(entryError, m.overlayError)
			}
			return m, loadSessionsCmd(m.ctx, m.client)
		}
		m.appendEntry(entryStatus, "Deleted "+msg.deleted.Name+".")
		if msg.next != nil {
			return m, m.switchSession(*msg.next)
		}
		return m, loadSessionsCmd(m.ctx, m.client)
	case sideAnswerMsg:
		m.sideLoading = false
		if msg.err != nil {
			m.overlayError = msg.err.Error()
			return m, nil
		}
		m.sideAnswer, m.overlayError = msg.answer, ""
		m.overlayInput.Reset()
		m.overlayInput.Placeholder = "Ask another side question"
		if m.surface == surfaceSideQuestion {
			return m, m.overlayInput.Focus()
		}
	case kryptonResultMsg:
		if msg.err != nil {
			m.overlayError = msg.err.Error()
			return m, nil
		}
		m.entries, m.printed = nil, 0
		return m.quit()
	case workspaceDiffLoadedMsg:
		switch {
		case msg.err != nil:
			m.hint = "Could not load the workspace diff: " + msg.err.Error()
		case strings.TrimSpace(msg.diff) == "":
			m.hint = "No uncommitted changes in this workspace."
		default:
			m.openSurface(surfaceDiff)
			m.diffSummary = msg.summary
			m.diffViewport.SetContent("Rendering diff…")
			m.diffViewport.GotoTop()
			diff, ascii := cleanText(msg.diff), m.styles.Ascii
			return m, func() tea.Msg { return diffRenderedMsg{rendered: rendering.HighlightDiff(diff, ascii)} }
		}
	case diffRenderedMsg:
		if m.surface == surfaceDiff {
			m.diffViewport.SetContent(strings.ReplaceAll(msg.rendered, "\t", "    "))
		}
	case artifactLoadedMsg:
		m.applyArtifact(msg)
	}
	return m, nil
}

func (m *Model) setSelector(selector selectors.Selector) {
	m.selector = &selector
	m.layout()
}

// updateSelection acts on the picker that is open.
func (m Model) updateSelection(msg tea.Msg) (Model, tea.Cmd) {
	surface := m.surface
	switch msg := msg.(type) {
	case selectors.DismissedMsg:
		return m, m.closeSurface()
	case selectors.EditMsg:
		if provider, ok := m.providerChoice(msg.ID); ok {
			return m, m.openCredential(newCustomCredentialEditSetup(provider, m.styles))
		}
	case selectors.DeleteMsg:
		m.selector, m.catalogBusy = nil, true
		if surface == surfaceSessions {
			return m, deleteSessionCmd(m.ctx, m.client, api.Session{ID: msg.Option.ID, Name: msg.Option.Name}, m.session)
		}
		return m, deleteProviderCmd(m.ctx, m.client, msg.Option.ID)
	case selectors.SelectedMsg:
		switch surface {
		case surfaceSessions:
			if msg.Option.ID == m.session.ID {
				return m, m.closeSurface()
			}
			return m, m.switchSession(api.Session{ID: msg.Option.ID, Name: msg.Option.Name})
		case surfaceProvider:
			return m.selectProvider(msg.Option.ID)
		case surfaceModel:
			m.selector, m.catalogBusy = nil, true
			provider, model := msg.Option.GroupID, msg.Option.ID
			return m, configureProviderCmd(m.ctx, m.client, api.ConfigureProviderRequest{Provider: &provider, Model: &model}, false)
		}
	}
	return m, nil
}

func (m Model) updateOverlayKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	if keyIs(msg, "esc") {
		return m, m.closeSurface()
	}
	if !keyIs(msg, "enter") {
		return m.updateFocused(msg)
	}
	value := strings.TrimSpace(m.overlayInput.Value())
	if m.surface == surfaceKrypton {
		if value != "KRYPTON" {
			m.overlayError = "Type KRYPTON exactly to confirm workspace-state removal."
			return m, nil
		}
		m.overlayError = ""
		return m, kryptonCmd(m.ctx, m.purge)
	}
	if m.sideLoading {
		return m, nil
	}
	if value == "" {
		m.overlayError = "Ask a question before sending it."
		return m, nil
	}
	m.sideLoading, m.overlayError = true, ""
	return m, sideAnswerCmd(m.ctx, m.client, m.session.ID, value)
}

// scrollViewer moves a full-screen reader.
func scrollViewer(view *viewport.Model, msg tea.KeyPressMsg, keys ViewerKeyMap) tea.Cmd {
	switch {
	case key.Matches(msg, keys.Up):
		view.ScrollUp(1)
	case key.Matches(msg, keys.Down):
		view.ScrollDown(1)
	case key.Matches(msg, keys.PgUp):
		view.PageUp()
	case key.Matches(msg, keys.PgDown):
		view.PageDown()
	case key.Matches(msg, keys.Top):
		view.GotoTop()
	case key.Matches(msg, keys.Bottom):
		view.GotoBottom()
	}
	return nil
}
