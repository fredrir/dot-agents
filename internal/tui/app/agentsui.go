package app

import (
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/notify"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/palette"
)

type b3State struct {
	unread map[string]int
	prior map[string]string

	notifier        *notify.Notifier
	notifierEnabled bool

	approvals        []agent.ApprovalRequest
	permissionDecide func(callID string, decision agent.Decision)

	lastPlanNotice time.Time
}

var (
	b3StatesMu sync.Mutex
	b3States   = map[*Model]*b3State{}
)

func b3StateFor(m *Model) *b3State {
	if m == nil {
		return &b3State{unread: map[string]int{}, prior: map[string]string{}}
	}
	b3StatesMu.Lock()
	defer b3StatesMu.Unlock()
	state, ok := b3States[m]
	if !ok {
		state = &b3State{unread: map[string]int{}, prior: map[string]string{}}
		b3States[m] = state
	}
	return state
}

func init() {
	registerAction(keymap.Agents, func(m *Model) tea.Cmd { return m.openAgentsOverview() })
	registerAction(keymap.Timeline, func(m *Model) tea.Cmd { return m.openTimeline() })
	registerAction(keymap.Rewind, func(m *Model) tea.Cmd { return m.openRewindPicker() })
	registerAction(keymap.Plan, func(m *Model) tea.Cmd { return m.SetMode(ModePlan) })
	registerAction(keymap.Mode, func(m *Model) tea.Cmd { return m.cycleMode() })

	registerOverlay("agents-open", b3AgentsOpen)
	registerOverlay("agents-return", b3AgentsReturn)
	registerOverlay("permission-answer", b3PermissionAnswer)

	registerCommand(palette.Item{Title: "/agents", Value: "agents"}, func(m *Model) tea.Cmd {
		return m.openAgentsOverview()
	})
	registerCommand(palette.Item{Title: "/timeline", Value: "timeline"}, func(m *Model) tea.Cmd {
		return m.openTimeline()
	})
	registerCommand(palette.Item{Title: "/rewind", Value: "rewind"}, func(m *Model) tea.Cmd {
		return m.openRewindPicker()
	})
	registerCommand(palette.Item{Title: "/permissions", Value: "permissions"}, func(m *Model) tea.Cmd {
		return m.permissionsCommand()
	})
	registerCommand(palette.Item{Title: "/plan", Value: "plan"}, func(m *Model) tea.Cmd {
		return m.SetMode(ModePlan)
	})

	registerEventHook(b3EventHook)
	registerTeamHook(b3TeamHook)
	registerModeHook(b3ModeHook)
	registerNotification(b3NotificationHook)
	registerStatus(func(m *Model) (left, right string) {
		return "", m.b3FooterStatus()
	})
	registerMessage(func(m *Model, msg rewindDoneMsg) tea.Cmd { return m.onRewindDone(msg) })
}

type b3OverviewModal struct {
	*agentsview.Overview
}

func (o *b3OverviewModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	event, cmd, handled := o.Overview.Handle(msg)
	switch event.Kind {
	case "open":
		event.Kind = "agents-open"
	case "return":
		event.Kind = "agents-return"
	}
	return event, cmd, handled
}

func (m *Model) openAgentsOverview() tea.Cmd {
	if _, ok := m.modal().(*b3OverviewModal); ok {
		return nil
	}
	if viewed := m.ViewedAgent(); viewed != "" {
		m.clearUnread(viewed)
	}
	overview := agentsview.NewOverview()
	overview.Set(m.agents.list(), m.UnreadCounts(), m.ViewedAgent())
	return m.pushModal(&b3OverviewModal{Overview: overview})
}

func b3AgentsOpen(m *Model, event overlay.Event) tea.Cmd {
	if event.Value == "" {
		return m.popModal()
	}
	m.clearUnread(event.Value)
	return tea.Batch(m.popModal(), m.showAgent(event.Value))
}

func b3AgentsReturn(m *Model, _ overlay.Event) tea.Cmd {
	return tea.Batch(m.popModal(), m.returnToLead())
}

func (m *Model) ViewedAgent() string {
	if m.child == nil {
		return ""
	}
	return m.child.name
}

func (m *Model) Unread(name string) int {
	if name == "" {
		return 0
	}
	return b3StateFor(m).unread[name]
}

func (m *Model) UnreadCounts() map[string]int {
	state := b3StateFor(m)
	counts := make(map[string]int, len(state.unread))
	for name, count := range state.unread {
		if count > 0 {
			counts[name] = count
		}
	}
	return counts
}

