package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/session"
)

func b3AgentMode(mode Mode) agent.Mode {
	switch mode {
	case ModePlan:
		return agent.ModePlan
	case ModeAuto:
		return agent.ModeAuto
	case ModeNormal:
		return agent.ModeNormal
	case ModeSmart:
		return agent.ModeSmart
	default:
		return agent.ModeSmart
	}
}

func ReconcileMode(ui Mode, running agent.Mode) agent.Mode {
	want := b3AgentMode(ui)
	if running == want {
		return running
	}
	return want
}

func b3ModeHook(m *Model, mode Mode) tea.Cmd {
	m.applySessionMode(mode)
	if mode == ModePlan {
		m.recordTimeline("mode", domainRoot,
			"mutations and delegation are blocked; read-only tools still run; a tool already running is not stopped", "plan")
	}
	return nil
}

func (m *Model) applySessionMode(mode Mode) {
	if m.session == nil || m.session.Agent == nil {
		return
	}
	agentMode := b3AgentMode(mode)
	if m.session.Member != nil {
		if err := m.session.SetMode(string(agentMode)); err != nil {
			m.addIssue(IssueWarn, "execution mode was not applied", err.Error(), true, nil)
			return
		}
		m.reconcilePermissions()
		return
	}
	m.session.Agent.SetMode(agentMode)
	m.reconcilePermissions()
}

func (m *Model) sessionMode() (Mode, bool) { return ModeFromSession(m.session) }

func ModeFromSession(s *session.Session) (Mode, bool) {
	if s == nil || s.Agent == nil {
		return ModeSmart, false
	}
	value := string(s.Agent.Mode())
	if s.Member != nil {
		value = s.Mode()
	}
	switch Mode(value) {
	case ModeSmart:
		return ModeSmart, true
	case ModePlan:
		return ModePlan, true
	case ModeAuto:
		return ModeAuto, true
	case ModeNormal:
		return ModeNormal, true
	default:
		return ModeSmart, false
	}
}

func b3EventHook(m *Model, event agent.Event) tea.Cmd {
	b3ReconcileAgentMode(m)

	var cmds []tea.Cmd
	switch event.Kind {
	case agent.EventApprovalRequested:
		cmds = append(cmds, b3PermissionRequested(m, event.Approval))
	case agent.EventApprovalResolved:
		cmds = append(cmds, b3PermissionResolved(m, event.Approval, event.Decision, event.Cancelled, event.TimedOut))
	default:
	}
	b3TimelineEvent(m, event)
	cmds = append(cmds, b3PlanBlocked(m, event))
	return tea.Batch(cmds...)
}

func b3ReconcileAgentMode(m *Model) {
	if m.session == nil || m.session.Agent == nil {
		return
	}
	want := b3AgentMode(m.Mode())
	if current, ok := m.sessionMode(); ok && b3AgentMode(current) == want {
		return
	}
	m.applySessionMode(m.Mode())
}

func b3PlanBlocked(m *Model, event agent.Event) tea.Cmd {
	if event.Kind != agent.EventMessage || event.Message.Role != llm.RoleTool {
		return nil
	}
	for _, part := range event.Message.Parts {
		if part.Kind != llm.PartToolResult {
			continue
		}
		plan := part.Summary == "plan mode" || strings.HasPrefix(part.Text, "plan mode:")
		denied := part.Summary == "denied" || strings.HasPrefix(part.Text, "permission denied:")
		if !plan && !denied {
			continue
		}
		if m.Mode() != ModePlan {
			continue
		}
		state := b3StateFor(m)
		if time.Since(state.lastPlanNotice) < 5*time.Second {
			return nil
		}
		state.lastPlanNotice = time.Now()
		return m.notify("plan mode blocked "+part.Name+"; read-only tools still run", toastInfo)
	}
	return nil
}

func modeWelcomeHint(mode Mode) string {
	switch mode {
	case ModePlan:
		return "mutations and delegation are hard-blocked; read-only tools still run"
	case ModeAuto:
		return "trusts every tool; no approval prompts"
	case ModeNormal:
		return "manual; asks before edits, writes, bash and delegation"
	default:
		return "auto inside the workspace; asks at the boundary or for unknown tools"
	}
}
