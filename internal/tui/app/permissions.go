package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/tui/notify"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

type permissionChoice int

const (
	permissionAllowOnce permissionChoice = iota
	permissionAlways
	permissionDeny
)

func (c permissionChoice) label() string {
	switch c {
	case permissionAllowOnce:
		return "allow once"
	case permissionAlways:
		return "always allow"
	default:
		return "deny"
	}
}

func (c permissionChoice) action() string {
	switch c {
	case permissionAllowOnce:
		return "allow"
	case permissionAlways:
		return "always"
	default:
		return "deny"
	}
}

type permissionModal struct {
	request    agent.ApprovalRequest
	pending    int
	scroll     int
	choice     permissionChoice
	accessible bool
}

var _ overlay.Modal = (*permissionModal)(nil)

func newPermissionModal(request agent.ApprovalRequest, pending int, accessible bool) *permissionModal {
	return &permissionModal{request: request, pending: max(pending, 1), choice: permissionDeny, accessible: accessible}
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
		case "y", "Y":
			return p.answer("allow"), nil, true
		case "a", "A":
			return p.answer("always"), nil, true
		case "n", "N", "d", "esc":
			return p.answer("deny"), nil, true
		case "D":
			return p.answer("deny-note"), nil, true
		case "1", "2", "3":
			if p.accessible {
				switch msg.String() {
				case "1":
					p.choice = permissionAllowOnce
				case "2":
					p.choice = permissionAlways
				default:
					p.choice = permissionDeny
				}
				return overlay.Event{}, nil, true
			}
		case "tab", "right":
			p.choice = (p.choice + 1) % 3
			return overlay.Event{}, nil, true
		case "shift+tab", "left":
			p.choice = (p.choice + 2) % 3
			return overlay.Event{}, nil, true
		case "enter":
			return p.answer(p.choice.action()), nil, true
		case "ctrl+m", "alt+m":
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
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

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
	case "deny-note":
		status = "denied with note"
		m.restoreComposer(permissionDenialNote(request))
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

func permissionDenialNote(request agent.ApprovalRequest) string {
	tool := b3OneLine(request.Tool)
	if label := b3OneLine(request.Label); label != "" {
		tool += " " + label
	}
	return "I denied " + tool + ". Please propose a safer alternative or explain what you need."
}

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

func (m *Model) SetPermissionDecider(fn func(callID string, decision agent.Decision)) {
	b3StateFor(m).permissionDecide = fn
}

func (m *Model) PendingPermissions() []agent.ApprovalRequest {
	state := b3StateFor(m)
	return append([]agent.ApprovalRequest(nil), state.approvals...)
}

func (m *Model) PendingPermissionCount() int { return len(b3StateFor(m).approvals) }

func (m *Model) PermissionNeeded() bool { return len(b3StateFor(m).approvals) > 0 }

func (m *Model) permissionCanTakeFocus() bool {
	return strings.TrimSpace(m.Composer()) == "" && m.modal() == nil
}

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
		current.accessible = m.display.ScreenReader
		return
	}
	if isPermission {
		m.popModal()
	}
	if !m.permissionCanTakeFocus() {
		return
	}
	m.pushModal(newPermissionModal(oldest, len(state.approvals), m.display.ScreenReader))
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
		m.activity = fmt.Sprintf("permission needed (+%d pending)", count-1)
	} else {
		m.activity = "permission needed: " + label
	}
	if m.modal() == nil {
		m.activity += ", /permissions"
	}
	cmds := []tea.Cmd{
		m.NotificationCommand(notify.Input, "", "", label+" needs your approval"),
		m.animate(),
	}
	return tea.Batch(cmds...)
}

