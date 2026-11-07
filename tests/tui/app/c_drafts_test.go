package app_test

// Phase C draft persistence tests.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

// cDraftFile mirrors input's injective draft file name: a readable prefix
// plus a short hash of the full recipient key.
func cDraftFile(home, key string) string {
	prefix := strings.TrimLeft(key, ".")
	if prefix == "" {
		prefix = "draft"
	}
	for _, pattern := range []string{prefix + "-*.json", prefix + ".json"} {
		matches, err := filepath.Glob(filepath.Join(home, "drafts", pattern))
		if err == nil && len(matches) > 0 {
			return matches[0]
		}
	}
	return filepath.Join(home, "drafts", prefix+".json")
}

func TestCDraftsPersistPerRecipientAcrossRestart(t *testing.T) {
	home := t.TempDir()
	model := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	model.SetComposer("root draft")

	model.SetRecipient("helper")
	require.Empty(t, model.Composer())
	model.SetComposer("helper draft")
	model.SetRecipient("lead")
	require.Equal(t, "root draft", model.Composer(), "switching back restores the root draft")

	model.SetRecipient("helper")
	require.Equal(t, "helper draft", model.Composer(), "the child draft is preserved")

	require.FileExists(t, cDraftFile(home, "lead"))
	require.FileExists(t, cDraftFile(home, "helper"))

	restarted := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	require.Equal(t, "root draft", restarted.Composer(), "startup loads the current recipient draft")
	restarted.SetRecipient("helper")
	require.Equal(t, "helper draft", restarted.Composer(), "the child draft survives a restart")
}

func TestCDraftDebounceDoesNotWritePerKeystroke(t *testing.T) {
	home := t.TempDir()
	model := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	cmd := cType(t, model, "abc")
	require.NoFileExists(t, cDraftFile(home, "lead"), "typing must not write a draft file")

	// The returned command batch contains the 600ms debounce tick; running it
	// and the save command it schedules is the exact production path.
	cApply(t, model, cExecTree(cmd))
	require.FileExists(t, cDraftFile(home, "lead"), "the debounce writes the draft")

	data, err := os.ReadFile(cDraftFile(home, "lead"))
	require.NoError(t, err)
	require.Contains(t, string(data), `"abc"`)
	require.Equal(t, "abc", model.Composer(), "the debounce does not alter the composer")
}

func TestCDraftClearsOnlyAfterSubmit(t *testing.T) {
	home := t.TempDir()
	model, fake := cBoundModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	model.SetComposer("send me")
	// Force a synchronous persist without submitting.
	model.SetRecipient("helper")
	model.SetRecipient("lead")
	require.FileExists(t, cDraftFile(home, "lead"))

	cmd := cEnter(t, model)
	require.Equal(t, []string{"send me"}, cQueuedTexts(t, fake))
	cApply(t, model, cExecTree(cmd))
	require.NoFileExists(t, cDraftFile(home, "lead"), "successful submit removes the draft")
	require.Empty(t, model.Drafts()["lead"])
}

func TestCDraftSurvivesCloseWithoutClobbering(t *testing.T) {
	home := t.TempDir()
	model := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	model.SetComposer("keep me")
	model.SetRecipient("helper")
	require.Empty(t, model.Composer())

	// Returning to root loads the draft and an empty composer never overwrites it.
	model.SetRecipient("lead")
	require.Equal(t, "keep me", model.Composer())
	model.SetRecipient("helper")
	model.SetRecipient("lead")
	require.Equal(t, "keep me", model.Composer())
	require.FileExists(t, cDraftFile(home, "lead"))

	_, quit := model.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	require.NotNil(t, quit)
	_, done := model.Update(quit())
	require.IsType(t, tea.QuitMsg{}, done())

	restarted := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	require.Equal(t, "keep me", restarted.Composer(), "quit saves the current recipient draft")
}
