package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	modalCenterWidth = 72
	modalBottomMax   = 14
	modalWheelLines  = 3
)

// modal returns the focused dialog, or nil.
func (m *Model) modal() overlay.Modal {
	if len(m.modals) == 0 {
		return nil
	}
	return m.modals[len(m.modals)-1]
}

// pushModal focuses modal above the current stack. Dialogs stay open across
// session events, streaming and resizes.
func (m *Model) pushModal(modal overlay.Modal) tea.Cmd {
	if modal == nil {
		return nil
	}
	m.modals = append(m.modals, modal)
	return nil
}

// popModal closes the focused dialog, returning focus and the cursor to the
// composer.
func (m *Model) popModal() tea.Cmd {
	if len(m.modals) == 0 {
		return nil
	}
	m.modals = m.modals[:len(m.modals)-1]
	m.modalContent, m.modalBox = ui.Rect{}, ui.Rect{}
	return nil
}

// closeModal closes the focused dialog.
func (m *Model) closeModal() tea.Cmd { return m.popModal() }

// PushModal opens a dialog. Features in this package normally use pushModal.
func (m *Model) PushModal(modal overlay.Modal) tea.Cmd { return m.pushModal(modal) }

// PopModal closes the focused dialog.
func (m *Model) PopModal() tea.Cmd { return m.popModal() }

// ModalDepth reports how many dialogs are stacked.
func (m *Model) ModalDepth() int { return len(m.modals) }

// modalTitle reports the focused dialog's title for snapshots.
func (m *Model) modalTitle() string {
	if modal := m.modal(); modal != nil {
		return modal.Title()
	}
	return ""
}

// modalLayout is the geometry of one rendered dialog.
type modalLayout struct {
	box     ui.Rect
	content ui.Rect
	env     overlay.Env
	lines   []string
	footer  string
	status  string
}

// modalScroller is the optional interface for dialogs with content larger than
// their box. The shell forwards wheel and pgup/pgdn to it after the dialog
// declines them, and never to the transcript behind the dialog.
type modalScroller interface {
	Scroll(delta int)
}

// layoutContent renders a dialog exactly once at maxHeight, the largest
// content area it can get this frame, and returns the lines the box will show.
// Modals window their own content to Env.Height; a modal that returns more
// lines than fit is clamped, with the last content row reserved for a dim
// overflow cue so no real content hides behind it. The box height follows the
// returned line count, capped at maxHeight, so a dialog that draws fewer rows
// than it could still gets a compact box.
func (m *Model) layoutContent(modal overlay.Modal, env overlay.Env, maxHeight int) ([]string, int, overlay.Env) {
	maxHeight = max(maxHeight, 1)
	env.Height = maxHeight
	raw := modal.Render(env)
	if len(raw) <= maxHeight {
		height := max(len(raw), 1)
		env.Height = height
		return clampLines(raw, height), height, env
	}
	height := maxHeight
	renderHeight := height
	if height > 1 {
		renderHeight = height - 1
	}
	lines := clampLines(raw, renderHeight)
	_, scrollable := modal.(modalScroller)
	cue := m.overflowCue(len(raw), renderHeight, scrollable)
	if height <= 1 {
		lines = []string{cue}
	} else {
		lines = append(lines, cue)
	}
	env.Height = height
	return lines, height, env
}

// overflowCue is the dim row that tells the user content continues past the
// box. It never replaces the dialog's own footer hints. Dialogs that implement
// Scroll advertise pgup/pgdn; the rest only suggest resizing the terminal so
// the cue never promises a key that does nothing.
func (m *Model) overflowCue(total, visible int, scrollable bool) string {
	hidden := max(total-visible, 1)
	hint := "resize"
	if scrollable {
		hint = "pgup/pgdn"
	}
	return m.theme.Faint.Render(fmt.Sprintf("… %d more, %s", hidden, hint))
}

