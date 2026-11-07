package app

// Accessibility commands. The settings panel exposes the same switches; these
// slash commands keep them discoverable from the palette and help's command
// list without adding another permanent footer hint.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/palette"
)

func init() {
	registerCommand(palette.Item{Title: "/screen-reader", Hint: "linear, labelled output", Value: "screen-reader"},
		func(m *Model) tea.Cmd { return m.toggleScreenReader() })
	registerCommand(palette.Item{Title: "/mouse", Hint: "mouse reporting", Value: "mouse"},
		func(m *Model) tea.Cmd { return m.toggleMouse() })
	registerCommand(palette.Item{Title: "/alt-screen", Hint: "alternate screen", Value: "alt-screen"},
		func(m *Model) tea.Cmd { return m.toggleAltScreen() })
}

func (m *Model) toggleScreenReader() tea.Cmd {
	display := m.display
	display.ScreenReader = !display.ScreenReader
	state := "off"
	if display.ScreenReader {
		state = "on"
	}
	return tea.Batch(m.setDisplay(display), m.notify("screen reader "+state, toastInfo))
}

func (m *Model) toggleMouse() tea.Cmd {
	display := m.display
	display.Mouse = !display.Mouse
	state := "off"
	if display.Mouse {
		state = "on"
	}
	return tea.Batch(m.setDisplay(display), m.notify("mouse "+state, toastInfo))
}

func (m *Model) toggleAltScreen() tea.Cmd {
	display := m.display
	display.AltScreen = !display.AltScreen
	state := "off"
	if display.AltScreen {
		state = "on"
	}
	return tea.Batch(m.setDisplay(display), m.notify("alternate screen "+state, toastInfo))
}
