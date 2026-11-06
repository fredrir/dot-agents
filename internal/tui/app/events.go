package app

import (
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

func (m *Model) onEvent(event agent.Event) {
	switch event.Kind {
	case agent.EventRunStarted:
		m.running, m.since, m.activity = true, time.Now(), "working"
	case agent.EventMessage:
		m.feed.Commit(event.Message)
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
	case agent.EventToolEnded:
		m.activity = "working"
	case agent.EventSettled:
		m.running = false
		m.feed.Settle()
	case agent.EventRestored:
		m.feed.Unqueue(event.Texts)
		restored := strings.Join(event.Texts, "\n\n")
		if current := strings.TrimSpace(m.input.Value()); current != "" {
			restored += "\n\n" + current
		}
		m.input.SetValue(restored)
	case agent.EventLost:
		m.running = false
	}
}

func typedText(message llm.Message) string {
	if message.Role != llm.RoleUser || message.Origin != llm.OriginTyped {
		return ""
	}
	return message.Text()
}
