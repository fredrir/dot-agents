package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type Mode string

const (
	ModeSmart Mode = "smart"
	ModeNormal Mode = "normal"
	ModePlan Mode = "plan"
	ModeAuto Mode = "auto"
)

func (m Mode) String() string { return string(m) }

func (m *Model) Mode() Mode {
	if m.mode == "" {
		return ModeSmart
	}
	return m.mode
}

func (m *Model) SetMode(mode Mode) tea.Cmd { return m.setMode(mode) }

func (m *Model) setMode(mode Mode) tea.Cmd {
	switch mode {
	case ModeSmart, ModeNormal, ModePlan, ModeAuto:
	default:
		return m.notify("unknown mode "+string(mode), toastWarn)
	}
	m.mode = mode
	m.recordTimeline("mode", domainRoot, string(mode), "")
	notify := m.notify("mode: "+string(mode), toastInfo)
	if featureModeHook != nil {
		return tea.Batch(notify, featureModeHook(m, mode))
	}
	return notify
}

func (m *Model) cycleMode() tea.Cmd {
	next := ModeSmart
	switch m.Mode() {
	case ModeSmart:
		next = ModePlan
	case ModePlan:
		next = ModeAuto
	case ModeAuto:
		next = ModeNormal
	case ModeNormal:
		next = ModeSmart
	}
	return m.setMode(next)
}

type TimelineEntry struct {
	At     time.Time
	Kind   string
	Agent  string
	Text   string
	Status string
}

func (m *Model) recordTimeline(kind, agent, text, status string) {
	entry := TimelineEntry{At: time.Now(), Kind: kind, Agent: agent, Text: text, Status: status}
	m.timeline = append(m.timeline, entry)
	if len(m.timeline) > timelineLimit {
		m.timeline = append([]TimelineEntry(nil), m.timeline[len(m.timeline)-timelineLimit:]...)
	}
}

func (m *Model) Timeline() []TimelineEntry {
	return append([]TimelineEntry(nil), m.timeline...)
}

type Notification struct {
	Kind  string
	Title string
	Text  string
}

var notificationHook func(*Model, Notification) tea.Cmd

func registerNotification(fn func(*Model, Notification) tea.Cmd) {
	if fn == nil {
		panic("app: registerNotification: nil handler")
	}
	if notificationHook != nil {
		panic("app: registerNotification: already registered")
	}
	notificationHook = fn
}

func (m *Model) notifyEvent(event Notification) tea.Cmd {
	if notificationHook == nil {
		return nil
	}
	return notificationHook(m, event)
}

const (
	timelineLimit = 500
	domainRoot    = "lead"
)

func (m *Model) Recipient() string {
	recipient := strings.TrimSpace(m.recipient)
	if recipient == "" {
		return domainRoot
	}
	return recipient
}

func (m *Model) SetRecipient(name string) tea.Cmd { return m.switchRecipient(name, false) }

func normalRecipient(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return domainRoot
	}
	return name
}

func (m *Model) switchRecipient(name string, view bool) tea.Cmd {
	name = normalRecipient(name)
	if name == m.Recipient() && (!view || m.viewingAgent(name)) {
		return nil
	}
	m.saveDraft()
	m.recipient = name
	m.restoreDraft(name)
	if view {
		return m.showAgent(name)
	}
	return nil
}

func (m *Model) viewingAgent(name string) bool {
	if name == domainRoot {
		return m.child == nil
	}
	return m.child != nil && m.child.name == name
}

func (m *Model) returnToLead() tea.Cmd {
	return m.switchRecipient(domainRoot, true)
}

func (m *Model) saveDraft() {
	key, value := m.Recipient(), m.input.Value()
	if stash := m.historyDraft; stash != nil {
		switch {
		case stash.key != key:
			m.historyDraft = nil
		case value == stash.text:
			m.persistDraft(key, stash.saved)
			return
		default:
			m.historyDraft = nil
		}
	}
	m.persistDraft(key, value)
}

func (m *Model) restoreDraft(name string) {
	m.loadRecipientDraft(name)
}

func (m *Model) Drafts() map[string]string {
	drafts := make(map[string]string, len(m.drafts))
	for name, draft := range m.drafts {
		drafts[name] = draft
	}
	return drafts
}

func (m *Model) Composer() string { return m.input.Value() }

func (m *Model) SetComposer(text string) {
	if text == "" {
		m.input.Reset()
		return
	}
	m.input.SetValue(text)
}

func (m *Model) restoreComposer(text string) {
	current := strings.TrimSpace(m.input.Value())
	switch {
	case text == "":
	case current == "":
		m.input.SetValue(text)
	default:
		m.input.SetValue(text + "\n\n" + m.input.Value())
	}
}

func (m *Model) enqueue(text string) {
	m.queued = append(m.queued, text)
	m.feed.Queue(text)
}

func (m *Model) unqueue(texts []string) {
	for _, text := range texts {
		for i, queued := range m.queued {
			if queued == text {
				m.queued = append(m.queued[:i], m.queued[i+1:]...)
				break
			}
		}
	}
	m.feed.Unqueue(texts)
}

func (m *Model) queueEdit() tea.Cmd {
	return m.beginQueueEdit()
}

func (m *Model) Queue() []string { return append([]string(nil), m.queued...) }

func (m *Model) recipientWorking() bool {
	if m.session == nil {
		return false
	}
	if m.Recipient() == domainRoot {
		return m.session.Agent.Status().Running
	}
	view, ok := m.agents.named(m.Recipient())
	return ok && view.Working()
}

func (m *Model) recipientStatus() string {
	if m.Recipient() == domainRoot {
		switch {
		case m.session == nil && m.opening:
			return "opening"
		case m.session == nil:
			return ""
		case m.running:
			return "working"
		case m.sessionDead():
			return "disconnected"
		default:
			return "idle"
		}
	}
	if view, ok := m.agents.named(m.Recipient()); ok {
		if view.Working() {
			return firstNonEmpty(view.Status, "working")
		}
		return firstNonEmpty(view.Status, "idle")
	}
	return ""
}

func (m *Model) interruptRecipient() tea.Cmd {
	if m.session == nil {
		return nil
	}
	if m.Recipient() == domainRoot {
		m.session.Agent.Abort()
		return nil
	}
	m.recordTimeline("interrupt", m.Recipient(), "", "")
	return m.interrupt(m.Recipient())
}
