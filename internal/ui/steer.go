package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AbhaySingh002/supremo/internal/api"
	"github.com/AbhaySingh002/supremo/internal/ui/composer"
)

// queuedMessage is something the user wrote during a run. The run reads it
// before its next step; what it has not read when it ends starts the next run.
type queuedMessage struct {
	text   string // as typed
	prompt string // with the files it mentions
	sent   bool   // the run has it, but has not read it yet
}

type steerResultMsg struct {
	epoch    int
	prompt   string
	withdraw bool
	accepted bool
}

func steerRunCmd(ctx context.Context, client api.Client, epoch int, request api.SteerRunRequest) tea.Cmd {
	return func() tea.Msg {
		message := steerResultMsg{epoch: epoch, prompt: request.Message, withdraw: request.Withdraw}
		if client != nil {
			result, err := client.SteerRun(ctx, request)
			message.accepted = err == nil && result.Accepted // otherwise it waits and is offered again
		}
		return message
	}
}

// addMessage keeps a message written during a run and offers it to the run.
func (m *Model) addMessage(text string) tea.Cmd {
	attachments, warnings := composer.LoadMentionAttachments(m.workspace, composer.MentionPaths(text))
	m.queue = append(m.queue, queuedMessage{text: text, prompt: strings.TrimSpace(composer.PromptWithAttachments(text, attachments))})
	if len(warnings) > 0 {
		m.hint = "@ " + strings.Join(warnings, "; ")
	}
	return m.steer()
}

// steer offers the oldest message the run does not have yet. One at a time
// keeps them in order.
func (m *Model) steer() tea.Cmd {
	if m.steering || m.cancelling || m.active == nil || m.active.kind != taskAgent || m.active.runID == "" {
		return nil
	}
	for _, message := range m.queue {
		if !message.sent {
			m.steering = true
			return steerRunCmd(m.ctx, m.client, m.sessionEpoch, api.SteerRunRequest{SessionID: m.session.ID, RunID: m.active.runID, Message: message.prompt})
		}
	}
	return nil
}

// takeBack returns the newest waiting message to the prompt.
func (m *Model) takeBack() tea.Cmd {
	last := m.queue[len(m.queue)-1]
	if m.steering && !last.sent && (len(m.queue) == 1 || m.queue[len(m.queue)-2].sent) {
		return nil // on its way this very moment; the next press knows more
	}
	if !last.sent {
		m.queue = m.queue[:len(m.queue)-1]
		return m.setPrompt(last.text)
	}
	return steerRunCmd(m.ctx, m.client, m.sessionEpoch, api.SteerRunRequest{SessionID: m.session.ID, RunID: m.active.runID, Message: last.prompt, Withdraw: true})
}

func (m Model) updateSteer(msg steerResultMsg) (Model, tea.Cmd) {
	if msg.epoch != m.sessionEpoch {
		return m, nil
	}
	if !msg.withdraw {
		m.steering = false
		if !msg.accepted {
			return m, nil // offered again at the next step
		}
		for i := range m.queue {
			if !m.queue[i].sent && m.queue[i].prompt == msg.prompt {
				m.queue[i].sent = true
				break
			}
		}
		return m, m.steer()
	}
	if !msg.accepted {
		m.hint = "Supremo has already read that message."
		return m, nil
	}
	for i := len(m.queue) - 1; i >= 0; i-- {
		if m.queue[i].sent && m.queue[i].prompt == msg.prompt {
			text := m.queue[i].text
			m.queue = append(m.queue[:i:i], m.queue[i+1:]...)
			if draft := m.input.Value(); strings.TrimSpace(draft) != "" {
				text += "\n" + draft // typed in the meantime
			}
			return m, m.setPrompt(text)
		}
	}
	return m, nil
}

// readMessage shows a waiting message in the chat once the run has read it.
func (m *Model) readMessage(prompt string) bool {
	for i, message := range m.queue {
		if message.prompt == prompt {
			m.queue = append(m.queue[:i:i], m.queue[i+1:]...)
			m.appendEntry(entryUser, message.text)
			return true
		}
	}
	return false
}

// waitingView lists what the run has not read yet.
func (m Model) waitingView() []string {
	if len(m.queue) == 0 {
		return nil
	}
	when := "Supremo reads this at its next step"
	if len(m.queue) > 1 {
		when = "Supremo reads these at its next step"
	}
	if m.active.kind != taskAgent {
		when = "Runs next"
	}
	if strings.TrimSpace(m.input.Value()) == "" {
		when += " · ↑ to take it back"
	}
	lines := make([]string, 0, len(m.queue)+1)
	for _, message := range m.queue {
		first, _, more := strings.Cut(message.text, "\n")
		if more {
			first += " …"
		}
		lines = append(lines, "  "+m.styles.Accent.Render(m.styles.Glyph("❯", ">"))+" "+m.styles.Text.Render(first))
	}
	return append(lines, m.styles.Muted.Render("    "+when))
}
