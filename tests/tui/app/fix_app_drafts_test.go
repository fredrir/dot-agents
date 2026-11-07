package app_test

// App polish: opening a session must not write the current recipient's draft
// under the root recipient, and a prompt-history insertion must not throw the
// composer draft away.

import (
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

// TestFixAppSessionOpenKeepsChildAndRootDrafts opens a session while a child
// recipient owns the composer. The child's text must stay a child draft and the
// root draft must not change.
func TestFixAppSessionOpenKeepsChildAndRootDrafts(t *testing.T) {
	home := t.TempDir()
	model := cNewModel(t, app.Deps{
		Layout:  paths.Layout{Home: home},
		Catalog: modelCatalog(),
		Model:   "p/m",
	})
	model.SetComposer("root draft")
	model.SetRecipient("helper")
	model.SetComposer("helper draft")

	// Init runs open() synchronously; the returned session command is never
	// executed, so no kernel starts.
	_ = model.Init()

	require.Equal(t, "lead", model.Recipient())
	require.Equal(t, "root draft", model.Composer(),
		"opening a session switches the composer to the root draft")
	drafts := model.Drafts()
	require.Equal(t, "helper draft", drafts["helper"], "the child draft is preserved")
	require.Equal(t, "root draft", drafts["lead"], "the root draft is untouched")

	rootData, err := os.ReadFile(cDraftFile(home, "lead"))
	require.NoError(t, err)
	require.Contains(t, string(rootData), "root draft")
	require.NotContains(t, string(rootData), "helper draft",
		"a child draft must never be written under the root recipient")
	helperData, err := os.ReadFile(cDraftFile(home, "helper"))
	require.NoError(t, err)
	require.Contains(t, string(helperData), "helper draft")
}

// TestFixAppHistoryInsertKeepsDraft covers ctrl+r + enter: the inserted prompt
// replaces the composer, and the draft it replaced must survive a quit and a
// restart, not just the same-open esc.
func TestFixAppHistoryInsertKeepsDraft(t *testing.T) {
	home := t.TempDir()
	model := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	model.Remember("earlier prompt")
	model.SetComposer("my draft")

	b1Press(model, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	require.Equal(t, 1, model.ModalDepth(), "ctrl+r opens prompt history")
	b1Press(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, model.ModalDepth())
	require.Equal(t, "earlier prompt", model.Composer(), "enter inserts the prompt")

	// The replaced draft is already on disk, so even a crash keeps it.
	data, err := os.ReadFile(cDraftFile(home, "lead"))
	require.NoError(t, err)
	require.Contains(t, string(data), "my draft")

	// Quitting with the inserted prompt still unsent keeps the draft.
	_, quit := model.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	require.NotNil(t, quit)
	_, done := model.Update(quit())
	require.IsType(t, tea.QuitMsg{}, done())

	restarted := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	require.Equal(t, "my draft", restarted.Composer(),
		"the pre-insert draft is recoverable after restart")
}
