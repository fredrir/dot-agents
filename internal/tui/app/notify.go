package app

// Phase B3: notification transport for turn settlement, failures and approval
// requests.
//
// notifier.Send returns a tea.Cmd that must be returned to Bubble Tea. The
// shell's registerNotification seam returns that command to the event loop, so
// terminal bells and OSC sequences are delivered without touching rendering.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/notify"
)

// NotificationNotice maps a shell notification to a notifier notice. It
// returns false for events that should stay quiet, notably user-initiated
// interruptions.
func NotificationNotice(event Notification) (notify.Notice, bool) {
	probe := strings.ToLower(event.Kind + " " + event.Title)
	kind := notify.Done
	ok := true
	switch {
	case strings.Contains(probe, "input") || strings.Contains(probe, "permission") ||
		strings.Contains(probe, "approv"):
		kind = notify.Input
	case strings.Contains(probe, "interrupt") || strings.Contains(probe, "abort") ||
		strings.Contains(probe, "cancel"):
		ok = false
	case strings.Contains(probe, "fail") || strings.Contains(probe, "error") ||
		strings.Contains(probe, "lost") || strings.Contains(probe, "denied"):
		kind = notify.Failed
	case strings.Contains(probe, "done") || strings.Contains(probe, "complete") ||
		strings.Contains(probe, "settle") || strings.Contains(probe, "turn"):
		kind = notify.Done
	default:
		ok = false
	}
	if !ok {
		return notify.Notice{}, false
	}
	body := b3OneLine(event.Text)
	if body == "" {
		switch kind {
		case notify.Failed:
			body = "the agent stopped with an error"
		case notify.Input:
			body = "the agent is waiting for you"
		default:
			body = "turn complete"
		}
	}
	return notify.Notice{Kind: kind, Title: event.Title, Body: body}, true
}

// NotificationCommand sends one notice through the model's notifier. It
// returns nil when notifications are disabled or the notice was rate limited.
func (m *Model) NotificationCommand(kind notify.Kind, agentName, title, body string) tea.Cmd {
	return b3StateFor(m).sendNotification(m, notify.Notice{
		Kind: kind, Title: title, Body: body, Agent: agentName,
	})
}

func b3NotificationHook(m *Model, event Notification) tea.Cmd {
	notice, ok := NotificationNotice(event)
	if !ok {
		return nil
	}
	if notice.Body == "" || (notice.Body == "turn complete" && notice.Kind == notify.Done) {
		notice.Body = b3FirstNonEmpty(b3ClosingText(m), notice.Body)
	}
	if notice.Agent == "" {
		notice.Agent = domainRoot
	}
	return b3StateFor(m).sendNotification(m, notice)
}

// sendNotification refreshes the notifier when the preference changed and
// returns its command. Desktop notifications stay off whether or not the user
// enabled notifications: phase B3 only uses the bell and OSC channels.
func (s *b3State) sendNotification(m *Model, notice notify.Notice) tea.Cmd {
	// A completion notice is useful only when the user is elsewhere. Input and
	// failure notices always pass through, even while focused, because they
	// need an answer or attention. Until a focus report arrives the flag is
	// unknown, so legacy behavior (send) is preserved.
	if notice.Kind == notify.Done && m.focusKnown && m.focused {
		return nil
	}
	enabled := m.prefs().Notifications
	if s.notifier == nil || s.notifierEnabled != enabled {
		cfg := notify.DefaultConfig()
		cfg.Enabled = enabled
		cfg.Desktop = false
		if s.notifier == nil {
			s.notifier = notify.New(cfg)
		} else {
			s.notifier.SetConfig(cfg)
		}
		s.notifierEnabled = enabled
	}
	return s.notifier.Send(notice)
}

func b3ClosingText(m *Model) string {
	if m.session == nil || m.session.Agent == nil {
		return ""
	}
	messages := m.session.Agent.Messages()
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		if message.Role != llm.RoleAssistant {
			continue
		}
		if text := b3OneLine(message.Text()); text != "" {
			return b3Clip(text, 160)
		}
	}
	return ""
}
