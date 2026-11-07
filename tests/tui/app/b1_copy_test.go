package app_test

// B1 tests for copying the selected block and the last assistant reply.

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// b1Clipboard runs a copy command graph and returns the clipboard payload
// without touching the terminal (tea.SetClipboard only returns a message).
func b1Clipboard(t *testing.T, cmd tea.Cmd) (string, bool) {
	t.Helper()
	if cmd == nil {
		return "", false
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, inner := range batch {
			if text, ok := b1Clipboard(t, inner); ok {
				return text, true
			}
		}
		return "", false
	}
	if typ := reflect.TypeOf(msg); typ != nil && typ.Name() == "setClipboardMsg" {
		return fmt.Sprint(msg), true
	}
	return "", false
}

func TestB1CopySelectedBlock(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	user := &transcript.User{Text: "selected note"}
	model.AppendBlock(user)
	model.AppendBlock(&transcript.Prose{Text: "fallback answer\n\nsecond paragraph"})
	model.View()

	model.Viewport().Select(user)
	cmd := b1Press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift})
	require.NotNil(t, cmd)
	text, ok := b1Clipboard(t, cmd)
	require.True(t, ok, "copy returns a clipboard command")
	require.Contains(t, text, "selected note")
	require.NotContains(t, text, "fallback answer")
	require.NotContains(t, text, "\x1b", "ANSI styling is stripped")
	require.False(t, strings.HasSuffix(text, "\n"), "trailing blank lines are trimmed")

	b1Drain(model, cmd)
	require.Contains(t, b1View(model), "copied 1 line")
}

func TestB1CopyFallsBackToLastAssistantProse(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 30)
	model.AppendBlock(&transcript.Prose{Text: "older answer"})
	model.AppendBlock(&transcript.User{Text: "a question"})
	model.AppendBlock(&transcript.Prose{Text: "newest answer"})
	model.View()

	cmd := b1Press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift})
	require.NotNil(t, cmd)
	text, ok := b1Clipboard(t, cmd)
	require.True(t, ok)
	require.Contains(t, text, "newest answer")
	require.NotContains(t, text, "older answer")
	require.NotContains(t, text, "a question")
}

func TestB1CopyNothingToasts(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	cmd := b1Press(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift})
	require.NotNil(t, cmd)
	b1Drain(model, cmd)
	require.Contains(t, b1View(model), "nothing to copy")
}

func TestB1CopyCommandReturnsClipboardCommand(t *testing.T) {
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 100, 24)
	model.AppendBlock(&transcript.Prose{Text: "answer body"})
	model.SetComposer("/copy")
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)
	text, ok := b1Clipboard(t, cmd)
	require.True(t, ok)
	require.Contains(t, text, "answer body")
}
