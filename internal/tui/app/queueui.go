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
	"github.com/fredrir/dot-agents/internal/tui/transcript"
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

	if m.session == nil || m.session.Agent == nil || m.sessionDead() {
		cStateFor(m).keepDraft = ""
		m.restoreComposer(text)
		m.saveDraft()
		if m.sessionDead() {
			return m.refuseDeadSession()
		}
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

// Steer vs queue.
//
// Enter while a turn runs submits to the agent right away (a steer): the
// agent sees the message at its next step. The queue action is the explicit
// alternative. It holds the message in app state and leaves its pending
// transcript block visible; when the recipient's turn settles the app submits
// every held message for that recipient in order. Pending blocks disappear as
// the agent commits the messages, not when they are submitted, so the
// transcript never shows the same prompt twice.
//
// A message the app holds is never in the agent queue, so ctrl+q (queue-edit)
// only ever removes messages the agent already accepted. alt+up recalls a held
// message first and falls back to ctrl+q when nothing is held locally.

// queuedPrompt is one composer message held until its recipient's turn ends.
type queuedPrompt struct {
	gen       int
	recipient string
	text      string
	display   string
}

// PendingQueue returns the texts held locally until settle, in order.
func (m *Model) PendingQueue() []string {
	out := make([]string, 0, len(m.pending))
	for _, item := range m.pending {
		if item.gen != m.gen {
			continue
		}
		out = append(out, item.text)
	}
	return out
}

// queuePrompt holds the composer for the next settle instead of submitting it.
// Enter keeps its existing meaning: send now, which steers a working agent.
func (m *Model) queuePrompt() tea.Cmd {
	if m.input.Editing() {
		return nil
	}
	text := strings.TrimSpace(m.input.Value())
	attachments := m.input.Attachments()
	if text == "" && len(attachments) == 0 {
		return nil
	}
	if len(attachments) > 0 {
		return m.notify("attachments cannot be queued; press enter to send", toastWarn)
	}
	if m.session == nil || m.session.Agent == nil {
		return m.notify("no session; configure a model first", toastWarn)
	}
	if m.sessionDead() {
		return m.refuseDeadSession()
	}
	recipient := m.Recipient()
	if recipient == domainRoot && !m.running {
		// An idle root has no turn to hold the message for; send it now.
		return m.sendHeldNow(recipient, text)
	}
	if recipient != domainRoot && !m.agentWorking(recipient) {
		// A child with no running turn has nothing to wait for; send it the
		// way Enter would instead of holding it forever.
		return m.sendHeldNow(recipient, text)
	}
	item := queuedPrompt{gen: m.gen, recipient: recipient, text: text, display: text}
	m.pending = append(m.pending, item)
	m.showQueued(item)
	m.input.SetValue("")
	m.invalidateDraftTick()
	m.syncPermissionModal()
	if m.viewingAgent(recipient) {
		m.viewport().Bottom()
	}
	m.receivedDraft(recipient)
	m.recordTimeline("queue", recipient, text, "held")
	return tea.Batch(m.rememberPrompt(text), m.animate())
}

// sendHeldNow delivers a message that did not need holding: the root path takes
// the same route as Enter, children go straight to the child queue.
func (m *Model) sendHeldNow(recipient, text string) tea.Cmd {
	m.input.SetValue("")
	m.invalidateDraftTick()
	m.syncPermissionModal()
	if recipient == domainRoot {
		return m.rootSendCommand(text, nil)
	}
	if m.child != nil {
		m.child.stale = true
	}
	return tea.Batch(m.sendToComposer(recipient, text, text), m.loadChild())
}

// showQueued adds the pending transcript block and the top-rule count.
func (m *Model) showQueued(item queuedPrompt) {
	m.queued = append(m.queued, item.display)
	if feed := m.queueFeed(item.recipient); feed != nil {
		feed.Queue(item.display)
	}
}

// dropQueuedDisplay removes one held message from the pending display. It is
// used by recall; a flush keeps the block until the agent commits the text.
func (m *Model) dropQueuedDisplay(item queuedPrompt) {
	if feed := m.queueFeed(item.recipient); feed != nil {
		feed.Unqueue([]string{item.display})
	}
	for i := len(m.queued) - 1; i >= 0; i-- {
		if m.queued[i] == item.display {
			m.queued = append(m.queued[:i], m.queued[i+1:]...)
			break
		}
	}
}

// queueFeed is the feed that can show a pending block for recipient: the root
// feed always, a child feed only while that child's transcript is open.
func (m *Model) queueFeed(recipient string) *transcript.Feed {
	if recipient == domainRoot {
		return m.feed
	}
	if m.child != nil && m.child.name == recipient {
		return m.child.feed
	}
	return nil
}

// queueRecall pulls the newest held message for the current recipient back
// into the composer. Other drafts and held messages are preserved.
func (m *Model) queueRecall() tea.Cmd {
	if m.input.Editing() {
		return nil
	}
	recipient := m.Recipient()
	for i := len(m.pending) - 1; i >= 0; i-- {
		item := m.pending[i]
		if item.gen != m.gen {
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			continue
		}
		if item.recipient != recipient {
			continue
		}
		m.pending = append(m.pending[:i], m.pending[i+1:]...)
		m.dropQueuedDisplay(item)
		m.restoreComposer(item.text)
		m.saveDraft()
		return m.notify("recalled queued message", toastInfo)
	}
	if m.session != nil && m.session.Agent != nil {
		for _, message := range m.session.Agent.Queued() {
			if message.Origin == llm.OriginTyped {
				return m.beginQueueEdit()
			}
		}
	}
	return m.notify("no queued messages", toastInfo)
}

// flushQueue submits every message held for recipient in order. Root messages
// go straight to the agent; child messages become send commands. A message
// stays counted until the agent commits it, so its pending block is never
// duplicated.
func (m *Model) flushQueue(recipient string) tea.Cmd {
	if len(m.pending) == 0 {
		return nil
	}
	if recipient == domainRoot {
		if m.session == nil || m.session.Agent == nil || m.sessionDead() {
			return nil
		}
	} else if m.session == nil {
		return nil
	}
	var kept, submitted []queuedPrompt
	for _, item := range m.pending {
		if item.gen != m.gen {
			continue
		}
		if item.recipient != recipient {
			kept = append(kept, item)
			continue
		}
		submitted = append(submitted, item)
	}
	m.pending = kept
	if len(submitted) == 0 {
		return nil
	}
	if recipient == domainRoot {
		for _, item := range submitted {
			m.session.Agent.Submit(llm.UserContent(llm.OriginTyped, "", llm.Part{Kind: llm.PartText, Text: item.text}))
		}
		m.recordTimeline("queue", recipient, "", "flushed")
		return nil
	}
	var cmds []tea.Cmd
	for _, item := range submitted {
		// A child transcript commit is not observable while another view is
		// open, so drop the pending display when the send is accepted instead
		// of leaking a count no event can clear.
		m.dropQueuedDisplay(item)
		cmds = append(cmds, m.sendToComposer(recipient, item.text, item.text))
	}
	if m.child != nil && m.child.name == recipient {
		m.child.stale = true
		cmds = append(cmds, m.loadChild())
	}
	return tea.Batch(cmds...)
}

// flushIdleChildQueues sends held child messages once that child stops
// working. Root messages flush only on EventSettled.
func (m *Model) flushIdleChildQueues() tea.Cmd {
	if len(m.pending) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	for _, item := range m.pending {
		if item.gen != m.gen || item.recipient == domainRoot || seen[item.recipient] {
			continue
		}
		if _, ok := m.agents.named(item.recipient); !ok {
			continue
		}
		if m.agentWorking(item.recipient) {
			continue
		}
		seen[item.recipient] = true
		names = append(names, item.recipient)
	}
	var cmds []tea.Cmd
	for _, name := range names {
		if cmd := m.flushQueue(name); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// agentWorking reports whether name has a turn in flight. The root uses the
// app's running flag as well as the agent status so tests and the UI agree.
func (m *Model) agentWorking(name string) bool {
	if name == domainRoot {
		if m.session == nil || m.session.Agent == nil {
			return false
		}
		return m.running || m.session.Agent.Status().Running
	}
	view, ok := m.agents.named(name)
	return ok && view.Working()
}
