package app_test

// Phase C file-path completion hint tests.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/app"
)

func cCompletionModel(t *testing.T) *app.Model {
	t.Helper()
	cwd := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(cwd, "assets"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cwd, "alpha.go"), []byte("package alpha"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cwd, "alpine.go"), []byte("package alpine"), 0o600))
	model := cNewModel(t, app.Deps{Cwd: cwd})
	cSize(t, model, 100, 30)
	return model
}

func TestCCompletionHintShowsSelectedCandidates(t *testing.T) {
	model := cCompletionModel(t)
	model.SetComposer("@a")
	cKey(model, tea.KeyTab, 0)
	require.True(t, model.CompletionActive())
	require.Contains(t, model.CompletionCandidates(), "alpha.go")
	require.Contains(t, model.CompletionCandidates(), "assets/")

	view := cView(model)
	require.Contains(t, view, "tab")
	require.Contains(t, view, "alpha.go")
	require.Contains(t, view, "assets/", "directories carry a marker")
}

func TestCCompletionEscClosesBeforeAnythingElse(t *testing.T) {
	model := cCompletionModel(t)
	model.SetComposer("@a")
	cKey(model, tea.KeyTab, 0)
	require.True(t, model.CompletionActive())
	composer := model.Composer()

	require.Nil(t, cKey(model, tea.KeyEscape, 0))
	require.False(t, model.CompletionActive(), "esc closes completion first")
	require.Equal(t, composer, model.Composer())
	require.Equal(t, 0, model.ModalDepth())

	cType(t, model, "x")
	require.Equal(t, composer+"x", model.Composer(), "focus stays in the composer")
}

func TestCCompletionFitsShortAndNarrowTerminals(t *testing.T) {
	for _, size := range []struct{ width, height int }{{40, 9}, {24, 8}} {
		model := cCompletionModel(t)
		cSize(t, model, size.width, size.height)
		model.SetComposer("@a")
		cKey(model, tea.KeyTab, 0)
		require.True(t, model.CompletionActive())

		lines := strings.Split(strings.TrimRight(cView(model), "\n"), "\n")
		require.Len(t, lines, size.height)
		for _, line := range lines {
			require.LessOrEqual(t, len([]rune(line)), size.width)
		}
		require.Contains(t, cView(model), "tab", "the hint moves to the top rule when activity is hidden")
	}
}
