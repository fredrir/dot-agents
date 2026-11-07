package app

import (
	"fmt"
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
	view.AltScreen = m.display.AltScreen && !m.display.ScreenReader
	view.MouseMode = tea.MouseModeCellMotion
	if m.display.ScreenReader || !m.display.Mouse {
		view.MouseMode = tea.MouseModeNone
	}
	// Focus reporting lets the notification transport suppress completion
	// alerts while the user is already looking at the window.
	view.ReportFocus = true
	view.WindowTitle = "dot-agents"
	view.Cursor = m.cursor
	return view
}

// spinnerGlyph is the static activity marker in screen-reader mode. Braille
// spinner frames are visual noise there, so the character never changes.
func (m *Model) spinnerGlyph() string {
	if m.display.ScreenReader {
		return "…"
	}
	return transcript.Spinner(m.spinnerFrame())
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
		Accessible: m.display.ScreenReader,
	}
}

func (m *Model) render() string {
	m.cursor = nil
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	m.input.SetWidth(readingWidth(m.display.Width, m.width))
	// A short terminal can give the composer fewer rows than its natural
	// textarea height. Clamp the textarea first; it repositions its viewport so
	// the caret stays on a visible row, then layout is recomputed from the
	// clamped height.
	for range 2 {
		rows := m.layout().Composer.Dy()
		if rows <= 0 || rows >= m.input.Height() {
			break
		}
		m.input.SetHeight(rows)
	}
	area := m.layout()
	m.screen = area
	m.transcriptArea = area.Body

	layers := make([]ui.Layer, 0, 9)
	if !area.Body.Empty() {
		layers = append(layers, ui.Layer{Area: area.Body, View: ui.DrawFunc(m.drawBody)})
	}
	if !area.Failures.Empty() {
		layers = append(layers, ui.Layer{Area: area.Failures, View: ui.DrawFunc(m.drawFailureBanner)})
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
	} else if cursor := m.input.Cursor(); cursor != nil && !area.Composer.Empty() && m.input.Height() <= area.Composer.Dy() {
		// Clamp to the composer even if a header row or a reflow made the
		// textarea report an offset outside the box. A composer with no
		// textarea row draws no cursor at all.
		cursor.X = clamp(cursor.X, 0, max(area.Composer.Dx()-1, 0))
		cursor.Y = clamp(cursor.Y, 0, max(area.Composer.Dy()-1, 0))
		cursor.X += area.Composer.Min.X
		cursor.Y += area.Composer.Min.Y
		m.cursor = cursor
	}
	return m.frame.Render(m.width, m.height, layers...)
}

func (m *Model) drawBody(scr ui.Screen, area ui.Rect) {
	if m.welcomeVisible() {
		m.drawWelcome(scr, area)
		return
	}
	m.viewport().Draw(scr, area, m.blocks(), m.renderContext(area.Dx()))
}

// welcomeVisible reports whether the empty root feed owns the body. The
// welcome screen and the activity row share this so the opening state is named
// once.
func (m *Model) welcomeVisible() bool { return m.child == nil && m.feed.Empty() }

// drawFailureBanner draws the persistent issues and always gives the newest
// row a +N marker when older issues do not fit. It mirrors drawFailures (which
// owns the click bookkeeping) but keeps the hidden count visible at short
// heights, where a silently truncated banner would hide a failure.
func (m *Model) drawFailureBanner(scr ui.Screen, area ui.Rect) {
	m.failuresArea = area
	m.failureRows = m.failureRows[:0]
	visible := m.visibleIssues(area.Dy())
	hidden := max(len(m.issues)-len(visible), 0)
	for i, existing := range visible {
		more := 0
		if i == len(visible)-1 {
			more = hidden
		}
		ui.Line(scr, ui.Area(area.Min.X, area.Min.Y+i, area.Dx(), 1), m.issueBannerLine(existing, area.Dx(), more))
		m.failureRows = append(m.failureRows, existing.id)
	}
}

