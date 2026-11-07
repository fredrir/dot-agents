package app

// Phase B3: propagate smart/plan/auto/normal to the running agent and explain
// plan restrictions when a tool is refused.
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
	"github.com/fredrir/dot-agents/internal/session"
)

// b3AgentMode maps the visible mode onto the agent's wire mode. The empty and
// unknown values fall back to smart, matching the agent and kernel defaults.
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
	m.applySessionMode(mode)
	if mode == ModePlan {
		m.recordTimeline("mode", domainRoot,
			"mutations and delegation are blocked; read-only tools still run; a tool already running is not stopped", "plan")
	}
	return nil
}

// applySessionMode propagates the visible mode through the session so the
// kernel can broadcast it to live native children. A borrowed test session
// without a kernel falls back to the root agent only.
func (m *Model) applySessionMode(mode Mode) {
	if m.session == nil || m.session.Agent == nil {
		return
	}
	agentMode := b3AgentMode(mode)
	if m.session.Member != nil {
		// Session.SetMode updates the kernel and the root agent together, so
		// live children and future children see the same mode. Never bypass it
		// with Agent.SetMode when a kernel-backed session is attached.
		if err := m.session.SetMode(string(agentMode)); err != nil {
			m.addIssue(IssueWarn, "execution mode was not applied", err.Error(), true, nil)
			return
		}
		m.reconcilePermissions()
		return
	}
	// Borrowed test sessions have no kernel; the root agent is all there is.
	m.session.Agent.SetMode(agentMode)
	m.reconcilePermissions()
}

// sessionMode reports the session's mode, preferring the kernel so a
// reconnected or resumed team starts in the mode its children already have.
func (m *Model) sessionMode() (Mode, bool) { return ModeFromSession(m.session) }

// ModeFromSession reports the visible mode for a session. A kernel-backed
// session reports the team mode so attach picks up the mode its children
// already have; a borrowed agent-only session reports the root agent's mode.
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

// b3EventHook is the single feature event observer. It reconciles the mode,
// maintains the permission queue and records timeline entries.
func b3EventHook(m *Model, event agent.Event) tea.Cmd {
	b3ReconcileAgentMode(m)

	var cmds []tea.Cmd
	switch event.Kind {
	case agent.EventApprovalRequested:
		cmds = append(cmds, b3PermissionRequested(m, event.Approval))
	case agent.EventApprovalResolved:
		cmds = append(cmds, b3PermissionResolved(m, event.Approval, event.Decision, event.Cancelled, event.TimedOut))
	default:
		// Only approval events need shell-side work; the rest are recorded by
		// the event observer or rendered by the feed.
	}
	b3TimelineEvent(m, event)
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
	if current, ok := m.sessionMode(); ok && b3AgentMode(current) == want {
		return
	}
	m.applySessionMode(m.Mode())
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

// modeWelcomeHint is the one-line explanation shown on the welcome screen for
// the current execution mode.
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
