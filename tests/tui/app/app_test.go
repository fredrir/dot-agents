package app_test

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/app"
)

func TestMissingConfigOpensWithoutAModelAndCanQuit(t *testing.T) {
	cwd := t.TempDir()
	file, err := config.Load(filepath.Join(cwd, "settings.json"))
	require.NoError(t, err)
	model := app.New(t.Context(), app.Deps{
		Catalog: models.New(file, nil), Cwd: cwd, Layout: paths.Layout{Home: t.TempDir()},
	})
	init := model.Init()
	if batch, ok := init().(tea.BatchMsg); ok {
		for _, command := range batch {
			_, _ = model.Update(command())
		}
	}
	_, _ = model.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	view := model.View().Content
	require.Contains(t, view, "No model configured")
	require.NotContains(t, view, "starting")

	_, closeCmd := model.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	require.NotNil(t, closeCmd)
	_, quitCmd := model.Update(closeCmd())
	require.NotNil(t, quitCmd)
	require.IsType(t, tea.QuitMsg{}, quitCmd())
	model.Shutdown(t.Context())
}