func b3PermissionResolved(m *Model, request *agent.ApprovalRequest, decision agent.Decision, cancelled, timedOut bool) tea.Cmd {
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
		switch {
		case timedOut:
			status = "timed out"
		case cancelled:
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
	cmds := []tea.Cmd{m.animate()}
	if timedOut {
		cmds = append(cmds, m.notify("approval timed out: "+b3OneLine(request.Tool+" "+request.Label), toastWarn))
	}
	return tea.Batch(cmds...)
}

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

func PermissionHelp(mode Mode) string {
	text := "no pending permission requests, "
	switch mode {
	case ModePlan:
		text += "plan mode hard-blocks mutations and delegation; read-only tools still run"
	case ModeAuto:
		text += "auto mode trusts every tool and never asks"
	case ModeNormal:
		text += "normal (manual) mode asks before edits, writes, bash, delegation and unknown tools"
	default:
		text += "smart is the default: auto inside the workspace, asks at the boundary or for unknown tools"
	}
	return text
}

func (m *Model) permissionsCommand() tea.Cmd {
	m.reconcilePermissions()
	if m.PendingPermissionCount() > 0 {
		m.syncPermissionModal()
		return m.animate()
	}
	var grants []agent.Grant
	var revoke func(agent.Grant) bool
	var clear func()
	if m.session != nil && m.session.Agent != nil {
		a := m.session.Agent
		grants = a.Grants()
		revoke = a.RevokeGrant
		clear = a.ClearGrants
	}
	return m.pushModal(newPermissionGrantsModal(m.Mode(), grants, revoke, clear))
}

type permissionGrantsModal struct {
	mode     Mode
	grants   []agent.Grant
	selected int
	offset   int
	status   string
	revoke   func(agent.Grant) bool
	clear    func()
}

var _ overlay.Modal = (*permissionGrantsModal)(nil)

func newPermissionGrantsModal(mode Mode, grants []agent.Grant, revoke func(agent.Grant) bool, clear func()) *permissionGrantsModal {
	return &permissionGrantsModal{
		mode: mode, grants: append([]agent.Grant(nil), grants...), revoke: revoke, clear: clear,
	}
}

func (g *permissionGrantsModal) Kind() overlay.Kind { return overlay.Center }
func (g *permissionGrantsModal) Title() string      { return "Permissions" }

func (g *permissionGrantsModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q":
			return overlay.Close(), nil, true
		case "up", "k", "shift+tab":
			g.selected = clamp(g.selected-1, 0, max(len(g.grants)-1, 0))
			return overlay.Event{}, nil, true
		case "down", "j", "tab":
			g.selected = clamp(g.selected+1, 0, max(len(g.grants)-1, 0))
			return overlay.Event{}, nil, true
		case "home", "g":
			g.selected = 0
			return overlay.Event{}, nil, true
		case "end", "G":
			g.selected = max(len(g.grants)-1, 0)
			return overlay.Event{}, nil, true
		case "x":
			g.revokeSelected()
			return overlay.Event{}, nil, true
		case "X":
			g.clearAll()
			return overlay.Event{}, nil, true
		case "pgup":
			g.selected = clamp(g.selected-8, 0, max(len(g.grants)-1, 0))
			return overlay.Event{}, nil, true
		case "pgdown":
			g.selected = clamp(g.selected+8, 0, max(len(g.grants)-1, 0))
			return overlay.Event{}, nil, true
		}
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			g.selected = clamp(g.selected-1, 0, max(len(g.grants)-1, 0))
		case tea.MouseWheelDown:
			g.selected = clamp(g.selected+1, 0, max(len(g.grants)-1, 0))
		default:
		}
		return overlay.Event{}, nil, true
	case tea.PasteMsg, tea.MouseClickMsg:
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

func (g *permissionGrantsModal) revokeSelected() {
	if len(g.grants) == 0 || g.revoke == nil {
		g.status = "no grant to revoke"
		return
	}
	grant := g.grants[clamp(g.selected, 0, len(g.grants)-1)]
	if !g.revoke(grant) {
		g.status = "grant was already gone"
		return
	}
	for i, existing := range g.grants {
		if existing.Tool == grant.Tool && existing.Pattern == grant.Pattern {
			g.grants = append(g.grants[:i], g.grants[i+1:]...)
			break
		}
	}
	g.selected = clamp(g.selected, 0, max(len(g.grants)-1, 0))
	g.status = "revoked " + grantScope(grant)
}

func (g *permissionGrantsModal) clearAll() {
	if len(g.grants) == 0 {
		g.status = "no standing grants"
		return
	}
	if g.clear != nil {
		g.clear()
	}
	g.grants = nil
	g.selected = 0
	g.status = "cleared all standing grants"
}

