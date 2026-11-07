package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
	"github.com/fredrir/dot-agents/internal/tui/welcome"
)

const contextAlarm = 0.8

func (m *Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.WindowTitle = "dot-agents"
	view.Cursor = m.cursor
	return view
}

// spinnerFrame is 0 under reduced motion so nothing animates continuously.
func (m *Model) spinnerFrame() int {
	if m.display.ReducedMotion {
		return 0
	}
	return m.tick
}

func (m *Model) now() time.Time { return time.Now() }

// renderContext is the transcript context shared by every feed on screen.
func (m *Model) renderContext(width int) transcript.Context {
	return transcript.Context{
		Width: width, Theme: m.theme, Markdown: m.md, Thinking: m.showThinking, Tools: m.showTools,
		Frame: m.spinnerFrame(), Now: m.now(), Compact: m.display.Compact, Highlight: m.highlight,
	}
}

func (m *Model) render() string {
	m.cursor = nil
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	m.input.SetWidth(readingWidth(m.display.Width, m.width))
	area := m.layout()
	m.screen = area
	m.transcriptArea = area.Body

	layers := make([]ui.Layer, 0, 9)
	if !area.Body.Empty() {
		layers = append(layers, ui.Layer{Area: area.Body, View: ui.DrawFunc(m.drawBody)})
	}
	if !area.Failures.Empty() {
		layers = append(layers, ui.Layer{Area: area.Failures, View: ui.DrawFunc(m.drawFailures)})
	}
	if !area.Activity.Empty() {
		layers = append(layers, ui.Layer{Area: area.Activity, View: ui.Text(m.activityLine(area.Activity.Dx()))})
	}
	if !area.RuleTop.Empty() {
		layers = append(layers, ui.Layer{Area: area.RuleTop, View: ui.Text(m.topRule(area.RuleTop.Dx()))})
	}
	if !area.Composer.Empty() {
		layers = append(layers, ui.Layer{Area: area.Composer, View: ui.Text(m.input.View())})
	}
	if !area.RuleBottom.Empty() {
		layers = append(layers, ui.Layer{Area: area.RuleBottom, View: ui.Text(m.bottomRule(area.RuleBottom.Dx()))})
	}
	if !area.Footer.Empty() {
		layers = append(layers, ui.Layer{Area: area.Footer, View: ui.Text(m.footer(area.Footer.Dx()))})
	}
	if modal := m.modal(); modal != nil {
		layer, cursor := m.drawModal(area, modal)
		layers = append(layers, layer)
		m.cursor = cursor
	} else if cursor := m.input.Cursor(); cursor != nil && !area.Composer.Empty() {
		cursor.X += area.Composer.Min.X
		cursor.Y += area.Composer.Min.Y
		m.cursor = cursor
	}
	return m.frame.Render(m.width, m.height, layers...)
}

func (m *Model) drawBody(scr ui.Screen, area ui.Rect) {
	if m.child == nil && m.feed.Empty() {
		m.drawWelcome(scr, area)
		return
	}
	m.viewport().Draw(scr, area, m.blocks(), m.renderContext(area.Dx()))
}

// drawWelcome fills an empty root feed with the welcome screen: opening, no
// model configured, or a fresh conversation.
func (m *Model) drawWelcome(scr ui.Screen, area ui.Rect) {
	m.input.SetWidth(area.Dx())
	lines := welcome.Render(m.theme, m.welcomeStatus(), area.Dx(), area.Dy(), m.welcomeControls(area.Dx()))
	ui.Lines(lines).Draw(scr, area)
}

