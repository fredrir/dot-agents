package app

// Phase C: queued-message editing.
//
// ctrl+q pulls the newest typed message out of the live agent queue and into
// the composer. The previous composer text is held by input.StartEdit and
// restored on cancel. Cancelling keeps the removed message as a draft in the
// restored composer instead of re-queueing it at a guessed position, so no
// message is duplicated or silently lost (the agent queue API has no insert).

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
)

// EditingQueued reports whether a queued message is in the composer.
func (m *Model) EditingQueued() bool { return m.input.Editing() }

func (m *Model) beginQueueEdit() tea.Cmd {
	if m.input.Editing() {
		return nil
	}
	if m.session == nil || m.session.Agent == nil {
		return m.notify("no session; queued messages need a live agent", toastWarn)
	}
	queued := m.session.Agent.Queued()
	index := -1
	for i := len(queued) - 1; i >= 0; i-- {
		if queued[i].Origin == llm.OriginTyped {
			index = i
			break
		}
	}
	if index < 0 {
		return m.notify("no queued messages", toastInfo)
	}
	for _, part := range queued[index].Parts {
		if part.Kind != llm.PartText {
			return m.notify("queued messages with attachments cannot be edited", toastWarn)
		}
	}
	message, err := m.session.Agent.RemoveQueued(index)
	if err != nil {
		m.addIssue(IssueWarn, "queued message could not be edited", err.Error(), true, nil)
		return nil
	}
	text := message.Text()
	display := m.removeQueuedDisplay(text)
	m.input.StartEdit(text)
	state := cStateFor(m)
	state.queue = &cQueueEdit{original: text, display: display}
	return nil
}

// removeQueuedDisplay drops the pending transcript block for the edited
// message and reports the display label that was used for it.
func (m *Model) removeQueuedDisplay(text string) string {
	index := -1
	display := text
	for i := len(m.queued) - 1; i >= 0; i-- {
		if text != "" && m.queued[i] == text {
			index, display = i, m.queued[i]
			break
		}
		if text == "" && strings.HasPrefix(m.queued[i], attachmentQueueTag) {
			index, display = i, m.queued[i]
			break
		}
	}
	if index >= 0 {
		m.queued = append(m.queued[:index], m.queued[index+1:]...)
	}
	m.feed.Unqueue([]string{display})
	return display
}

// cancelQueueEdit restores the pre-edit composer with the edited message added
// as a draft, leaving the agent queue without the removed message.
func (m *Model) cancelQueueEdit() tea.Cmd {
	state := cStateFor(m).queue
	if state == nil {
		return nil
	}
	m.input.FinishEdit()
	cStateFor(m).queue = nil
	if state.original != "" {
		m.restoreComposer(state.original)
	}
	m.saveDraft()
	return m.notify("queued message kept in the composer", toastInfo)
}

// submitQueueEdit sends the edited text to the current recipient. The
// pre-edit composer was restored by FinishEdit and remains a draft; the edited
// message is queued/sent through the normal path, never duplicated.
func (m *Model) submitQueueEdit(text string) tea.Cmd {
	state := cStateFor(m).queue
	if state == nil {
		return nil
	}
	if strings.TrimSpace(text) == "" {
		return m.cancelQueueEdit()
	}
	m.input.FinishEdit()
	cStateFor(m).queue = nil
	m.saveDraft()
	cStateFor(m).keepDraft = m.Recipient()

	if m.session == nil || m.session.Agent == nil {
		cStateFor(m).keepDraft = ""
		m.restoreComposer(text)
		m.saveDraft()
		return m.notify("no session; edited message kept in the composer", toastWarn)
	}
	attachments := m.input.Attachments()
	if m.Recipient() == domainRoot {
		if len(attachments) > 0 {
			return m.rootSendCommand(text, attachments)
		}
		return m.deliverRoot(text, []llm.Part{{Kind: llm.PartText, Text: text}}, text)
	}
	note := ChildAttachmentNote(attachments)
	wire := text
	if note != "" {
		wire += "\n\n" + note
	}
	if m.child != nil {
		m.child.stale = true
	}
	return m.sendToComposer(m.Recipient(), wire, text)
}