// layoutModal computes the box and content area from one render of the focused
// dialog at the largest content height available this frame.
func (m *Model) layoutModal(area Layout, modal overlay.Modal) modalLayout {
	env := overlay.Env{
		Theme: m.theme, Frame: m.spinnerFrame(), Now: m.now(),
		Compact: m.display.Compact, Accessible: m.display.ScreenReader,
	}
	status := m.modalStatus(modal, max(area.Column.Dx()-4, 1))
	var box ui.Rect
	var lines []string
	var height int
	switch modal.Kind() {
	case overlay.Center:
		body := area.Body
		width := min(max(body.Dx(), 1), modalCenterWidth)
		contentWidth := max(width-4, 1)
		maxContent := max(body.Dy()-2, 1)
		env.Width = contentWidth
		lines, height, env = m.layoutContent(modal, env, maxContent)
		boxHeight := min(height+2, max(body.Dy(), 1))
		x := body.Min.X + max((body.Dx()-width)/2, 0)
		y := body.Min.Y + max((body.Dy()-boxHeight)/2, 0)
		box = ui.Area(x, y, width, boxHeight)
	case overlay.Bottom:
		width := max(area.Column.Dx(), 1)
		contentWidth := max(width-4, 1)
		anchor := area.Column.Max.Y
		if !area.Composer.Empty() {
			anchor = area.Composer.Min.Y
		}
		available := min(max(anchor-area.Column.Min.Y, 1), modalBottomMax)
		maxContent := max(available-2, 1)
		env.Width = contentWidth
		lines, height, env = m.layoutContent(modal, env, maxContent)
		boxHeight := min(height+2, max(anchor-area.Column.Min.Y, 1))
		box = ui.Area(area.Column.Min.X, max(anchor-boxHeight, area.Column.Min.Y), width, boxHeight)
	case overlay.Full:
		box = area.Body
		env.Width = max(box.Dx()-4, 1)
		env.Compact = m.display.Compact
		lines, _, env = m.layoutContent(modal, env, max(box.Dy()-2, 1))
		return modalLayout{box: box, content: modalContent(box), env: env, lines: lines, footer: modal.Footer(env), status: m.modalStatus(modal, env.Width)}
	}
	return modalLayout{
		box: box, content: modalContent(box), env: env, lines: lines,
		footer: modal.Footer(env), status: status,
	}
}

// modalStatus is the compact line a dialog shows when the terminal is too
// small for its box. Dialogs with a pending/safety status (permissions) can
// implement StatusLine; everything else falls back to title plus the escape
// key that closes it, so no dialog ever owns keys with nothing on screen.
func (m *Model) modalStatus(modal overlay.Modal, width int) string {
	if status, ok := modal.(interface{ StatusLine(int) string }); ok {
		if line := strings.TrimSpace(status.StatusLine(width)); line != "" {
			return line
		}
	}
	return oneLine(modal.Title()) + "  esc close"
}

// modalContent is the padded inner area of a box.
func modalContent(box ui.Rect) ui.Rect {
	return ui.Area(box.Min.X+2, box.Min.Y+1, max(box.Dx()-4, 0), max(box.Dy()-2, 0))
}

func clampLines(lines []string, height int) []string {
	if height <= 0 {
		return nil
	}
	if len(lines) > height {
		return lines[:height]
	}
	return lines
}

// drawModal composites the focused dialog and returns its cursor.
func (m *Model) drawModal(area Layout, modal overlay.Modal) (ui.Layer, *tea.Cursor) {
	layout := m.layoutModal(area, modal)
	m.modalBox, m.modalContent = layout.box, layout.content
	lines := m.boxLines(layout, modal.Title(), layout.footer)
	var cursor *tea.Cursor
	if position, ok := modal.Cursor(layout.env); ok && !layout.content.Empty() {
		x := layout.content.Min.X + clamp(position.X, 0, layout.content.Dx()-1)
		y := layout.content.Min.Y + clamp(position.Y, 0, layout.content.Dy()-1)
		cursor = tea.NewCursor(x, y)
		cursor.Shape = position.Shape
		if position.Color != "" {
			cursor.Color = m.theme.Color(position.Color)
		} else {
			cursor.Color = m.theme.Color(m.theme.Palette.Accent)
		}
	}
	return ui.Layer{Area: layout.box, View: ui.Lines(lines)}, cursor
}

// boxLines draws border, title, padding and footer hints. Below two rows or
// two columns there is no box to draw, so it returns one compact status line
// instead of an invisible layer that would still consume every key.
func (m *Model) boxLines(layout modalLayout, title, footer string) []string {
	box, content, rule := layout.box, layout.content, m.theme.Rule
	if box.Dx() <= 0 || box.Dy() <= 0 {
		return nil
	}
	if box.Dx() < 2 || box.Dy() < 2 {
		status := layout.status
		if status == "" {
			status = oneLine(title) + "  esc close"
		}
		style := m.theme.Muted
		if strings.HasPrefix(status, "permission") || strings.HasPrefix(status, "pending") {
			style = m.theme.Warning
		}
		return []string{m.tinyLine(style.Render(status), box.Dx())}
	}
	inner := box.Dx() - 2
	ascii := m.display.ScreenReader
	leftCorner, rightCorner := "╭", "╮"
	bottomLeft, bottomRight, vertical := "╰", "╯", "│"
	if ascii {
		leftCorner, rightCorner, bottomLeft, bottomRight, vertical = "+", "+", "+", "+", "|"
	}
	lines := make([]string, 0, box.Dy())
	lines = append(lines, rule.Render(leftCorner)+m.borderLabel(title, inner, m.theme.Muted, ascii)+rule.Render(rightCorner))
	for y := range content.Dy() {
		text := ""
		if y < len(layout.lines) {
			text = layout.lines[y]
		}
		lines = append(lines, rule.Render(vertical)+" "+fitWidth(text, content.Dx())+" "+rule.Render(vertical))
	}
	if footer == "" {
		footer = "esc close"
	}
	lines = append(lines, rule.Render(bottomLeft)+m.borderLabel(footer, inner, m.theme.Faint, ascii)+rule.Render(bottomRight))
	return lines
}