// activityLine shows what is happening now. The footer stays stable.
func (m *Model) activityLine(width int) string {
	t := m.theme
	if hint := m.completionHint(width); hint != "" {
		return hint
	}
	frame := m.spinnerFrame()
	left := ""
	switch view, ok := m.childAgent(); {
	case m.running && m.session != nil && m.child == nil:
		left = t.Accent.Render(transcript.Spinner(frame)) + " " + t.Muted.Render(firstNonEmpty(m.activity, "working"))
		if !m.since.IsZero() {
			left += t.Faint.Render("  " + elapsed(time.Since(m.since)))
		}
	case ok && view.Working():
		left = t.Agent.Render(transcript.Spinner(frame)) + " " + t.Agent.Render(view.Name) +
			" " + t.Muted.Render(firstNonEmpty(view.CurrentTool, view.Status))
	case m.opening:
		left = t.Accent.Render(transcript.Spinner(frame)) + " " + t.Faint.Render("opening session")
	case m.toastActive():
		style := t.Muted
		switch m.toast.level {
		case toastWarn:
			style = t.Warning
		case toastError:
			style = t.Error
		case toastInfo:
		}
		left = style.Render(oneLine(m.toast.text))
	case len(m.queued) > 0:
		left = t.Muted.Render(plural(len(m.queued), "message") + " queued")
		if key := m.keys.Hint(keymap.QueueEdit); key != "" {
			left += t.Faint.Render("  " + key + " edit")
		}
	}
	var right []string
	if m.viewport().More() {
		right = append(right, t.Faint.Render("↓ more"))
	}
	if len(m.queued) > 0 && !strings.Contains(left, "queued") {
		right = append(right, t.Muted.Render(plural(len(m.queued), "message")+" queued"))
	}
	return fitParts(left, right, "   ", width)
}

func (m *Model) toastActive() bool {
	return m.toast.text != "" && time.Now().Before(m.toast.until)
}

// topRule labels the composer with its recipient, status and queue depth.
func (m *Model) topRule(width int) string {
	t := m.theme
	left := t.Accent.Render("→ ") + t.Text.Render(m.Recipient())
	if status := m.recipientStatus(); status != "" {
		left += t.Faint.Render("  " + status)
	}
	right := t.Muted.Render(string(m.Mode()))
	if len(m.queued) > 0 {
		right += t.Faint.Render(" · " + plural(len(m.queued), "message") + " queued")
	}
	if hint := m.completionFallback(width); hint != "" {
		right = hint
	}
	return m.ruleLine(width, left, right)
}

// bottomRule shows contextual shortcuts and the visible execution mode.
func (m *Model) bottomRule(width int) string {
	t := m.theme
	mode := t.Muted.Render(string(m.Mode()))
	switch m.Mode() {
	case ModePlan:
		mode = t.Warning.Render(string(m.Mode()))
	case ModeAuto:
		mode = t.Accent.Render(string(m.Mode()))
	case ModeNormal:
	}
	hints := m.hintParts()
	left := ""
	for len(hints) > 0 {
		left = t.Faint.Render(strings.Join(hints, " · "))
		if lipgloss.Width(left)+lipgloss.Width(mode)+8 <= width {
			break
		}
		hints = hints[:len(hints)-1]
	}
	if len(hints) == 0 {
		if first := m.hintParts(); len(first) > 0 {
			room := max(width-lipgloss.Width(mode)-8, 4)
			return m.ruleLine(width, t.Faint.Render(xansi.Truncate(first[0], room, "…")), mode)
		}
		return m.ruleLine(width, "", mode)
	}
	return m.ruleLine(width, left, mode)
}

func (m *Model) hintParts() []string {
	key := func(action keymap.Action, label string) string {
		hint := m.keys.Hint(action)
		if hint == "" {
			return ""
		}
		return hint + " " + label
	}
	var hints []string
	if m.child != nil {
		hints = append(hints, key(keymap.Cancel, "back to lead"))
	}
	if m.running {
		hints = append(hints, key(keymap.Clear, "interrupt"))
	}
	if len(m.queued) > 0 {
		hints = append(hints, key(keymap.QueueEdit, "edit queued"))
	}
	if strings.TrimSpace(m.input.Value()) == "" {
		hints = append(hints,
			key(keymap.Commands, "commands"),
			key(keymap.Help, "help"),
			key(keymap.Agents, "agents"),
			key(keymap.Search, "search"),
		)
	} else {
		hints = append(hints,
			key(keymap.Send, "send"),
			key(keymap.Newline, "newline"),
			key(keymap.Cancel, "cancel"),
		)
	}
	compact := hints[:0]
	for _, hint := range hints {
		if hint != "" {
			compact = append(compact, hint)
		}
	}
	return compact
}

