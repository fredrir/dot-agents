package app

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	modalCenterWidth = 72
	modalBottomMax   = 14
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
}

// layoutModal computes the box and content area, then renders the content at
// the exact size the box can hold.
func (m *Model) layoutModal(area Layout, modal overlay.Modal) modalLayout {
	env := overlay.Env{
		Theme: m.theme, Frame: m.spinnerFrame(), Now: m.now(),
		Compact: m.display.Compact,
	}
	var box ui.Rect
	var lines []string
	switch modal.Kind() {
	case overlay.Center:
		body := area.Body
		width := min(max(body.Dx(), 1), modalCenterWidth)
		contentWidth := max(width-4, 1)
		maxContent := max(body.Dy()-2, 1)
		env.Width, env.Height = contentWidth, maxContent
		lines = clampLines(modal.Render(env), maxContent)
		height := max(min(len(lines), maxContent), 1)
		env.Height = height
		lines = clampLines(modal.Render(env), height)
		height = max(len(lines), 1)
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
		env.Width, env.Height = contentWidth, maxContent
		lines = clampLines(modal.Render(env), maxContent)
		height := max(min(len(lines), maxContent), 1)
		env.Height = height
		lines = clampLines(modal.Render(env), height)
		height = max(len(lines), 1)
		boxHeight := min(height+2, max(anchor-area.Column.Min.Y, 1))
		box = ui.Area(area.Column.Min.X, max(anchor-boxHeight, area.Column.Min.Y), width, boxHeight)
	case overlay.Full:
		box = area.Body
		env.Width = max(box.Dx()-4, 1)
		env.Height = max(box.Dy()-2, 1)
		env.Compact = m.display.Compact
		lines = clampLines(modal.Render(env), env.Height)
		return modalLayout{box: box, content: modalContent(box), env: env, lines: lines, footer: modal.Footer(env)}
	}
	return modalLayout{
		box: box, content: modalContent(box), env: env, lines: lines,
		footer: modal.Footer(env),
	}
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

// boxLines draws border, title, padding and footer hints.
func (m *Model) boxLines(layout modalLayout, title, footer string) []string {
	box, content, rule := layout.box, layout.content, m.theme.Rule
	if box.Dx() < 2 || box.Dy() < 2 {
		return nil
	}
	inner := box.Dx() - 2
	lines := make([]string, 0, box.Dy())
	lines = append(lines, rule.Render("╭")+m.borderLabel(title, inner, m.theme.Muted)+rule.Render("╮"))
	for y := range content.Dy() {
		text := ""
		if y < len(layout.lines) {
			text = layout.lines[y]
		}
		lines = append(lines, rule.Render("│")+" "+fitWidth(text, content.Dx())+" "+rule.Render("│"))
	}
	lines = append(lines, rule.Render("╰")+m.borderLabel(footer, inner, m.theme.Faint)+rule.Render("╯"))
	return lines
}

// borderLabel draws "─ label ────┘" chrome content of exactly width cells.
func (m *Model) borderLabel(label string, width int, style lipgloss.Style) string {
	rule := m.theme.Rule.Render
	label = oneLine(label)
	if label == "" || width < 6 {
		return rule(strings.Repeat("─", max(width, 0)))
	}
	label = xansi.Truncate(label, width-4, "…")
	gap := width - 4 - xansi.StringWidth(label)
	return rule("─ ") + style.Render(label) + rule(" "+strings.Repeat("─", max(gap, 0))+"─")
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

// handleModal runs a modal handler and its event. Paste and printable keys
// that the dialog declines are swallowed, because they must never reach the
// composer behind it.
func (m *Model) handleModal(modal overlay.Modal, msg tea.Msg) (tea.Cmd, bool) {
	event, cmd, handled := modal.Handle(msg)
	if !handled {
		switch msg := msg.(type) {
		case tea.PasteMsg:
			return cmd, true
		case tea.KeyPressMsg:
			printable := msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && unicode.IsPrint(msg.Code)
			if msg.Text != "" || printable || msg.Code == tea.KeyEnter || msg.Code == tea.KeyTab {
				return cmd, true
			}
		}
		return cmd, false
	}
	if event.Kind != "" {
		if next := m.onOverlayEvent(event); next != nil {
			return tea.Batch(cmd, next), true
		}
	}
	return cmd, true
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
