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
		cStateFor(m).turnErr = ""
		m.recordTimeline("turn", domainRoot, "", "started")
	case agent.EventMessage:
		m.feed.Commit(event.Message)
		if event.Message.Role == llm.RoleUser && event.Message.Origin == llm.OriginTyped {
			text := typedText(event.Message)
			if text == "" || (!m.dequeue(text) && attachmentTextPart(text)) {
				m.dequeueAttachment()
			}
		}
		if event.Message.Role == llm.RoleAssistant && event.Message.StopReason == llm.StopError {
			cStateFor(m).turnErr = firstNonEmpty(event.Message.Error, "the model reported an error")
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
		status, kind, detail := "done", "turn", ""
		state := cStateFor(m)
		switch {
		case event.Aborted:
			status = "interrupted"
		case state.turnErr != "":
			status, kind, detail = "failed", "failed", state.turnErr
		}
		state.turnErr = ""
		m.recordTimeline("turn", domainRoot, detail, status)
		// A settled turn is the moment held prompts become runnable. Root
		// messages go to the agent now; child messages flush once that child
		// is idle too.
		if cmd := m.flushQueue(domainRoot); cmd != nil {
			scheduled = append(scheduled, cmd)
		}
		if cmd := m.flushIdleChildQueues(); cmd != nil {
			scheduled = append(scheduled, cmd)
		}
		if cmd := m.notifyEvent(Notification{Kind: kind, Title: "turn " + status, Text: detail}); cmd != nil {
			scheduled = append(scheduled, cmd)
		}
	case agent.EventRestored:
		// The agent handed back typed messages it never reached; held local
		// messages are untouched and flush after the next settle.
		m.unqueue(event.Texts)
		m.restoreComposer(strings.Join(event.Texts, "\n\n"))
	case agent.EventLost:
		m.running = false
		m.recordTimeline("session", domainRoot, "", "lost")
	case agent.EventApprovalRequested, agent.EventApprovalResolved:
		// Approval UI and timeline entries belong to the feature event hook.
	case agent.EventCompacted, agent.EventCompactionUndone:
		// Compaction is summarized by the feed and the compaction modal.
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

// dequeue drops a queued typed message once the agent commits it and reports
// whether the pending display was found.
func (m *Model) dequeue(text string) bool {
	for i, queued := range m.queued {
		if queued == text {
			m.queued = append(m.queued[:i], m.queued[i+1:]...)
			return true
		}
	}
	return false
}

// typedText is the user's own first text part. Attachment conversion appends
// further text parts; queue and history bookkeeping must not treat file
// contents as the submitted prompt.
func typedText(message llm.Message) string {
	if message.Role != llm.RoleUser || message.Origin != llm.OriginTyped {
		return ""
	}
	for _, part := range message.Parts {
		if part.Kind == llm.PartText && strings.TrimSpace(part.Text) != "" {
			return strings.TrimSpace(part.Text)
		}
	}
	return ""
}

// attachmentTextPart reports whether the first text part is the conversion of
// an attachment-only message rather than user typing.
func attachmentTextPart(text string) bool {
	return strings.HasPrefix(text, "Attached file: ") || strings.HasPrefix(text, "[binary file,")
}