// ruleLine draws a horizontal rule with embedded left and right labels,
// exactly width cells wide when there is room.
func (m *Model) ruleLine(width int, left, right string) string {
	if width <= 0 {
		return ""
	}
	rule := m.theme.Rule
	leftWidth, rightWidth := lipgloss.Width(left), lipgloss.Width(right)
	if right == "" {
		fill := width - leftWidth - 3
		if fill < 0 {
			return rule.Render(strings.Repeat("─", width))
		}
		return rule.Render("─ ") + left + rule.Render(" "+strings.Repeat("─", fill))
	}
	fill := width - leftWidth - rightWidth - 6
	if fill < 0 {
		return rule.Render(strings.Repeat("─", width))
	}
	return rule.Render("─ ") + left + rule.Render(" "+strings.Repeat("─", fill)+" ") + right + rule.Render(" ─")
}

// footer always shows the model and thinking level on the left and agent,
// queue, context and notification status on the right.
func (m *Model) footer(width int) string {
	left := m.footerLeft()
	parts := m.footerParts()
	for len(parts) > 0 {
		right := strings.Join(parts, "   ")
		if lipgloss.Width(left)+lipgloss.Width(right)+1 <= width {
			return spread(left, right, width)
		}
		parts = parts[:len(parts)-1]
	}
	return xansi.Truncate(left, width, "…")
}

func (m *Model) footerLeft() string {
	t := m.theme
	name, thinking := m.modelLabel()
	if name == "" {
		name = "no model"
	}
	left := t.Text.Render(name)
	if thinking != "" {
		left += t.Muted.Render("  " + thinking)
	}
	for _, hook := range featureStatus() {
		if extra, _ := hook(m); extra != "" {
			left += "  " + extra
		}
	}
	return left
}

// modelLabel is the model name and thinking level from the live session or the
// configured defaults.
func (m *Model) modelLabel() (string, string) {
	if m.session != nil {
		status := m.session.Agent.Status()
		name := status.Model.Name
		if name == "" {
			name = status.Model.Ref
		}
		return name, status.Thinking
	}
	ref := m.defaultRef()
	thinking := firstNonEmpty(m.deps.Thinking, m.fileThinking())
	if ref == "" {
		return "", thinking
	}
	return m.modelName(ref), thinking
}

func (m *Model) footerParts() []string {
	t := m.theme
	var parts []string
	if children := m.agents.children(); len(children) > 0 {
		label := plural(len(children), "agent")
		if working := m.agents.working(); working > 0 {
			parts = append(parts, t.Agent.Render(transcript.Spinner(m.spinnerFrame()))+" "+t.Muted.Render(label))
		} else {
			parts = append(parts, t.Faint.Render(label))
		}
	}
	if len(m.queued) > 0 {
		parts = append(parts, t.Muted.Render(plural(len(m.queued), "message")+" queued"))
	}
	if used := m.contextUsed(); used > 0 {
		text, style := compact(used), t.Faint
		if window := m.contextWindow(); window > 0 {
			text += " / " + compact(window)
			if float64(used) > contextAlarm*float64(window) {
				style = t.Warning
			}
		}
		parts = append(parts, style.Render(text))
	}
	if m.display.Notifications {
		parts = append(parts, t.Faint.Render("notify on"))
	} else {
		parts = append(parts, t.Faint.Render("notify off"))
	}
	for _, hook := range featureStatus() {
		if _, extra := hook(m); extra != "" {
			parts = append(parts, extra)
		}
	}
	return parts
}