// issueBannerLine is issueLine with an optional +N tail. The retry hint stays
// visible by truncating the message first, because a retry key that vanishes
// at narrow widths is a keyboard trap.
func (m *Model) issueBannerLine(existing *issue, width, more int) string {
	t := m.theme
	glyph, style := t.Muted.Render("●"), t.Muted
	switch existing.kind {
	case IssueWarn:
		glyph, style = t.Warning.Render("⚠"), t.Warning
	case IssueError:
		glyph, style = t.Error.Render("✗"), t.Error
	case IssueInfo:
	}
	text := b3OneLine(existing.text)
	if existing.detail != "" {
		text += " — " + b3OneLine(existing.detail)
	}
	left := glyph + " " + style.Render(text)
	var tails []string
	if existing.retry != nil {
		if key := m.keys.Hint(keymap.Retry); key != "" {
			tails = append(tails, key+" retry")
		}
	}
	if more > 0 {
		tails = append(tails, fmt.Sprintf("+%d", more))
		if width < 20 {
			// At very narrow widths the count matters more than the retry
			// hint; the failure itself remains visible above the status line.
			tails = []string{fmt.Sprintf("+%d", more)}
		}
	}
	right := t.Faint.Render(strings.Join(tails, "  "))
	if right == "" {
		return xansi.Truncate(left, max(width, 1), "…")
	}
	rightWidth := lipgloss.Width(right)
	room := width - rightWidth - 1
	if room < 1 {
		return xansi.Truncate(right, max(width, 1), "")
	}
	left = xansi.Truncate(left, room, "…")
	return spread(left, right, width)
}

// drawWelcome fills an empty root feed with the welcome screen: opening, no
// model configured, or a fresh conversation.
func (m *Model) drawWelcome(scr ui.Screen, area ui.Rect) {
	m.input.SetWidth(area.Dx())
	lines := welcome.Render(m.theme, m.welcomeStatus(), area.Dx(), area.Dy(), m.welcomeControls())
	ui.Lines(lines).Draw(scr, area)
}

// activityLine shows what is happening now. The footer stays stable.
func (m *Model) activityLine(width int) string {
	t := m.theme
	if hint := m.completionHint(width); hint != "" {
		return hint
	}
	left := ""
	switch view, ok := m.childAgent(); {
	case m.running && m.session != nil && m.child == nil:
		left = t.Accent.Render(m.spinnerGlyph()) + " " + t.Muted.Render(b3OneLine(firstNonEmpty(m.activity, "working")))
		if !m.since.IsZero() {
			left += t.Faint.Render("  " + elapsed(time.Since(m.since)))
		}
	case ok && view.Working():
		left = t.Agent.Render(m.spinnerGlyph()) + " " + t.Agent.Render(b3OneLine(view.Name)) +
			" " + t.Muted.Render(b3OneLine(firstNonEmpty(view.CurrentTool, view.Status)))
	case m.opening && !m.welcomeVisible():
		// The welcome screen names the opening state already; the activity row
		// stays quiet until there is a transcript to report on.
		left = t.Accent.Render(m.spinnerGlyph()) + " " + t.Faint.Render("opening session")
	case m.toastActive():
		style := t.Muted
		switch m.toast.level {
		case toastWarn:
			style = t.Warning
		case toastError:
			style = t.Error
		case toastInfo:
		}
		left = style.Render(b3OneLine(m.toast.text))
	case m.PermissionNeeded():
		left = t.Warning.Render(firstNonEmpty(m.activity, "permission needed"))
	}
	// Queue depth lives only on the composer's top rule now.
	var right []string
	if m.viewport().More() {
		right = append(right, t.Faint.Render("↓ more"))
	}
	return fitParts(left, right, "   ", width)
}

func (m *Model) toastActive() bool {
	return m.toast.text != "" && time.Now().Before(m.toast.until)
}

// topRule labels the composer with its recipient, status and queue depth.
func (m *Model) topRule(width int) string {
	t := m.theme
	left := t.Accent.Render("→ ") + t.Text.Render(b3OneLine(m.Recipient()))
	if status := m.recipientStatus(); status != "" {
		left += t.Faint.Render("  " + b3OneLine(status))
	}
	right := m.modeBadge()
	if len(m.queued) > 0 {
		right += t.Faint.Render(", " + plural(len(m.pending), "message") + " queued")
	}
	if hint := m.completionFallback(width); hint != "" {
		right = hint
	}
	return m.ruleLine(width, left, right)
}

// modeBadge styles the visible execution mode. Smart and auto are autonomous
// so they use the accent; plan warns; manual stays muted.
func (m *Model) modeBadge() string {
	switch m.Mode() {
	case ModePlan:
		return m.theme.Warning.Render(string(m.Mode()))
	case ModeSmart, ModeAuto:
		return m.theme.Accent.Render(string(m.Mode()))
	default:
		return m.theme.Muted.Render(string(m.Mode()))
	}
}

