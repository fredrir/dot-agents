package app

// Phase C: submission helpers shared by plain, attachment and queued-edit
// paths.

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/client"
)

// enqueueDisplay records a pending message in the feed and the composer queue
// indicator. Attachment-only messages use their display label because the
// agent queue message has no text part.
func (m *Model) enqueueDisplay(text string) {
	if text == "" {
		text = attachmentQueueTag
	}
	m.enqueue(text)
}

func (m *Model) sendToComposer(name, text, composer string) tea.Cmd {
	gen := m.gen
	member := (*client.Member)(nil)
	if m.session != nil {
		member = m.session.Member
	}
	ctx := m.ctx
	return func() tea.Msg {
		if member == nil {
			return sendMsg{gen: gen, recipient: name, text: text, composer: composer, err: errors.New("no session")}
		}
		return sendMsg{
			gen: gen, recipient: name, text: text, composer: composer,
			err: member.SendUserMessage(context.WithoutCancel(ctx), name, text),
		}
	}
}

// childSendSucceeded clears staged files and the draft now that a child agent
// accepted the message, and records the prompt in global history.
func (m *Model) childSendSucceeded(msg sendMsg) tea.Cmd {
	m.receivedDraft(msg.recipient)
	m.recordTimeline("send", msg.recipient, firstNonEmpty(msg.composer, msg.text), "")
	return m.rememberPrompt(msg.composer)
}
