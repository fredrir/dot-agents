package app_test

// B1 tests for the searchable prompt history picker.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
)

func b1HistoryModel(t *testing.T, entries ...string) *app.Model {
	t.Helper()
	model := b1NewModel(t, app.Deps{})
	b1Size(t, model, 120, 30)
	for _, entry := range entries {
		model.Remember(entry)
	}
	model.View()
	return model
}

func TestB1HistoryFiltersAndInsertsWithoutSending(t *testing.T) {
	model := b1HistoryModel(t, "first prompt", "second prompt", "third prompt")
	model.SetComposer("existing draft")

	require.Nil(t, b1Press(model, b1Ctrl('r')))
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "history", model.Snapshot().ModalTitle)
	view := b1View(model)
	require.Contains(t, view, "third prompt", "newest prompt is listed first")
	require.Contains(t, view, "1/3")

	b1Type(t, model, "sec")
	view = b1View(model)
	require.Contains(t, view, "second prompt")
	require.NotContains(t, view, "third prompt")
	require.Contains(t, view, "1/1")
	require.Contains(t, view, "enter insert")
	require.Contains(t, view, "esc restore draft")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "second prompt", model.Composer())
	require.Empty(t, model.Queue(), "enter inserts without sending")
}

func TestB1HistoryNavigationWrapsAndRestoresDraft(t *testing.T) {
	model := b1HistoryModel(t, "first prompt", "second prompt", "third prompt")
	model.SetComposer("draft text")
	b1Press(model, b1Ctrl('r'))

	// Newest first: third, second, first. Down moves to the older prompt.
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "second prompt", model.Composer())

	// Esc restores the draft that was in the composer when the picker opened.
	model.SetComposer("draft text")
	b1Press(model, b1Ctrl('r'))
	b1Type(t, model, "irrelevant")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "draft text", model.Composer(), "esc restores the original draft")

	// Input focus returns to the composer.
	b1Type(t, model, "!")
	require.Equal(t, "draft text!", model.Composer())
}

func TestB1HistoryEmptyState(t *testing.T) {
	model := b1HistoryModel(t)
	model.SetComposer("draft")
	b1Press(model, b1Ctrl('r'))
	require.Contains(t, b1View(model), "no prompt history yet")
	require.Contains(t, b1View(model), "esc close")

	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth(), "enter does nothing without a history entry")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "draft", model.Composer())
}

func TestB1HistoryFlattensMultilinePrompts(t *testing.T) {
	model := b1HistoryModel(t, "first line\nsecond line")
	b1Press(model, b1Ctrl('r'))
	require.Contains(t, b1View(model), "first line second line")
}

func TestB1HistoryCommandOpensPicker(t *testing.T) {
	model := b1HistoryModel(t, "a prompt")
	model.SetComposer("/history")
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, model.ModalDepth())
	require.Equal(t, "history", model.Snapshot().ModalTitle)
}
