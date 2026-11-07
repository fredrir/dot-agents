package app_test

// App polish: display toggles reached from the keyboard persist, and the
// settings panel only claims "saved" after the asynchronous write finished.

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestFixAppDisplayTogglesPersist(t *testing.T) {
	home := t.TempDir()
	deps := app.Deps{Layout: paths.Layout{Home: home}}

	model := b1NewModel(t, deps)
	thinking := model.Display().Thinking
	cApply(t, model, cExecTree(cKey(model, 't', tea.ModCtrl)))
	require.Equal(t, !thinking, model.Display().Thinking, "ctrl+t flips thinking blocks")
	_, err := os.Stat(filepath.Join(home, "display.json"))
	require.NoError(t, err, "the toggle wrote display preferences")

	model = b1NewModel(t, deps)
	tools := model.Display().Tools
	cApply(t, model, cExecTree(cKey(model, 'o', tea.ModCtrl)))
	require.Equal(t, !tools, model.Display().Tools, "ctrl+o flips tool output")

	restarted := b1NewModel(t, deps)
	require.Equal(t, !thinking, restarted.Display().Thinking, "thinking survives a restart")
	require.Equal(t, !tools, restarted.Display().Tools, "tools survive a restart")
}

func TestFixAppSettingsShowsSavingThenSaved(t *testing.T) {
	home := t.TempDir()
	model := b1NewModel(t, app.Deps{
		Layout:  paths.Layout{Home: home},
		Catalog: modelCatalog(),
		Model:   "p/m",
	})
	b1Size(t, model, 100, 30)
	b1Press(model, tea.KeyPressMsg{Code: ',', Mod: tea.ModCtrl})
	require.Equal(t, "Settings", model.Snapshot().ModalTitle)

	// Row 0 is the theme; right cycles it and starts an async save.
	cmd := b1Press(model, tea.KeyPressMsg{Code: tea.KeyRight})
	model.View()
	require.Contains(t, b1View(model), "saving…", "the panel reports the write in progress")
	require.NotContains(t, b1View(model), "✓ saved", "it must not claim success early")

	b1Drain(model, cmd)
	model.View()
	require.Contains(t, b1View(model), "✓ saved", "the panel confirms after prefsSavedMsg")
	require.NotContains(t, b1View(model), "saving…")
}