// bottomRule shows only contextual shortcuts. Idle hints live on the welcome
// screen and in help; the rule stays quiet otherwise. Mode and queue depth are
// already on the top rule, so they never repeat here.
func (m *Model) bottomRule(width int) string {
	t := m.theme
	hints := m.hintParts()
	if len(hints) == 0 {
		return t.Rule.Render(strings.Repeat("─", max(width, 1)))
	}
	left := t.Faint.Render(strings.Join(hints, ", "))
	if lipgloss.Width(left) > width {
		// Keep the highest-priority hint instead of dropping every hint.
		first := xansi.Truncate(hints[0], max(width-2, 1), "…")
		return m.ruleLine(width, t.Faint.Render(first), "")
	}
	return m.ruleLine(width, left, "")
}

func (m *Model) hintParts() []string {
	key := func(action keymap.Action, label string) string {
		hint := b3OneLine(m.keys.Hint(action))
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
	if strings.TrimSpace(m.input.Value()) != "" {
		hints = append(hints,
			key(keymap.Send, "send"),
			key(keymap.Newline, "newline"),
			key(keymap.Cancel, "cancel"),
		)
		if m.running {
			hints = append(hints, key(keymap.Queue, "queue"))
		}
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

// footer always shows the model and thinking level on the left and contextual
// status on the right. Mode and queue depth are not repeated here, and the
// context meter only appears once it is close to the limit.
func (m *Model) footer(width int) string {
	if status, ok := m.permissionFooterStatus(width); ok {
		return status
	}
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
	left := t.Text.Render(b3OneLine(name))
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
			parts = append(parts, t.Agent.Render(m.spinnerGlyph())+" "+t.Muted.Render(label))
		} else {
			parts = append(parts, t.Faint.Render(label))
		}
	}
	if used := m.contextUsed(); used > 0 {
		if window := m.contextWindow(); window > 0 && float64(used) >= contextAlarm*float64(window) {
			parts = append(parts, t.Warning.Render(compact(used)+" / "+compact(window)))
		}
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
	// Every field except the build version and the root agent name comes from
	// configuration, the filesystem or the kernel; sanitize at the boundary so
	// the welcome screen can never render an escape sequence.
	status := welcome.Status{
		Cwd: b3OneLine(m.cwd()), ConfigPath: b3OneLine(m.configPath()), Agent: domainRoot,
		Version: m.version(), Session: b3OneLine(m.teamID), Working: m.opening,
		Mode: b3OneLine(string(m.Mode())), ModeHint: b3OneLine(modeWelcomeHint(m.Mode())),
		ModeKeys: b3OneLine(m.keys.Hint(keymap.Mode)),
	}
	file := m.file()
	status.Providers = len(file.Providers)
	status.Models = len(file.Refs())

	ref := ""
	if m.session != nil {
		live := m.session.Agent.Status()
		ref = live.Model.Ref
		status.Thinking = b3OneLine(live.Thinking)
		status.Model = b3OneLine(live.Model.Name)
		status.Session = b3OneLine(m.session.Team)
		// Session warnings already become issues in open(); the welcome screen
		// does not repeat them.
	}
	if ref == "" {
		ref = m.defaultRef()
	}
	if ref != "" {
		status.Configured = true
		status.Provider = b3OneLine(providerOf(ref))
		if status.Model == "" {
			status.Model = b3OneLine(m.modelName(ref))
		}
	}
	if len(file.Refs()) > 0 {
		status.Configured = true
	}
	if status.Thinking == "" {
		status.Thinking = b3OneLine(firstNonEmpty(m.deps.Thinking, file.Thinking))
	}
	switch {
	case m.deps.ConfigErr != nil:
		status.Problem = b3OneLine(m.deps.ConfigErr.Error())
	case !status.Configured:
		status.Problem = "no provider or model is configured"
	}
	status.Working = m.opening && status.Configured
	return status
}

// welcomeControls are the live key hints for the two action rows: send, help
// and the first-run setup key, plus cancel while a session is opening.
func (m *Model) welcomeControls() []welcome.Control {
	return []welcome.Control{
		{Keys: b3OneLine(m.keys.Hint(keymap.Send)), Label: "send"},
		{Keys: b3OneLine(m.keys.Hint(keymap.Preferences)), Label: "preferences"},
		{Keys: b3OneLine(m.keys.Hint(keymap.Help)), Label: "help"},
		{Keys: b3OneLine(m.keys.Hint(keymap.Cancel)), Label: "cancel"},
	}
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

// oneLine flattens text for modal border labels. It deliberately preserves
// ANSI styling: borderLabel applies its own style to the result, and every
// title/footer that reaches it is either static app text or already sanitized
// (for example output.New sanitizes the viewer title). Untrusted app text goes
// through b3OneLine instead.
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
