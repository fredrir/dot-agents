package app_test

// Regression tests for the focused-dialog contract: a declined key, paste,
// wheel or click never reaches the composer, the app key handler or the
// transcript behind the dialog.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func fixModalScenario(t *testing.T, title string) e2eDialogScenario {
	t.Helper()
	for _, scenario := range e2eDialogScenarios(t) {
		if scenario.title == title {
			return scenario
		}
	}
	t.Fatalf("dialog scenario %q not found", title)
	return e2eDialogScenario{}
}

func TestFixModalRealDialogsNeverLeakDeclinedKeys(t *testing.T) {
	for _, title := range []string{"Agents", "Sessions", "Permission needed", "Rewind"} {
		t.Run(title, func(t *testing.T) {
			scenario := fixModalScenario(t, title)
			h := e2eNew(t, scenario.opts)
			if scenario.needsEmpty {
				// Prefix keys and approvals need an empty composer to open;
				// plant the draft once the dialog owns focus.
				scenario.open(h)
				h.RequireModal(scenario.title)
				h.Model.SetComposer("draft")
			} else {
				h.Model.SetComposer("draft")
				scenario.open(h)
			}
			h.RequireModal(scenario.title)
			h.Model.View()

			for _, key := range []string{"backspace", "ctrl+w", "ctrl+u", "left"} {
				h.Key(key)
				require.Equal(t, "draft", h.Model.Composer(), "%s leaked %s to the composer", title, key)
				require.Equal(t, 1, h.Model.ModalDepth(), "%s closed on %s", title, key)
			}

			h.Key("esc")
			require.Equal(t, "draft", h.Model.Composer(), "%s leaked esc to the composer", title)
			for range 4 {
				if h.Model.ModalDepth() == 0 {
					break
				}
				h.Key("esc")
			}
			require.Equal(t, 0, h.Model.ModalDepth(), "%s did not close", title)

			h.Key("q")
			require.Equal(t, "draftq", h.Model.Composer(), "%s did not restore composer focus", title)
		})
	}
}

func TestFixModalDeclinedEscapeDoesNotReturnToLead(t *testing.T) {
	model := b3NewModel(t, app.Deps{})
	b3Size(t, model, 120, 28)
	model.FeatureTeam(b3TeamUpdate(
		b3AgentView("lead", 0, "idle"),
		b3AgentView("helper", 1, "idle"),
	))
	_ = b3Press(model, 'g', tea.ModCtrl)
	_ = b3Press(model, 'j', 0)
	_ = b3Key(model, tea.KeyEnter, "", 0)
	require.Equal(t, "helper", model.ViewedAgent())
	model.SetComposer("draft")

	declining := &recordModal{
		lines: []string{"one", "two"},
		onInput: func(tea.Msg) (overlay.Event, bool) {
			return overlay.Event{}, false
		},
	}
	model.PushModal(declining)
	model.View()

	for _, msg := range []tea.KeyPressMsg{
		{Code: tea.KeyBackspace},
		{Code: 'w', Mod: tea.ModCtrl},
		{Code: 'u', Mod: tea.ModCtrl},
		{Code: tea.KeyLeft},
		{Code: tea.KeyEscape},
	} {
		_, _ = model.Update(msg)
		require.Equal(t, "draft", model.Composer(), "%s leaked to the composer", msg.String())
		require.Equal(t, "helper", model.ViewedAgent(), "%s reached escape/returnToLead", msg.String())
		require.Equal(t, 1, model.ModalDepth(), "%s closed the declining dialog", msg.String())
	}
	model.PopModal()
	_, _ = model.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	require.Equal(t, "draftq", model.Composer())
	require.Equal(t, "helper", model.ViewedAgent())
}

func TestFixModalDeclinedCtrlDStillQuits(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.SetComposer("draft")
	model.PushModal(&recordModal{
		lines: []string{"one"},
		onInput: func(tea.Msg) (overlay.Event, bool) {
			return overlay.Event{}, false
		},
	})
	model.View()

	_, cmd := model.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	require.NotNil(t, cmd, "ctrl+d is the only declined global key")
	require.Equal(t, "draft", model.Composer(), "quitting must not edit the composer")
	_, closeCmd := model.Update(cmd())
	require.NotNil(t, closeCmd)
	require.IsType(t, tea.QuitMsg{}, closeCmd())
}

func TestFixModalDeclinedWheelDoesNotScrollTranscript(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 80, 20)
	for i := range 40 {
		model.AppendBlock(&transcript.Prose{Text: "block " + string(rune('a'+i%26))})
	}
	model.Viewport().Scroll(-1000)
	model.View()
	before, beforeLine := model.Viewport().Top()
	require.NotNil(t, before)

	model.PushModal(&recordModal{
		lines: []string{"one", "two", "three"},
		onInput: func(tea.Msg) (overlay.Event, bool) {
			return overlay.Event{}, false
		},
	})
	model.View()
	content := model.Snapshot().ModalContent
	_, _ = model.Update(tea.MouseWheelMsg{
		X: content.Min.X + 1, Y: content.Min.Y + 1, Button: tea.MouseWheelDown,
	})
	model.View()
	after, afterLine := model.Viewport().Top()
	require.Same(t, before, after, "declined wheel scrolled the transcript")
	require.Equal(t, beforeLine, afterLine)
}

func TestFixModalDeclinedClickDoesNotToggleTranscript(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 80, 20)
	tool := &transcript.Tool{Name: "bash", Label: "ls", Output: "one\ntwo"}
	model.AppendBlock(tool)
	model.View()
	body := model.Layout().Body
	row := -1
	for y := range body.Dy() {
		if model.Viewport().At(y) == tool {
			row = y
			break
		}
	}
	require.GreaterOrEqual(t, row, 0, "tool block is visible")

	model.PushModal(&recordModal{
		lines: []string{"one", "two"},
		onInput: func(tea.Msg) (overlay.Event, bool) {
			return overlay.Event{}, false
		},
	})
	model.View()
	_, _ = model.Update(tea.MouseClickMsg{
		X: body.Min.X + 2, Y: body.Min.Y + row, Button: tea.MouseLeft,
	})
	require.Nil(t, tool.Open, "declined click toggled the transcript block behind the dialog")
}