func (g *permissionGrantsModal) Render(env overlay.Env) []string {
	width := env.Width
	if width <= 0 || env.Height <= 0 {
		return nil
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	lines := make([]string, 0, env.Height)
	for _, line := range b3Wrap(PermissionHelp(g.mode), width) {
		lines = append(lines, b3Fit(t.Muted.Render(line), width))
	}
	lines = append(lines, "")

	if len(g.grants) == 0 {
		lines = append(lines, b3Fit(t.Text.Render("No standing grants for this session."), width))
		lines = append(lines, b3Fit(t.Faint.Render("Approve with a (always allow) to create one; grants are in-memory only."), width))
	} else {
		lines = append(lines, b3Fit(t.Text.Bold(true).Render(fmt.Sprintf("Standing grants (%d)", len(g.grants))), width))
		available := max(env.Height-len(lines), 1)
		g.ensureVisible(available)
		for i := g.offset; i < len(g.grants) && i < g.offset+available; i++ {
			grant := g.grants[i]
			marker := "  "
			if i == g.selected {
				marker = "› "
			}
			text := fmt.Sprintf("%s%-9s %s", marker, b3OneLine(grant.Tool), b3OneLine(grantScope(grant)))
			if i == g.selected {
				lines = append(lines, b3Fit(t.Selected.Render(text), width))
			} else {
				lines = append(lines, b3Fit(t.Text.Render(text), width))
			}
		}
		if hidden := len(g.grants) - g.offset - available; hidden > 0 {
			lines = append(lines, b3Fit(t.Faint.Render(fmt.Sprintf("… %d more grants (j/k)", hidden)), width))
		}
	}
	if g.status != "" {
		lines = append(lines, "")
		lines = append(lines, b3Fit(t.Success.Render(g.status), width))
	}
	if len(lines) > env.Height {
		lines = lines[:env.Height]
	}
	return lines
}

func (g *permissionGrantsModal) ensureVisible(height int) {
	g.offset = clamp(g.offset, 0, max(len(g.grants)-height, 0))
	if g.selected < g.offset {
		g.offset = g.selected
	}
	if g.selected >= g.offset+height {
		g.offset = g.selected - height + 1
	}
	g.offset = clamp(g.offset, 0, max(len(g.grants)-height, 0))
}

func (g *permissionGrantsModal) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	hint := "esc close"
	if len(g.grants) > 0 {
		hint = "j/k select, x revoke, X clear, esc close"
	}
	return b3Fit(t.Faint.Render(hint), env.Width)
}

