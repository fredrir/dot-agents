package app

// Phase B3: the permission dialog for mutating and delegating tool calls.
//
// The agent emits EventApprovalRequested and blocks until Decide answers it.
// The shell leaves Agent.Approvals nil, so this dialog is the only way a normal
// mode session can continue. Requests are queued: one dialog is shown at a
// time, and resolving it advances to the next pending request. Switching the
// agent to auto or plan settles the queue inside the agent; the resolved events
// close the dialogs here.

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/notify"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type permissionModal struct {
	request agent.ApprovalRequest
	pending int
	scroll  int
}

var _ overlay.Modal = (*permissionModal)(nil)

func newPermissionModal(request agent.ApprovalRequest, pending int) *permissionModal {
	return &permissionModal{request: request, pending: max(pending, 1)}
}

func init() {
	registerOverlay("permission-mode", func(m *Model, event overlay.Event) tea.Cmd {
		if event.Action == "cycle" {
			return m.cycleMode()
		}
		return m.SetMode(Mode(event.Value))
	})
}

func (p *permissionModal) Kind() overlay.Kind { return overlay.Center }
func (p *permissionModal) Title() string      { return "Permission needed" }

func (p *permissionModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "y", "Y", "enter":
			return p.answer("allow"), nil, true
		case "a", "A":
			return p.answer("always"), nil, true
		case "n", "N", "d", "D", "esc":
			return p.answer("deny"), nil, true
		case "ctrl+m", "alt+m":
			// The shell switches modes through an explicit event; a focused
			// dialog never leaks a declined key into the app key handler.
			return overlay.Event{Kind: "permission-mode", Action: "cycle"}, nil, true
		case "ctrl+p", "alt+p":
			return overlay.Event{Kind: "permission-mode", Value: string(ModePlan)}, nil, true
		case "j", "down":
			p.scroll++
			return overlay.Event{}, nil, true
		case "k", "up":
			p.scroll = max(p.scroll-1, 0)
			return overlay.Event{}, nil, true
		case "pgdown":
			p.scroll += 8
			return overlay.Event{}, nil, true
		case "pgup":
			p.scroll = max(p.scroll-8, 0)
			return overlay.Event{}, nil, true
		}
		// A focused permission dialog must never leak typing to the composer.
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			p.scroll = max(p.scroll-modalWheelLines, 0)
		case tea.MouseWheelDown:
			p.scroll += modalWheelLines
		default:
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		// The approval body has no selectable rows; keep the click inside the
		// dialog so it cannot reach the transcript behind it.
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

// Scroll moves the preview by delta lines; the shell forwards wheel and
// pgup/pgdn here when the dialog declines them.
func (p *permissionModal) Scroll(delta int) {
	p.scroll = max(p.scroll+delta, 0)
}

func (p *permissionModal) answer(action string) overlay.Event {
	return overlay.Event{Kind: "permission-answer", Action: action, Value: p.request.CallID}
}

func b3PermissionAnswer(m *Model, event overlay.Event) tea.Cmd {
	state := b3StateFor(m)
	callID := event.Value
	index := -1
	for i, request := range state.approvals {
		if request.CallID == callID {
			index = i
			break
		}
	}
	if index < 0 {
		return nil
	}
	request := state.approvals[index]
	state.approvals = append(state.approvals[:index], state.approvals[index+1:]...)

	decision := agent.Deny
	status := "denied"
	switch event.Action {
	case "allow":
		decision, status = agent.AllowOnce, "allowed once"
	case "always":
		decision, status = agent.AllowAlways, "always allowed"
	}
	m.decidePermission(callID, decision)
	m.recordTimeline("permission", domainRoot, b3OneLine(request.Tool+" "+request.Label), status)

	if current, ok := m.modal().(*permissionModal); ok && current.request.CallID == callID {
		m.popModal()
	}
	m.syncPermissionModal()
	if len(state.approvals) == 0 && m.running {
		m.activity = "working"
	}
	return m.animate()
}

