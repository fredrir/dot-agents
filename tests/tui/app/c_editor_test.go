package app_test

// Phase C external editor tests.

import (
	"errors"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestCEditorApplyUpdatesComposerAndDraft(t *testing.T) {
	t.Setenv("EDITOR", "/bin/true")
	home := t.TempDir()
	model := cNewModel(t, app.Deps{Layout: paths.Layout{Home: home}})
	model.SetComposer("before edit")

	require.NotNil(t, model.OpenEditor())
	path := model.EditorTempPath()
	require.NotEmpty(t, path)
	require.FileExists(t, path)
	require.NoError(t, os.WriteFile(path, []byte("after edit\nsecond line\n"), 0o600))

	_, _ = model.Update(app.EditorFinishedMsg{Text: "after edit\nsecond line\n"})
	require.Contains(t, model.Composer(), "after edit")
	require.Contains(t, model.Composer(), "second line")
	require.NoFileExists(t, path, "applying the editor removes the temp file")
	require.FileExists(t, cDraftFile(home, "lead"), "apply persists the draft")
}

func TestCEditorFailureKeepsComposerAndReports(t *testing.T) {
	t.Setenv("EDITOR", "/bin/true")
	model := cNewModel(t, app.Deps{})
	model.SetComposer("unchanged")
	require.NotNil(t, model.OpenEditor())
	path := model.EditorTempPath()

	_, _ = model.Update(app.EditorFinishedMsg{Err: errors.New("editor exploded")})
	require.Equal(t, "unchanged", model.Composer())
	require.NoFileExists(t, path)
	found := false
	for _, issue := range model.Issues() {
		if issue.Text == "external editor failed" {
			found = true
		}
	}
	require.True(t, found, "an editor failure is visible")
}

func TestCEditorActionUsesKeymapAndTempFile(t *testing.T) {
	t.Setenv("EDITOR", "/bin/true")
	model := cNewModel(t, app.Deps{})
	model.SetComposer("compose me")
	cmd := cKey(model, 'v', tea.ModAlt)
	_ = cmd
	require.NotEmpty(t, model.EditorTempPath())
	model.Update(app.EditorFinishedMsg{Text: "compose me"})
}
