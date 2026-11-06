package app

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

type roster struct {
	order []string
	byID  map[string]client.AgentView
}

func newRoster() roster { return roster{byID: map[string]client.AgentView{}} }

func (r *roster) apply(update client.TeamUpdate) {
	if update.Reset {
		*r = newRoster()
	}
	for _, view := range update.Agents {
		if _, known := r.byID[view.ID]; !known {
			r.order = append(r.order, view.ID)
		}
		r.byID[view.ID] = view
	}
}

func (r roster) list() []client.AgentView {
	views := make([]client.AgentView, 0, len(r.order))
	for _, id := range r.order {
		views = append(views, r.byID[id])
	}
	return views
}

func (r roster) children() []client.AgentView {
	return slices.DeleteFunc(r.list(), func(view client.AgentView) bool { return view.Depth == 0 })
}

func (r roster) working() int {
	count := 0
	for _, view := range r.children() {
		if view.Working() {
			count++
		}
	}
	return count
}

func (r roster) named(name string) (client.AgentView, bool) {
	for _, view := range r.byID {
		if view.Name == name {
			return view, true
		}
	}
	return client.AgentView{}, false
}

// childView shows a subagent's persisted transcript, refreshed incrementally as the kernel reports changes.
type childView struct {
	name    string
	feed    *transcript.Feed
	view    *transcript.Viewport
	seq     int64
	loading bool
	stale   bool
}

type childMsg struct {
	gen     int
	name    string
	entries []client.Entry
	err     error
}

func (m *Model) onTeam(updates []client.TeamUpdate) tea.Cmd {
	for _, update := range updates {
		m.agents.apply(update)
	}
	if m.child == nil {
		return nil
	}
	m.child.stale = true
	return m.loadChild()
}

func (m *Model) showAgent(name string) tea.Cmd {
	if name == "" || name == domain.RootName {
		m.child = nil
		return nil
	}
	m.child = &childView{name: name, feed: transcript.NewFeed(), view: transcript.NewViewport(), stale: true}
	return m.loadChild()
}

func (m *Model) loadChild() tea.Cmd {
	child := m.child
	if child == nil || child.loading || !child.stale || m.session == nil {
		return nil
	}
	view, ok := m.agents.named(child.name)
	if !ok || view.Session == "" {
		return nil
	}
	child.loading, child.stale = true, false
	member, gen, after := m.session.Member, m.gen, child.seq
	return func() tea.Msg {
		entries, err := member.Transcript(m.ctx, view.Session, after)
		return childMsg{gen: gen, name: child.name, entries: entries, err: err}
	}
}

func (m *Model) onChild(msg childMsg) tea.Cmd {
	child := m.child
	if msg.gen != m.gen || child == nil || child.name != msg.name {
		return nil
	}
	child.loading = false
	if msg.err != nil {
		return m.notify(msg.err.Error(), toastError)
	}
	for _, entry := range msg.entries {
		child.feed.Commit(entry.Message)
		child.seq = entry.Seq
	}
	if view, ok := m.agents.named(child.name); ok && !view.Working() {
		child.feed.Settle()
	}
	return tea.Batch(m.loadChild(), m.animate())
}

func (m *Model) childAgent() (client.AgentView, bool) {
	if m.child == nil {
		return client.AgentView{}, false
	}
	return m.agents.named(m.child.name)
}

func (m *Model) send(name, text string) tea.Cmd {
	member := m.session.Member
	return func() tea.Msg {
		if err := member.SendUserMessage(context.WithoutCancel(m.ctx), name, text); err != nil {
			return toastMsg{text: err.Error(), level: toastError}
		}
		return nil
	}
}

func (m *Model) interrupt(name string) tea.Cmd {
	member := m.session.Member
	return func() tea.Msg {
		if err := member.Interrupt(context.WithoutCancel(m.ctx), name); err != nil {
			return toastMsg{text: err.Error(), level: toastError}
		}
		return nil
	}
}
