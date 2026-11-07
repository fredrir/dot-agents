package app_test

// App polish: a focused dialog owns keys and paste, but mouse input aimed
// outside its box belongs to whatever the user can see there. Forwarding it to
// the dialog made clicks and wheel events act on a dialog the pointer was not
// over.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestFixAppModalIgnoresMouseOutsideItsBox(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	tool := &transcript.Tool{Name: "bash", Label: "ls", Output: "one\ntwo"}
	model.AppendBlock(tool)
	modal := &recordModal{lines: []string{"one", "two", "three"}}
	model.PushModal(modal)
	model.View()

	snapshot := model.Snapshot()
	box, content := snapshot.ModalBox, snapshot.ModalContent
	require.False(t, box.Empty())
	require.False(t, content.Empty())
	body := model.Layout().Body
	require.Greater(t, box.Min.Y, body.Min.Y, "the center dialog leaves transcript rows above it")

	// Wheel above the dialog, over the transcript.
	_, _ = model.Update(tea.MouseWheelMsg{
		X: box.Min.X + 1, Y: box.Min.Y - 1, Button: tea.MouseWheelDown,
	})
	// Click the first transcript row, which is outside the dialog.
	_, _ = model.Update(tea.MouseClickMsg{
		X: body.Min.X + 2, Y: body.Min.Y, Button: tea.MouseLeft,
	})
	require.Empty(t, modal.msgs, "mouse outside the dialog must not reach it")
	require.Nil(t, tool.Open, "the transcript behind the dialog is not clicked either")
	require.Equal(t, 1, model.ModalDepth(), "the dialog stays focused")

	// The same events inside the box still reach the dialog, translated.
	_, _ = model.Update(tea.MouseWheelMsg{
		X: content.Min.X + 1, Y: content.Min.Y + 1, Button: tea.MouseWheelDown,
	})
	_, _ = model.Update(tea.MouseClickMsg{
		X: content.Min.X + 2, Y: content.Min.Y + 1, Button: tea.MouseLeft,
	})
	require.Len(t, modal.msgs, 2, "inside clicks keep working")
	click, ok := modal.msgs[1].(tea.MouseClickMsg)
	require.True(t, ok)
	require.Equal(t, 2, click.X)
	require.Equal(t, 1, click.Y)
}

// TestFixAppOutsideClickDoesNotRunPaletteCommand guards the visible symptom:
// clicking well above a bottom palette must not select or run a command.
func TestFixAppOutsideClickDoesNotRunPaletteCommand(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	b1Press(model, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	model.View()
	box := model.Snapshot().ModalBox
	require.False(t, box.Empty())
	body := model.Layout().Body
	require.Less(t, body.Min.Y, box.Min.Y)

	_, _ = model.Update(tea.MouseClickMsg{
		X: body.Min.X + 2, Y: body.Min.Y, Button: tea.MouseLeft,
	})
	require.Equal(t, 1, model.ModalDepth(), "the outside click is dropped, not treated as a pick")
	require.Equal(t, "commands", model.Snapshot().ModalTitle)
}