func (g *permissionGrantsModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func grantScope(grant agent.Grant) string {
	if grant.Pattern != "" {
		return grant.Pattern
	}
	return "(tool-wide)"
}

func grantScopeLine(request agent.ApprovalRequest) string {
	tool := b3OneLine(request.Tool)
	if pattern := b3OneLine(request.Pattern); pattern != "" {
		return "always allow " + tool + " " + pattern
	}
	switch tool {
	case "bash", "edit", "write":
		return "a: allows this call only (no scoped pattern could be derived)"
	default:
		return "always allow " + tool + " (tool-wide)"
	}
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
	p.accessible = env.Accessible
	if env.Height == 1 {
		return []string{b3Fit(t.Warning.Render(p.StatusLine(width)), width)}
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
	}
	label := b3OneLine(p.request.Label)
	if label == "" {
		label = "no label"
	}

	count := fmt.Sprintf("1 of %d request", p.pending)
	if p.pending > 1 {
		count = fmt.Sprintf("1 of %d requests", p.pending)
	}
	summary := b3OneLine(p.request.Tool) + " " + label + "  " + count

	lines := make([]string, 0, env.Height)
	if env.Height >= 3 {
		lines = append(lines, b3Fit(t.Accent.Bold(true).Render("▸ ")+t.Text.Bold(true).Render(b3OneLine(p.request.Tool))+
			"  "+classStyle.Render(class.String()), width))
	}
	lines = append(lines, b3Fit(t.Muted.Render(summary), width))
	lines = append(lines, b3Fit(p.choiceLine(t, width), width))

	if len(lines) < env.Height {
		reason := b3OneLine(p.request.Risk.Reason)
		if reason == "" {
			reason = b3OneLine(p.request.Reason)
		}
		if reason == "" {
			reason = "the policy requires approval for this call"
		}
		for _, line := range b3Wrap("why: "+reason, width) {
			if len(lines) >= env.Height {
				break
			}
			lines = append(lines, b3Fit(t.Muted.Render(line), width))
		}
	}
	if len(lines) < env.Height {
		reversible := "not reversible"
		if p.request.Reversible || p.request.Risk.Reversible {
			reversible = "reversible"
		}
		boundary := "inside workspace"
		if p.request.Risk.Boundary {
			boundary = "crosses workspace boundary"
		}
		lines = append(lines, b3Fit(t.Faint.Render(reversible+", "+boundary), width))
	}
	if len(lines) < env.Height {
		for _, line := range b3Wrap(grantScopeLine(p.request), width) {
			if len(lines) >= env.Height {
				break
			}
			lines = append(lines, b3Fit(t.Faint.Render(line), width))
		}
	}
	if len(lines) < env.Height {
		lines = append(lines, "")
	}

	body := b3SafeText(strings.TrimSpace(p.request.Preview))
	if body == "" {
		body = b3SafeText(strings.TrimSpace(string(p.request.Arguments)))
	}
	if body == "" || body == "{}" {
		body = "(no arguments)"
	}
	wrapped := b3Wrap(body, width)
	available := env.Height - len(lines)
	if available > 0 {
		if p.scroll > len(wrapped)-1 {
			p.scroll = max(len(wrapped)-1, 0)
		}
		end := min(p.scroll+available, len(wrapped))
		for _, line := range wrapped[p.scroll:end] {
			lines = append(lines, b3Fit(t.Text.Render(line), width))
		}
		if p.scroll+available < len(wrapped) && len(lines) < env.Height {
			lines = append(lines, b3Fit(t.Faint.Render(fmt.Sprintf("… %d more lines (j/k scroll)", len(wrapped)-p.scroll-available)), width))
		}
	}
	if len(lines) > env.Height {
		lines = lines[:env.Height]
	}
	return lines
}

func (p *permissionModal) StatusLine(width int) string {
	tool := b3OneLine(p.request.Tool)
	label := b3OneLine(p.request.Label)
	if label == "" {
		label = "a tool call"
	}
	if p.accessible {
		full := fmt.Sprintf("permission pending: %s %s, 1 allow, 2 always, 3 deny", tool, label)
		medium := fmt.Sprintf("pending: %s %s  1/2/3", tool, label)
		short := fmt.Sprintf("perm: %s %s 1/2/3", tool, label)
		switch {
		case width >= len(full):
			return full
		case width >= len(medium):
			return medium
		case width >= len(short):
			return short
		case width >= len("1/2/3"):
			return "1/2/3"
		default:
			return "1/2"
		}
	}
	full := fmt.Sprintf("permission pending: %s %s, y allow, n deny", tool, label)
	medium := fmt.Sprintf("pending: %s %s  y/n", tool, label)
	short := fmt.Sprintf("perm: %s %s y/n", tool, label)
	switch {
	case width >= len(full):
		return full
	case width >= len(medium):
		return medium
	case width >= len(short):
		return short
	case width >= len("perm y/n"):
		return "perm y/n"
	default:
		return "perm"
	}
}

func (m *Model) permissionFooterStatus(width int) (string, bool) {
	permission, ok := m.modal().(*permissionModal)
	if !ok || width <= 0 {
		return "", false
	}
	area := m.layout()
	contentRows := 0
	switch permission.Kind() {
	case overlay.Center:
		contentRows = max(min(max(area.Body.Dy()-2, 1)+2, max(area.Body.Dy(), 1))-2, 0)
	case overlay.Bottom:
		anchor := area.Column.Max.Y
		if !area.Composer.Empty() {
			anchor = area.Composer.Min.Y
		}
		available := min(max(anchor-area.Column.Min.Y, 1), modalBottomMax)
		contentRows = max(min(max(available-2, 1)+2, max(anchor-area.Column.Min.Y, 1))-2, 0)
	case overlay.Full:
		contentRows = max(area.Body.Dy()-2, 0)
	}
	if contentRows >= 2 {
		return "", false
	}
	t := m.theme
	if t == nil {
		t = theme.New(true)
	}
	return b3Fit(t.Warning.Render(permission.StatusLine(width)), width), true
}

func (p *permissionModal) choiceLine(t *theme.Theme, width int) string {
	choices := []permissionChoice{permissionAllowOnce, permissionAlways, permissionDeny}
	if p.accessible {
		if width >= 40 {
			parts := make([]string, 0, len(choices))
			for i, choice := range choices {
				label := fmt.Sprintf("%d %s", i+1, choice.label())
				if choice == p.choice {
					parts = append(parts, t.Accent.Bold(true).Render("▸ "+label))
					continue
				}
				parts = append(parts, t.Muted.Render(label))
			}
			return strings.Join(parts, ", ")
		}
		if width >= 26 {
			return t.Muted.Render("1 allow, 2 always, 3 deny")
		}
		return t.Muted.Render("1 allow 2 all 3 no")
	}
	if width >= 44 {
		parts := make([]string, 0, len(choices))
		for _, choice := range choices {
			if choice == p.choice {
				parts = append(parts, t.Accent.Bold(true).Render("▸ "+choice.label()))
				continue
			}
			parts = append(parts, t.Muted.Render(choice.label()))
		}
		return strings.Join(parts, ", ") + "  (tab select, enter confirm)"
	}
	if width >= 32 {
		parts := make([]string, 0, len(choices))
		for _, choice := range choices {
			if choice == p.choice {
				parts = append(parts, t.Accent.Bold(true).Render("▸ "+choice.label()))
				continue
			}
			parts = append(parts, t.Muted.Render(choice.label()))
		}
		return strings.Join(parts, ", ")
	}
	if width >= 20 {
		return t.Muted.Render("y allow a all n deny")
	}
	return t.Muted.Render("y allow n deny")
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
	case env.Width >= 70:
		hints = "y allow once, a always, n/esc deny, D deny+note, tab/←→ select, enter confirm"
	case env.Width >= 52:
		hints = "y allow once, a always, n/esc deny, tab select, enter confirm"
	case env.Width >= 30:
		hints = "y allow, a always, n deny, tab, enter"
	case env.Width >= 12:
		hints = "y, a, n, enter"
	default:
		hints = "y/a/n"
	}
	return b3Fit(t.Faint.Render(hints), env.Width)
}

func (p *permissionModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}