// tinyLine fits a status line into a one-row surface. Very narrow terminals
// keep the first characters rather than an ellipsis-only row, which would look
// like an empty dialog.
func (m *Model) tinyLine(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if width <= 3 {
		plain := []rune(xansi.Strip(oneLine(text)))
		if len(plain) > width {
			plain = plain[:width]
		}
		return string(plain) + strings.Repeat(" ", max(width-len(plain), 0))
	}
	return fitWidth(text, width)
}

// borderLabel draws "─ label ────┘" chrome content of exactly width cells.
func (m *Model) borderLabel(label string, width int, style lipgloss.Style, ascii bool) string {
	rule := m.theme.Rule.Render
	label = oneLine(label)
	fill, gap := "─", "─"
	if ascii {
		fill, gap = "-", "-"
	}
	if label == "" || width < 6 {
		return rule(strings.Repeat(fill, max(width, 0)))
	}
	label = xansi.Truncate(label, width-4, "…")
	space := width - 4 - xansi.StringWidth(label)
	return rule(fill+" ") + style.Render(label) + rule(" "+strings.Repeat(gap, max(space, 0))+gap)
}

// fitWidth truncates and pads text to exactly width cells.
func fitWidth(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = xansi.Truncate(text, width, "…")
	return text + strings.Repeat(" ", max(width-xansi.StringWidth(text), 0))
}

// routeModal sends keys, paste, wheel and clicks to the focused dialog. It
// returns handled=true whenever the dialog consumed the message, including
// keys that must never reach the composer behind it.
func (m *Model) routeModal(msg tea.Msg) (tea.Cmd, bool) {
	modal := m.modal()
	if modal == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg:
		return m.handleModal(modal, msg)
	case tea.MouseWheelMsg:
		return m.handleModal(modal, tea.MouseWheelMsg{
			X: msg.X - m.modalContent.Min.X, Y: msg.Y - m.modalContent.Min.Y,
			Button: msg.Button, Mod: msg.Mod,
		})
	case tea.MouseClickMsg:
		return m.handleModal(modal, tea.MouseClickMsg{
			X: msg.X - m.modalContent.Min.X, Y: msg.Y - m.modalContent.Min.Y,
			Button: msg.Button, Mod: msg.Mod,
		})
	}
	return nil, false
}

// handleModal runs a modal handler. A focused dialog owns keys, paste, wheel
// and clicks. When it declines, only the explicit global allowlist below may
// run; nothing reaches input.Update or app.escape, because the composer and a
// running turn sit behind the dialog. Paste and mouse input are always
// swallowed so a declined event can never scroll or click the transcript.
func (m *Model) handleModal(modal overlay.Modal, msg tea.Msg) (tea.Cmd, bool) {
	event, cmd, handled := modal.Handle(msg)
	if handled {
		if event.Kind != "" {
			if next := m.onOverlayEvent(event); next != nil {
				return tea.Batch(cmd, next), true
			}
		}
		return cmd, true
	}
	switch msg := msg.(type) {
	case tea.PasteMsg, tea.MouseClickMsg:
		return cmd, true
	case tea.MouseWheelMsg:
		if scroller, ok := modal.(modalScroller); ok {
			switch msg.Button {
			case tea.MouseWheelUp:
				scroller.Scroll(-modalWheelLines)
			case tea.MouseWheelDown:
				scroller.Scroll(modalWheelLines)
			default:
				// Other wheel buttons are not part of the modal contract.
			}
		}
		return cmd, true
	case tea.KeyPressMsg:
		switch msg.String() {
		case "pgup", "pgdown":
			if scroller, ok := modal.(modalScroller); ok {
				delta := max(m.modalContent.Dy()-1, 1)
				if msg.String() == "pgup" {
					delta = -delta
				}
				scroller.Scroll(delta)
			}
			return cmd, true
		}
		// Global allowlist: quit only. It saves drafts and closes the app, but
		// never edits the composer. Every other declined key, including esc and
		// ctrl+c, stays swallowed; a dialog that wants to close handles it
		// itself (or returns its own Close event).
		if action, ok := m.keys.Action(msg.String()); ok && action == keymap.Quit {
			if next, handled := m.onAction(action); handled && next != nil {
				return tea.Batch(cmd, next), true
			}
		}
		return cmd, true
	}
	return cmd, false
}

// onOverlayEvent is the single dispatch point for dialog events. Feature
// events register a handler with registerOverlay; a feature that needs another
// dialog only has to call pushModal from its own file.
func (m *Model) onOverlayEvent(event overlay.Event) tea.Cmd {
	switch event.Kind {
	case "close":
		return m.closeModal()
	case "pick":
		m.popModal()
		return m.onPick(event)
	case "toast":
		return m.notify(event.Value, toastInfo)
	case "retry":
		return m.retryLatestIssue()
	}
	if handler := overlayHandler(event.Kind); handler != nil {
		return handler(m, event)
	}
	return nil
}
