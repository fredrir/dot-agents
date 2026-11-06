package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dustin/go-humanize"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

const (
	pickCommand  = "command"
	pickModel    = "model"
	pickThinking = "thinking"
	pickAgent    = "agent"
	pickResume   = "resume"

	conversationLimit = 50
	openerChars       = 80
)

var commands = []palette.Item{
	{Title: "/model", Value: "model"},
	{Title: "/thinking", Hint: "shift+tab", Value: "thinking"},
	{Title: "/agents", Hint: "ctrl+g", Value: "agents"},
	{Title: "/resume", Value: "resume"},
	{Title: "/new", Value: "new"},
	{Title: "/toggle-thinking", Hint: "ctrl+t", Value: "toggle-thinking"},
	{Title: "/toggle-tools", Hint: "ctrl+o", Value: "toggle-tools"},
	{Title: "/quit", Hint: "ctrl+d", Value: "quit"},
}

func commandNamed(text string) (string, bool) {
	for _, command := range commands {
		if command.Title == text {
			return command.Value, true
		}
	}
	return "", false
}

func (m *Model) run(command string) tea.Cmd {
	switch command {
	case "model":
		m.pickModel()
	case "thinking":
		m.pickThinking()
	case "agents":
		m.pickAgent()
	case "resume":
		return m.listConversations()
	case "new":
		return m.open("", "", "")
	case "toggle-thinking":
		m.showThinking = !m.showThinking
	case "toggle-tools":
		m.showTools = !m.showTools
	case "quit":
		return m.quit()
	}
	return nil
}

func (m *Model) openPicker(kind, title string, items []palette.Item, current string) {
	m.palette.Open(kind, title, items, true, current)
}

func (m *Model) choose() tea.Cmd {
	item, ok := m.palette.Selected()
	kind := m.palette.Kind
	m.palette.Close()
	if !ok || m.session == nil {
		return nil
	}
	switch kind {
	case pickModel:
		agent := m.session.Agent
		return func() tea.Msg {
			if err := agent.SetModel(item.Value); err != nil {
				return toastMsg{text: err.Error(), level: toastError, until: time.Now().Add(toastFor)}
			}
			return nil
		}
	case pickThinking:
		_ = m.session.Agent.SetThinking(item.Value)
	case pickAgent:
		return m.showAgent(item.Value)
	case pickResume:
		return m.open(item.Value, "", "")
	}
	return nil
}

func (m *Model) pickModel() {
	if m.session == nil {
		return
	}
	var items []palette.Item
	for _, ref := range m.deps.Catalog.Refs() {
		provider, id, _ := strings.Cut(ref, "/")
		name := id
		if _, model, err := m.deps.Catalog.File().Lookup(ref); err == nil && model.Name != "" {
			name = model.Name
		}
		items = append(items, palette.Item{Title: name, Hint: provider, Value: ref})
	}
	m.openPicker(pickModel, "model", items, m.session.Agent.Status().Model.Ref)
}

func thinkingLevels(model llm.Model) []string {
	if len(model.Thinking) == 0 {
		return nil
	}
	return append([]string{"off"}, model.Thinking...)
}

func (m *Model) pickThinking() {
	if m.session == nil {
		return
	}
	status := m.session.Agent.Status()
	levels := thinkingLevels(status.Model)
	if len(levels) == 0 {
		m.toast = toast{text: status.Model.Name + " has no thinking levels", until: time.Now().Add(toastFor)}
		return
	}
	items := make([]palette.Item, 0, len(levels))
	for _, level := range levels {
		items = append(items, palette.Item{Title: level, Value: level})
	}
	m.openPicker(pickThinking, "thinking", items, status.Thinking)
}

func (m *Model) cycleThinking() {
	if m.session == nil {
		return
	}
	status := m.session.Agent.Status()
	if levels := thinkingLevels(status.Model); len(levels) > 0 {
		_ = m.session.Agent.SetThinking(levels[(slices.Index(levels, status.Thinking)+1)%len(levels)])
	}
}

func (m *Model) pickAgent() {
	views := m.agents.list()
	if len(views) <= 1 {
		m.toast = toast{text: "no subagents yet", until: time.Now().Add(toastFor)}
		return
	}
	items := make([]palette.Item, 0, len(views))
	for _, view := range views {
		hint := view.Status
		if view.CurrentTool != "" {
			hint = view.CurrentTool
		}
		items = append(items, palette.Item{Title: strings.Repeat("  ", int(view.Depth)) + view.Name, Hint: hint, Value: view.Name})
	}
	current := domain.RootName
	if m.child != nil {
		current = m.child.name
	}
	m.openPicker(pickAgent, "agent", items, current)
}

func (m *Model) listConversations() tea.Cmd {
	q, cwd := m.deps.Store.Q(), m.deps.Cwd
	var current string
	if m.session != nil {
		current = m.session.Team
	}
	return func() tea.Msg {
		rows, err := q.ListConversations(m.ctx, conversationLimit)
		if err != nil {
			return toastMsg{text: err.Error(), level: toastError, until: time.Now().Add(toastFor)}
		}
		items := make([]palette.Item, 0, len(rows))
		for _, row := range rows {
			if row.ID == current {
				continue
			}
			hint := humanize.Time(time.UnixMilli(row.UpdatedAt))
			if row.Cwd != cwd {
				hint = filepath.Base(row.Cwd) + "  " + hint
			}
			items = append(items, palette.Item{Title: opener(row.Opener), Hint: hint, Value: row.ID})
		}
		if len(items) == 0 {
			return toastMsg{text: "no other conversations", until: time.Now().Add(toastFor)}
		}
		return sessionsMsg{items: items}
	}
}

func opener(body string) string {
	var message llm.Message
	if err := json.Unmarshal([]byte(body), &message); err != nil || message.Text() == "" {
		return "untitled"
	}
	text := strings.Join(strings.Fields(message.Text()), " ")
	if runes := []rune(text); len(runes) > openerChars {
		return string(runes[:openerChars-1]) + "…"
	}
	return text
}

func compact(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
}
