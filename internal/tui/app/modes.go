package app

// Phase B3: propagate normal/plan/auto to the running agent and explain plan
// restrictions when a tool is refused.
//
// The shell owns the visible Mode and already prints it in the composer rule.
// Once the agent-safety enforcement landed, featureModeHook became the bridge
// to agent.SetMode; this file registers it. Agent.SetMode also settles pending
// approvals (auto allows them once, plan denies them), so the mode switch
// reconciles the permission queue.

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

func b3AgentMode(mode Mode) agent.Mode {
	switch mode {
	case ModePlan:
		return agent.ModePlan
	case ModeAuto:
		return agent.ModeAuto
	default:
		return agent.ModeNormal
	}
}

// ReconcileMode reports the agent mode that matches the visible mode. It is
// exposed for tests and intentionally pure.
func ReconcileMode(ui Mode, running agent.Mode) agent.Mode {
	want := b3AgentMode(ui)
	if running == want {
		return running
	}
	return want
}

func b3ModeHook(m *Model, mode Mode) tea.Cmd {
	if m.session != nil && m.session.Agent != nil {
		m.session.Agent.SetMode(b3AgentMode(mode))
		m.reconcilePermissions()
	}
	if mode == ModePlan {
		m.recordTimeline("mode", domainRoot,
			"mutations and delegation are blocked; read-only tools still run", "plan")
	}
	return nil
}

// b3EventHook is the single feature event observer. It reconciles the mode,
// maintains the permission queue and records timeline entries.
func b3EventHook(m *Model, event agent.Event) tea.Cmd {
	b3ReconcileAgentMode(m)

	var cmds []tea.Cmd
	switch event.Kind {
	case agent.EventApprovalRequested:
		cmds = append(cmds, b3PermissionRequested(m, event.Approval))
	case agent.EventApprovalResolved:
		cmds = append(cmds, b3PermissionResolved(m, event.Approval, event.Decision, event.Cancelled))
	}
	cmds = append(cmds, b3TimelineEvent(m, event))
	cmds = append(cmds, b3PlanBlocked(m, event))
	return tea.Batch(cmds...)
}

// b3ReconcileAgentMode keeps the live agent on the mode shown in the UI. The UI
// is the source of truth; the agent is corrected if a reconnect or a direct
// agent change left it stale.
func b3ReconcileAgentMode(m *Model) {
	if m.session == nil || m.session.Agent == nil {
		return
	}
	want := b3AgentMode(m.Mode())
	if m.session.Agent.Mode() == want {
		return
	}
	m.session.Agent.SetMode(want)
}

// b3PlanBlocked adds a throttled toast when plan mode produces a synthetic tool
// result. The timeline entry and transcript result are recorded separately.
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