func (m *Model) UnreadTotal() int {
	total := 0
	for _, count := range b3StateFor(m).unread {
		total += count
	}
	return total
}

func (m *Model) ClearUnread(name string) { m.clearUnread(name) }

func (m *Model) b3FooterStatus() string {
	t := m.theme
	parts := make([]string, 0, 2)
	if pending := m.PendingPermissionCount(); pending > 0 {
		text := "permission needed"
		if pending > 1 {
			text = fmt.Sprintf("permission needed, %d", pending)
		}
		parts = append(parts, t.Warning.Render(text))
	}
	if unread := m.UnreadTotal(); unread > 0 {
		parts = append(parts, t.Accent.Render(fmt.Sprintf("%d unread", unread)))
	}
	return strings.Join(parts, "   ")
}

func (m *Model) clearUnread(name string) {
	if name == "" {
		return
	}
	delete(b3StateFor(m).unread, name)
}

func (m *Model) incrementUnread(name string) {
	if name == "" {
		return
	}
	state := b3StateFor(m)
	state.unread[name]++
}

func (m *Model) FeatureTeam(updates []client.TeamUpdate) tea.Cmd {
	for _, update := range updates {
		m.agents.apply(update)
	}
	if featureTeamHook == nil {
		return nil
	}
	return featureTeamHook(m, updates)
}

func (m *Model) FeatureEvent(event agent.Event) tea.Cmd {
	if featureEventHook == nil {
		return nil
	}
	return featureEventHook(m, event)
}

func b3TeamHook(m *Model, updates []client.TeamUpdate) tea.Cmd {
	state := b3StateFor(m)
	var cmds []tea.Cmd
	for _, update := range updates {
		if update.Reset {
			state.prior = make(map[string]string, len(update.Agents))
			for _, view := range update.Agents {
				state.prior[view.Name] = view.Status
			}
			continue
		}
		for _, view := range update.Agents {
			if view.Depth == 0 {
				state.prior[view.Name] = view.Status
				continue
			}
			previous, seen := state.prior[view.Name]
			state.prior[view.Name] = view.Status
			if !seen {
				m.recordTimeline("delegation", view.Name, b3Task(view), "started")
				continue
			}
			if !b3WorkingStatus(previous) || view.Working() {
				continue
			}

			viewed := m.ViewedAgent() == view.Name
			status := "done"
			text := b3Task(view)
			if b3FailedStatus(view) {
				status = "failed"
				if view.LastError != "" {
					text = view.LastError
				} else {
					text = b3FirstNonEmpty(view.Status, "failed")
				}
			} else if text == "" {
				text = "finished"
			}
			m.recordTimeline("result", view.Name, text, status)
			if viewed {
				continue
			}
			m.incrementUnread(view.Name)
			kind := notify.Done
			if status == "failed" {
				kind = notify.Failed
			}
			cmds = append(cmds, m.NotificationCommand(kind, view.Name, "", text))
			cmds = append(cmds, m.notify(
				fmt.Sprintf("%s %s, %d unread", view.Name, status, m.UnreadTotal()), toastInfo))
		}
	}
	if viewed := m.ViewedAgent(); viewed != "" {
		m.clearUnread(viewed)
	}
	return tea.Batch(cmds...)
}

func b3WorkingStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "starting", "running":
		return true
	}
	return false
}

func b3Task(view client.AgentView) string {
	return b3OneLine(b3FirstNonEmpty(view.Description, view.Status))
}

func b3FailedStatus(view client.AgentView) bool {
	if strings.TrimSpace(view.LastError) != "" {
		return true
	}
	status := strings.ToLower(strings.TrimSpace(view.Status))
	return strings.Contains(status, "fail") || strings.Contains(status, "error") || strings.Contains(status, "block")
}

func b3FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func b3OneLine(text string) string { return textsafe.OneLine(text) }

func b3SafeText(text string) string { return textsafe.Display(text) }

func b3Clip(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimRight(string(runes[:limit]), " ") + "…"
}

func b3Truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return xansi.Truncate(text, width, "…")
}

func b3Wrap(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	text = strings.ReplaceAll(text, "\t", "    ")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	raw := strings.Split(xansi.Wrap(text, width, ""), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimRight(line, " ")
		if xansi.StringWidth(line) > width {
			line = xansi.Truncate(line, width, "…")
		}
		lines = append(lines, line)
	}
	return lines
}

func b3Fit(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = b3Truncate(text, width)
	if pad := width - xansi.StringWidth(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	return text
}