func (m *Model) contextUsed() int64 {
	if m.session != nil {
		return m.session.Agent.Status().Usage.Context()
	}
	return m.deps.Usage.Context()
}

func (m *Model) contextWindow() int64 {
	ref := ""
	if m.session != nil {
		if window := m.session.Agent.Status().Model.ContextWindow; window > 0 {
			return window
		}
		ref = m.session.Agent.Status().Model.Ref
	}
	if ref == "" {
		ref = m.defaultRef()
	}
	if ref == "" || m.deps.Catalog == nil {
		return 0
	}
	if _, model, err := m.deps.Catalog.File().Lookup(ref); err == nil {
		return model.ContextWindow
	}
	return 0
}

// welcomeStatus describes the empty screen from catalog, session and roster.
func (m *Model) welcomeStatus() welcome.Status {
	status := welcome.Status{
		Cwd: m.cwd(), ConfigPath: m.configPath(), Agent: domainRoot,
		Version: m.version(), Session: m.teamID, Working: m.opening,
	}
	file := m.file()
	status.Providers = len(file.Providers)
	status.Models = len(file.Refs())

	ref := ""
	if m.session != nil {
		live := m.session.Agent.Status()
		ref = live.Model.Ref
		status.Thinking = live.Thinking
		status.Model = live.Model.Name
		status.Session = m.session.Team
		status.Warnings = append(status.Warnings, m.session.Warnings...)
	}
	if ref == "" {
		ref = m.defaultRef()
	}
	if ref != "" {
		status.Configured = true
		status.Provider = providerOf(ref)
		if status.Model == "" {
			status.Model = m.modelName(ref)
		}
	}
	if len(file.Refs()) > 0 {
		status.Configured = true
	}
	if status.Thinking == "" {
		status.Thinking = firstNonEmpty(m.deps.Thinking, file.Thinking)
	}
	switch {
	case m.deps.ConfigErr != nil:
		status.Problem = m.deps.ConfigErr.Error()
	case !status.Configured:
		status.Problem = "no provider or model is configured"
	}
	status.Working = m.opening && status.Configured
	return status
}

// welcomeControls are the discoverable shortcuts, using the live keymap and
// dropping entries that do not fit the reading column.
func (m *Model) welcomeControls(width int) []welcome.Control {
	all := []welcome.Control{
		{Keys: m.keys.Hint(keymap.Send), Label: "send"},
		{Keys: m.keys.Hint(keymap.Commands), Label: "commands"},
		{Keys: m.keys.Hint(keymap.Help), Label: "help"},
		{Keys: m.keys.Hint(keymap.Search), Label: "search"},
		{Keys: m.keys.Hint(keymap.Agents), Label: "agents"},
		{Keys: m.keys.Hint(keymap.Preferences), Label: "preferences"},
	}
	thresholds := []int{0, 0, 28, 40, 52, 64}
	controls := make([]welcome.Control, 0, len(all))
	for i, control := range all {
		if control.Keys == "" || width < thresholds[i] {
			continue
		}
		controls = append(controls, control)
	}
	return controls
}

// fitParts joins right side parts while they fit, then spreads.
func fitParts(left string, right []string, separator string, width int) string {
	for len(right) > 0 {
		joined := strings.Join(right, separator)
		if lipgloss.Width(left)+lipgloss.Width(joined)+1 <= width {
			return spread(left, joined, width)
		}
		right = right[:len(right)-1]
	}
	return xansi.Truncate(left, width, "…")
}

// fitSpread is fitParts for a single right side label.
func fitSpread(left, right string, width int) string {
	if right == "" {
		return xansi.Truncate(left, max(width, 0), "…")
	}
	return fitParts(left, []string{right}, "   ", width)
}

func spread(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if right == "" || gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return compact(int64(n)) + " " + noun + "s"
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func elapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Truncate(time.Second).String()
}
