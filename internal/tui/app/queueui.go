package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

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

type queuedPrompt struct {
	gen       int
	recipient string
	text      string
	display   string
}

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
		return m.sendHeldNow(recipient, text)
	}
	if recipient != domainRoot && !m.agentWorking(recipient) {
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

func (m *Model) showQueued(item queuedPrompt) {
	m.queued = append(m.queued, item.display)
	if feed := m.queueFeed(item.recipient); feed != nil {
		feed.Queue(item.display)
	}
}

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

func (m *Model) queueFeed(recipient string) *transcript.Feed {
	if recipient == domainRoot {
		return m.feed
	}
	if m.child != nil && m.child.name == recipient {
		return m.child.feed
	}
	return nil
}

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
		m.dropQueuedDisplay(item)
		cmds = append(cmds, m.sendToComposer(recipient, item.text, item.text))
	}
	if m.child != nil && m.child.name == recipient {
		m.child.stale = true
		cmds = append(cmds, m.loadChild())
	}
	return tea.Batch(cmds...)
}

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
