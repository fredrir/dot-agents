package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

// Mode is the visible execution mode. Phase C wires enforcement in the agent;
// phase A stores and displays it.
type Mode string

const (
	// ModeNormal asks for approval before mutating tools.
	ModeNormal Mode = "normal"
	// ModePlan denies mutations and asks the agent to present a plan.
	ModePlan Mode = "plan"
	// ModeAuto allows mutating tools without approval.
	ModeAuto Mode = "auto"
)

func (m Mode) String() string { return string(m) }

// Mode reports the current execution mode.
func (m *Model) Mode() Mode {
	if m.mode == "" {
		return ModeNormal
	}
	return m.mode
}

// SetMode changes the execution mode and displays it.
func (m *Model) SetMode(mode Mode) tea.Cmd { return m.setMode(mode) }

func (m *Model) setMode(mode Mode) tea.Cmd {
	switch mode {
	case ModeNormal, ModePlan, ModeAuto:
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
	next := ModeNormal
	switch m.Mode() {
	case ModeNormal:
		next = ModePlan
	case ModePlan:
		next = ModeAuto
	case ModeAuto:
		next = ModeNormal
	}
	return m.setMode(next)
}

// TimelineEntry is one notable event in the conversation timeline. Phase C
// replaces the in-memory list with the timeline dialog's data source.
type TimelineEntry struct {
	At     time.Time
	Kind   string
	Agent  string
	Text   string
	Status string
}

// recordTimeline appends a timeline entry. Keeping the data here means phase C
// only has to render it; the recording sites do not change.
func (m *Model) recordTimeline(kind, agent, text, status string) {
	entry := TimelineEntry{At: time.Now(), Kind: kind, Agent: agent, Text: text, Status: status}
	m.timeline = append(m.timeline, entry)
	if len(m.timeline) > timelineLimit {
		m.timeline = append([]TimelineEntry(nil), m.timeline[len(m.timeline)-timelineLimit:]...)
	}
}

// Timeline returns a copy of the recorded timeline.
func (m *Model) Timeline() []TimelineEntry {
	return append([]TimelineEntry(nil), m.timeline...)
}

// Notification describes an event worth surfacing outside the TUI.
type Notification struct {
	Kind  string
	Title string
	Text  string
}

var notificationHook func(*Model, Notification) tea.Cmd

// registerNotification installs the phase C notification transport. It
// returns a tea.Cmd so the transport can emit tea.RawMsg escape sequences.
func registerNotification(fn func(*Model, Notification) tea.Cmd) {
	if fn == nil {
		panic("app: registerNotification: nil handler")
	}
	if notificationHook != nil {
		panic("app: registerNotification: already registered")
	}
	notificationHook = fn
}

// notifyEvent lets the phase C notification package observe turn completion.
// Callers batch the returned command so terminal bells and OSC sequences reach
// the renderer.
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

// Recipient reports who the composer sends to: the root agent or a child.
func (m *Model) Recipient() string {
	recipient := strings.TrimSpace(m.recipient)
	if recipient == "" {
		return domainRoot
	}
	return recipient
}

// SetRecipient switches who new messages go to without changing the viewed
// transcript, preserving a draft per recipient.
func (m *Model) SetRecipient(name string) tea.Cmd { return m.switchRecipient(name, false) }

func normalRecipient(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return domainRoot
	}
	return name
}

// switchRecipient saves the current draft, restores the draft of name and,
// when view is true, shows that agent's transcript.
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

// viewingAgent reports whether the feed on screen belongs to name.
func (m *Model) viewingAgent(name string) bool {
	if name == domainRoot {
		return m.child == nil
	}
	return m.child != nil && m.child.name == name
}

// returnToLead switches both the recipient and the viewed transcript back to
// the root agent without interrupting any child.
func (m *Model) returnToLead() tea.Cmd {
	return m.switchRecipient(domainRoot, true)
}

// saveDraft stores the composer value for the current recipient.
func (m *Model) saveDraft() {
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	value := m.input.Value()
	if value == "" {
		delete(m.drafts, m.Recipient())
		return
	}
	m.drafts[m.Recipient()] = value
}

// restoreDraft loads the draft for name, replacing the composer contents.
func (m *Model) restoreDraft(name string) {
	if draft := m.drafts[normalRecipient(name)]; draft != "" {
		m.input.SetValue(draft)
		return
	}
	m.input.Reset()
}

// Drafts returns a copy of every recipient draft.
func (m *Model) Drafts() map[string]string {
	drafts := make(map[string]string, len(m.drafts))
	for name, draft := range m.drafts {
		drafts[name] = draft
	}
	return drafts
}

// Composer is the current composer text, for tests and feature dialogs.
func (m *Model) Composer() string { return m.input.Value() }

// SetComposer replaces the composer text, for tests and feature dialogs.
func (m *Model) SetComposer(text string) {
	if text == "" {
		m.input.Reset()
		return
	}
	m.input.SetValue(text)
}

// restoreComposer puts text back after a failed send without clobbering newer
// typing. Existing text keeps its position at the end.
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

// enqueue records a typed message waiting for the root agent and shows it in the
// transcript as pending.
func (m *Model) enqueue(text string) {
	m.queued = append(m.queued, text)
	m.feed.Queue(text)
}

// unqueue drops messages the agent handed back.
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

// queueEdit pulls the newest queued message back into the composer, preserving
// the order of the rest. Phase C can swap this for agent.Queued/UpdateQueued.
func (m *Model) queueEdit() tea.Cmd {
	if len(m.queued) == 0 {
		return m.notify("no queued messages", toastInfo)
	}
	text := m.queued[len(m.queued)-1]
	m.queued = m.queued[:len(m.queued)-1]
	m.feed.Unqueue([]string{text})
	m.restoreComposer(text)
	return nil
}

// Queue returns a copy of the queued typed messages.
func (m *Model) Queue() []string { return append([]string(nil), m.queued...) }

// recipientWorking reports whether the recipient has an active turn.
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

// recipientStatus is the short status shown on the composer top rule.
func (m *Model) recipientStatus() string {
	if m.Recipient() == domainRoot {
		switch {
		case m.session == nil && m.opening:
			return "opening"
		case m.session == nil:
			return ""
		case m.running:
			return "working"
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

// interruptRecipient stops only the agent the composer targets.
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

func (m *Model) draftModeLabel() string {
	return fmt.Sprintf("%s %s", m.keys.Hint(keymap.Mode), m.Mode())
}
