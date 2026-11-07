package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func (m *Model) onEvent(event agent.Event) tea.Cmd {
	var scheduled []tea.Cmd
	switch event.Kind {
	case agent.EventRunStarted:
		m.running, m.since, m.activity = true, time.Now(), "working"
		m.recordTimeline("turn", domainRoot, "", "started")
	case agent.EventMessage:
		m.feed.Commit(event.Message)
		if event.Message.Role == llm.RoleUser && event.Message.Origin == llm.OriginTyped {
			m.dequeue(event.Message.Text())
		}
	case agent.EventTextDelta:
		m.activity = "writing"
		m.feed.Text(event.Index, event.Delta)
	case agent.EventThinkingDelta:
		m.activity = "thinking"
		m.feed.Thinking(event.Index, event.Delta)
	case agent.EventToolCallDelta:
		m.activity = event.Part.Name
		m.feed.ToolCall(event.Index, event.Part)
	case agent.EventToolStarted:
		m.activity = strings.TrimSpace(event.Part.Name + "  " + event.Part.Label)
		m.recordTimeline("tool", domainRoot, m.activity, "started")
	case agent.EventToolEnded:
		m.activity = "working"
		m.recordTimeline("tool", domainRoot, "", "ended")
	case agent.EventSettled:
		m.running = false
		m.feed.Settle()
		status := "done"
		if event.Aborted {
			status = "interrupted"
		}
		m.recordTimeline("turn", domainRoot, "", status)
		if cmd := m.notifyEvent(Notification{Kind: "turn", Title: "turn " + status}); cmd != nil {
			scheduled = append(scheduled, cmd)
		}
	case agent.EventRestored:
		m.unqueue(event.Texts)
		m.restoreComposer(strings.Join(event.Texts, "\n\n"))
	case agent.EventLost:
		m.running = false
		m.recordTimeline("session", domainRoot, "", "lost")
	case agent.EventApprovalRequested, agent.EventApprovalResolved:
		// Approval UI and timeline entries belong to the feature event hook.
	}
	if featureEventHook != nil {
		if cmd := featureEventHook(m, event); cmd != nil {
			scheduled = append(scheduled, cmd)
		}
	}
	return tea.Batch(scheduled...)
}

// SetHighlight installs or clears the transcript search highlight callback.
func (m *Model) SetHighlight(fn func(block transcript.Block, line int, text string) string) {
	m.highlight = fn
}

// dequeue drops a queued typed message once the agent commits it.
func (m *Model) dequeue(text string) {
	for i, queued := range m.queued {
		if queued == text {
			m.queued = append(m.queued[:i], m.queued[i+1:]...)
			return
		}
	}
}

func typedText(message llm.Message) string {
	if message.Role != llm.RoleUser || message.Origin != llm.OriginTyped {
		return ""
	}
	return message.Text()
}