// decidePermission answers the agent. Tests inject a decider; the real path
// goes through the live root agent.
func (m *Model) decidePermission(callID string, decision agent.Decision) {
	state := b3StateFor(m)
	if state.permissionDecide != nil {
		state.permissionDecide(callID, decision)
		return
	}
	if m.session == nil || m.session.Agent == nil {
		return
	}
	m.session.Agent.Decide(callID, decision)
}

// SetPermissionDecider overrides where decisions are sent. It is a test and
// embedding seam; nil restores the live agent path.
func (m *Model) SetPermissionDecider(fn func(callID string, decision agent.Decision)) {
	b3StateFor(m).permissionDecide = fn
}

// PendingPermissions lists unresolved requests in arrival order.
func (m *Model) PendingPermissions() []agent.ApprovalRequest {
	state := b3StateFor(m)
	return append([]agent.ApprovalRequest(nil), state.approvals...)
}

// PendingPermissionCount reports how many tool calls wait for a decision.
func (m *Model) PendingPermissionCount() int { return len(b3StateFor(m).approvals) }

// PermissionNeeded reports whether a dialog or queued request needs the user.
func (m *Model) PermissionNeeded() bool { return len(b3StateFor(m).approvals) > 0 }

// syncPermissionModal keeps exactly one permission dialog, for the oldest
// queued request, on top of whatever else is open.
func (m *Model) syncPermissionModal() {
	state := b3StateFor(m)
	current, isPermission := m.modal().(*permissionModal)
	if len(state.approvals) == 0 {
		if isPermission {
			m.popModal()
		}
		return
	}
	oldest := state.approvals[0]
	if isPermission && current.request.CallID == oldest.CallID {
		current.request = oldest
		current.pending = len(state.approvals)
		return
	}
	if isPermission {
		m.popModal()
	}
	m.pushModal(newPermissionModal(oldest, len(state.approvals)))
}

func b3PermissionRequested(m *Model, request *agent.ApprovalRequest) tea.Cmd {
	if request == nil {
		return nil
	}
	state := b3StateFor(m)
	if (m.session == nil || m.session.Agent == nil) && state.permissionDecide == nil {
		return nil
	}
	state.approvals = append(state.approvals, *request)
	m.syncPermissionModal()

	label := b3OneLine(request.Tool)
	if request.Label != "" {
		label += " " + b3OneLine(request.Label)
	}
	if count := len(state.approvals); count > 1 {
		m.activity = fmt.Sprintf("permission needed: %s (+%d pending)", label, count-1)
	} else {
		m.activity = "permission needed: " + label
	}
	cmds := []tea.Cmd{
		m.NotificationCommand(notify.Input, "", "", label+" needs your approval"),
		m.animate(),
	}
	return tea.Batch(cmds...)
}

func b3PermissionResolved(m *Model, request *agent.ApprovalRequest, decision agent.Decision, cancelled bool) tea.Cmd {
	if request == nil {
		return nil
	}
	state := b3StateFor(m)
	removed := false
	for i, pending := range state.approvals {
		if pending.CallID != request.CallID {
			continue
		}
		state.approvals = append(state.approvals[:i], state.approvals[i+1:]...)
		removed = true
		break
	}
	if removed {
		status := decision.String()
		if cancelled {
			status = "cancelled"
		}
		m.recordTimeline("permission", domainRoot,
			b3OneLine(request.Tool+" "+request.Label), status)
	}
	if current, ok := m.modal().(*permissionModal); ok && current.request.CallID == request.CallID {
		m.popModal()
	}
	m.syncPermissionModal()
	if len(state.approvals) == 0 && m.running {
		m.activity = "working"
	}
	return m.animate()
}

