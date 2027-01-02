package ui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// streamFrame is how often streamed text is folded into the transcript. A
// burst of deltas costs one redraw per frame instead of one per delta.
const streamFrame = 30 * time.Millisecond

type streamFlushMsg struct{}

// deltaBuffer coalesces streamed deltas between frames.
type deltaBuffer struct {
	text      string
	reasoning string
	ticking   bool
}

func (m *Model) scheduleFlush() tea.Cmd {
	if m.deltas.ticking {
		return nil
	}
	m.deltas.ticking = true
	return tea.Tick(streamFrame, func(time.Time) tea.Msg { return streamFlushMsg{} })
}

func (m *Model) appendStreamingChunk(delta string) tea.Cmd {
	m.deltas.text += delta
	return m.scheduleFlush()
}

func (m *Model) appendThoughtChunk(delta string) tea.Cmd {
	m.deltas.reasoning += delta
	return m.scheduleFlush()
}

// flushDeltas folds buffered deltas into the open answer or thought.
func (m *Model) flushDeltas() {
	reasoning, text := m.deltas.reasoning, m.deltas.text
	m.deltas.reasoning, m.deltas.text = "", ""
	if reasoning != "" {
		m.extendStream(entryThought, reasoning)
	}
	if text != "" {
		m.extendStream(entryAssistant, text)
	}
}

func (m *Model) extendStream(kind entryKind, delta string) {
	delta = cleanText(delta)
	m.dirty = true
	last := len(m.entries) - 1
	for last >= 0 && (m.entries[last].kind == entryCommand || m.entries[last].kind == entryStatus) {
		last-- // a command used during the run does not split the answer
	}
	if last >= 0 && m.entries[last].streaming {
		if m.entries[last].kind == kind {
			m.entries[last].content += delta
			return
		}
		m.closeStream()
	}
	m.addEntry(transcriptEntry{kind: kind, content: delta, streaming: true, startTime: time.Now()})
}

// closeStream finishes whatever is still streaming.
func (m *Model) closeStream() {
	for i := len(m.entries) - 1; i >= 0 && i >= m.settled; i-- {
		if m.entries[i].streaming {
			m.entries[i].streaming = false
			m.entries[i].duration = time.Since(m.entries[i].startTime)
			m.dirty = true
		}
	}
}

// finishAnswer settles the streamed answer with the provider's final text, or
// adds the answer whole when the provider did not stream it.
func (m *Model) finishAnswer(content string) {
	m.flushDeltas()
	content = cleanText(content)
	for i := len(m.entries) - 1; i >= 0 && i >= m.settled; i-- {
		entry := &m.entries[i]
		if entry.kind != entryAssistant || !entry.streaming {
			continue
		}
		if content != "" {
			if !strings.HasPrefix(content, entry.content[:entry.flushed]) {
				m.resetFeed() // the final text differs from what was streamed
			}
			entry.content = content
		}
		m.closeStream()
		return
	}
	m.closeStream()
	if stripReasoningTags(content) != "" {
		m.appendEntry(entryAssistant, content)
	}
}
