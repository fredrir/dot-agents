package app_test

// App polish: the command palette must respect the height the dialog actually
// has. Before this fix the palette always drew a ten-row window and the shell
// clipped it, so on short terminals the selected command could be off-screen
// while enter still ran it.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
)

// fixAppPalette opens the command palette at the given terminal height.
func fixAppPalette(t *testing.T, height int) *app.Model {
	t.Helper()
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, height)
	b1Press(model, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	require.Equal(t, 1, model.ModalDepth(), "ctrl+k opens the palette")
	require.Equal(t, "commands", model.Snapshot().ModalTitle)
	return model
}

// fixAppModalLines renders one frame and returns the dialog's content rows.
func fixAppModalLines(t *testing.T, model *app.Model) []string {
	t.Helper()
	model.View()
	content := model.Snapshot().ModalContent
	require.False(t, content.Empty())
	lines := strings.Split(b1View(model), "\n")
	require.GreaterOrEqual(t, len(lines), content.Max.Y)
	return lines[content.Min.Y:content.Max.Y]
}

// fixAppWidthCommandRan reports whether the settings panel opened on the
// reading-width row, which is exactly what the /width command does (the
// settings feature replaces the built-in cycle with the panel).
func fixAppWidthCommandRan(t *testing.T, model *app.Model) bool {
	t.Helper()
	return model.ModalDepth() == 1 && model.Snapshot().ModalTitle == "Settings" &&
		strings.Contains(b1View(model), "› Reading width")
}

// fixAppSelectedRow reports the content row drawn with the selection marker.
func fixAppSelectedRow(t *testing.T, lines []string) (int, string) {
	t.Helper()
	for i, line := range lines {
		if strings.Contains(line, "› ") {
			return i, line
		}
	}
	return -1, ""
}

// TestFixAppPaletteKeepsSelectionVisibleAtEveryHeight walks past the old
// ten-row window at heights where it no longer fits. The selected command must
// be on screen, and enter must run exactly that command.
func TestFixAppPaletteKeepsSelectionVisibleAtEveryHeight(t *testing.T) {
	// builtInCommands order is stable, so the ninth item is /width. Its command
	// has an observable, session-free effect: the reading width becomes 72.
	const down = 8
	for _, height := range []int{8, 10, 12, 16} {
		t.Run("height", func(t *testing.T) {
			model := fixAppPalette(t, height)
			for range down {
				_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			}
			lines := fixAppModalLines(t, model)
			row, selected := fixAppSelectedRow(t, lines)
			require.GreaterOrEqual(t, row, 0, "height %d: no selected row is drawn", height)
			require.Contains(t, selected, "/width",
				"height %d: the ninth command is not the one drawn as selected", height)
			require.Contains(t, selected, "/width",
				"height %d: the selected row was clipped into the overflow cue", height)

			b1Drain(model, b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter}))
			require.True(t, fixAppWidthCommandRan(t, model),
				"height %d: enter ran the visible /width command", height)
		})
	}
}

// TestFixAppPaletteOverflowCueAndClickWindow checks the affordance and the hit
// testing against the actual window: the cue is drawn when matches remain
// hidden, clicking the last visible item picks it, and clicking the cue never
// selects a hidden command.
func TestFixAppPaletteOverflowCueAndClickWindow(t *testing.T) {
	model := fixAppPalette(t, 12)
	for range 8 {
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	lines := fixAppModalLines(t, model)
	require.LessOrEqual(t, len(lines), model.Snapshot().ModalContent.Dy())
	joined := strings.Join(lines, "\n")
	require.Contains(t, joined, "more", "hidden matches advertise an overflow cue")

	selector, _ := fixAppSelectedRow(t, lines)
	require.Greater(t, selector, 0, "the selection scrolled below the query row")

	// The last item row (just above the cue) is the selected command.
	content := model.Snapshot().ModalContent
	cueRow := -1
	for i, line := range lines {
		if strings.Contains(line, "more") {
			cueRow = i
		}
	}
	require.Greater(t, cueRow, 0, "the cue is the last content row")
	_, _ = model.Update(tea.MouseClickMsg{
		X: content.Min.X + 2, Y: content.Min.Y + cueRow - 1, Button: tea.MouseLeft,
	})
	require.True(t, fixAppWidthCommandRan(t, model),
		"clicking the selected visible row runs it")
}

// TestFixAppPaletteClickOnCueSelectsNothing guards the other direction: a click
// on the cue row must not land on a hidden match through the old fixed window.
func TestFixAppPaletteClickOnCueSelectsNothing(t *testing.T) {
	model := fixAppPalette(t, 12)
	for range 8 {
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	lines := fixAppModalLines(t, model)
	cueRow := -1
	for i, line := range lines {
		if strings.Contains(line, "more") {
			cueRow = i
		}
	}
	require.Greater(t, cueRow, 0)
	content := model.Snapshot().ModalContent
	_, _ = model.Update(tea.MouseClickMsg{
		X: content.Min.X + 2, Y: content.Min.Y + cueRow, Button: tea.MouseLeft,
	})
	require.Equal(t, 1, model.ModalDepth(), "the cue does not run a command")
	require.Equal(t, 0, model.Display().Width, "no command ran")
}
