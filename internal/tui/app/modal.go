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

func (m *Model) modal() overlay.Modal {
	if len(m.modals) == 0 {
		return nil
	}
	return m.modals[len(m.modals)-1]
}

func (m *Model) pushModal(modal overlay.Modal) tea.Cmd {
	if modal == nil {
		return nil
	}
	m.modals = append(m.modals, modal)
	return nil
}

func (m *Model) popModal() tea.Cmd {
	if len(m.modals) == 0 {
		return nil
	}
	m.modals = m.modals[:len(m.modals)-1]
	m.modalContent, m.modalBox = ui.Rect{}, ui.Rect{}
	return nil
}

func (m *Model) closeModal() tea.Cmd { return m.popModal() }

func (m *Model) PushModal(modal overlay.Modal) tea.Cmd { return m.pushModal(modal) }

func (m *Model) PopModal() tea.Cmd { return m.popModal() }

func (m *Model) ModalDepth() int { return len(m.modals) }

func (m *Model) modalTitle() string {
	if modal := m.modal(); modal != nil {
		return modal.Title()
	}
	return ""
}

type modalLayout struct {
	box     ui.Rect
	content ui.Rect
	env     overlay.Env
	lines   []string
	footer  string
	status  string
}

type modalScroller interface {
	Scroll(delta int)
}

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

func (m *Model) overflowCue(total, visible int, scrollable bool) string {
	hidden := max(total-visible, 1)
	hint := "resize"
	if scrollable {
		hint = "pgup/pgdn"
	}
	return m.theme.Faint.Render(fmt.Sprintf("… %d more, %s", hidden, hint))
}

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

func (m *Model) modalStatus(modal overlay.Modal, width int) string {
	if status, ok := modal.(interface{ StatusLine(int) string }); ok {
		if line := strings.TrimSpace(status.StatusLine(width)); line != "" {
			return line
		}
	}
	return oneLine(modal.Title()) + "  esc close"
}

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

func fitWidth(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = xansi.Truncate(text, width, "…")
	return text + strings.Repeat(" ", max(width-xansi.StringWidth(text), 0))
}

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
		if action, ok := m.keys.Action(msg.String()); ok && action == keymap.Quit {
			if next, handled := m.onAction(action); handled && next != nil {
				return tea.Batch(cmd, next), true
			}
		}
		return cmd, true
	}
	return cmd, false
}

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