// reconcilePermissions replaces the queue from the live agent after a redraw,
// attach or mode switch. The agent is the source of truth.
func (m *Model) reconcilePermissions() {
	if m.session == nil || m.session.Agent == nil {
		return
	}
	pending := m.session.Agent.PendingApprovals()
	state := b3StateFor(m)
	state.approvals = append([]agent.ApprovalRequest(nil), pending...)
	m.syncPermissionModal()
	if len(pending) == 0 && m.running {
		m.activity = "working"
	}
}

// PermissionHelp explains the approval behavior for mode.
func PermissionHelp(mode Mode) string {
	text := "no pending permission requests · "
	switch mode {
	case ModePlan:
		text += "plan mode blocks mutations and delegation; read-only tools still run"
	case ModeAuto:
		text += "auto mode runs mutating and delegating tools without asking"
	default:
		text += "normal mode asks before edits, writes, bash and delegation"
	}
	return text
}

// permissionsCommand reopens the pending dialog or explains the current
// approval behavior.
func (m *Model) permissionsCommand() tea.Cmd {
	m.reconcilePermissions()
	if m.PendingPermissionCount() > 0 {
		m.syncPermissionModal()
		return m.animate()
	}
	return m.notify(PermissionHelp(m.Mode()), toastInfo)
}

func (p *permissionModal) Render(env overlay.Env) []string {
	width := env.Width
	if width <= 0 || env.Height <= 0 {
		return nil
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	class := p.request.Class
	classStyle := t.Muted
	switch class {
	case agent.ToolClassMutating:
		classStyle = t.Warning
	case agent.ToolClassDelegation:
		classStyle = t.Agent
	case agent.ToolClassReadOnly:
		classStyle = t.Success
	case agent.ToolClassOther:
		// Other tools keep the neutral muted style.
	}
	label := b3OneLine(p.request.Label)
	if label == "" {
		label = "no label"
	}

	lines := make([]string, 0, env.Height)
	lines = append(lines, b3Fit(t.Accent.Bold(true).Render("▸ ")+t.Text.Bold(true).Render(p.request.Tool)+
		"  "+classStyle.Render(class.String()), width))
	lines = append(lines, b3Fit(t.Muted.Render(label), width))
	count := fmt.Sprintf("1 of %d request", p.pending)
	if p.pending > 1 {
		count = fmt.Sprintf("1 of %d requests", p.pending)
	}
	lines = append(lines, b3Fit(t.Faint.Render(count+" · approval required"), width))
	lines = append(lines, "")

	body := b3SafeText(strings.TrimSpace(p.request.Preview))
	if body == "" {
		body = b3SafeText(strings.TrimSpace(string(p.request.Arguments)))
	}
	if body == "" || body == "{}" {
		body = "(no arguments)"
	}
	if len(body) > 2000 {
		body = body[:2000] + "\n…"
	}
	wrapped := b3Wrap(body, width)
	reserved := len(lines) + 1
	available := max(env.Height-reserved, 1)
	if p.scroll > len(wrapped)-1 {
		p.scroll = max(len(wrapped)-1, 0)
	}
	end := min(p.scroll+available, len(wrapped))
	for _, line := range wrapped[p.scroll:end] {
		lines = append(lines, b3Fit(t.Text.Render(line), width))
	}
	if p.scroll+available < len(wrapped) {
		lines = append(lines, b3Fit(t.Faint.Render(fmt.Sprintf("… %d more lines (j/k scroll)", len(wrapped)-p.scroll-available)), width))
	}
	if len(lines) > env.Height {
		lines = lines[:env.Height]
	}
	return lines
}

func (p *permissionModal) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	var hints string
	switch {
	case env.Width >= 52:
		hints = "y allow once · a always allow · n/esc deny"
	case env.Width >= 30:
		hints = "y allow · a always · n deny"
	case env.Width >= 12:
		hints = "y · a · n"
	default:
		hints = "y/a/n"
	}
	return b3Fit(t.Faint.Render(hints), env.Width)
}

func (p *permissionModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}
