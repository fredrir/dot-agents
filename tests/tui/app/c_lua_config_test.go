package app_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

const luaAppConfig = `return {
  model = "p/m",
  providers = {
    p = {
      api = "openai-responses",
      baseUrl = "https://llm.example.test/v1",
      apiKey = "$P_KEY",
      models = { { id = "m", name = "Model" } },
    },
  },
  display = { theme = "light", width = 100, compact = true },
  keys = { send = { "alt+enter" } },
  subagents = { mystery = 1 },
}`

func requireLuaApp(t *testing.T) {
	t.Helper()
	if _, err := luaconfig.Interpreter(); err != nil {
		t.Skipf("Lua 5.5 unavailable: %v", err)
	}
}

func luaAppSource(t *testing.T) (configsource.Source, string) {
	t.Helper()
	requireLuaApp(t)
	path := filepath.Join(t.TempDir(), "init.lua")
	require.NoError(t, os.WriteFile(path, []byte(luaAppConfig), 0o600))
	source, err := configsource.Load(path)
	require.NoError(t, err)
	return source, path
}

func luaAppDeps(t *testing.T, source configsource.Source, path string) app.Deps {
	t.Helper()
	merged := configsource.MergeDisplay(prefs.Defaults(), source.Display, nil, source.Keys)
	return app.Deps{
		Catalog:        models.New(source.File, nil),
		ConfigPath:     path,
		ConfigFormat:   string(source.Format),
		ConfigWarnings: source.Warnings,
		Prefs:          &merged,
	}
}

func TestCLuaConfigStatusAndMergedDisplay(t *testing.T) {
	source, path := luaAppSource(t)
	model := b2NewModel(t, luaAppDeps(t, source, path))
	b2Size(t, model, 100, 30)

	status := model.WelcomeStatus()
	require.True(t, status.Configured)
	require.Equal(t, path, status.ConfigPath)
	require.Equal(t, "Model", status.Model)

	// The empty screen keeps only the state and the action; the config path
	// lives in the setup wizard instead of the welcome body. The warning banner
	// may still name the file, so this checks the body region only.
	view := b2PlainView(model)
	area := model.Layout().Body
	rows := strings.Split(view, "\n")
	body := strings.Join(rows[area.Min.Y:min(area.Max.Y, len(rows))], "\n")
	require.Contains(t, body, "opening session")
	require.NotContains(t, body, path, "the welcome screen does not print the config path")
	require.False(t, model.Snapshot().ThemeDark, "Lua display theme is applied")
	require.True(t, model.Snapshot().Compact)
	require.Equal(t, "alt+enter", model.KeyHint(keymap.Send), "Lua keys override the default map")

	model.SetComposer("/setup")
	b2Send(t, model, "enter")
	require.Contains(t, b2PlainView(model), path, "the setup wizard names the config file")
	b2Send(t, model, "esc")

	// Non-fatal subagents warnings are persistent issues, not a load error.
	require.Empty(t, model.WelcomeStatus().Problem)
	var warning bool
	for _, issue := range model.Issues() {
		if strings.Contains(issue.Text, "configuration warning") && strings.Contains(issue.Detail, "subagents/mystery") {
			warning = true
		}
	}
	require.True(t, warning)
}

func TestCLuaConfigLoadErrorIsShownInTUI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	model := b2NewModel(t, app.Deps{
		Catalog:      emptyCatalog(),
		ConfigPath:   path,
		ConfigFormat: "lua",
		ConfigErr:    errors.New(path + ":1: '}' expected"),
	})
	b2Size(t, model, 100, 30)

	require.Contains(t, model.WelcomeStatus().Problem, "'}' expected")
	require.Contains(t, b2PlainView(model), "configuration could not be loaded")
	require.NotEmpty(t, model.Issues(), "the load error is a persistent issue")
	require.Contains(t, model.Issues()[0].Detail, "'}' expected", "the banner keeps the error detail")
}

func TestCLuaConfigOnboardingSaveIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	model := b2NewModel(t, app.Deps{
		Catalog: emptyCatalog(), ConfigPath: path, ConfigFormat: "lua",
	})
	b2Size(t, model, 100, 30)

	b2Send(t, model, "ctrl+,")
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	b2FillOnboarding(t, model, b2ModelServer(t).URL+"/v1")
	b2Send(t, model, "enter")

	require.Equal(t, 1, model.ModalDepth(), "the wizard stays open")
	require.Equal(t, "Model setup", model.Snapshot().ModalTitle)
	require.NoFileExists(t, path, "the wizard never writes JSON to init.lua")

	var found bool
	for _, issue := range model.Issues() {
		if strings.Contains(issue.Text, "configuration is Lua 5.5") && strings.Contains(issue.Text, path) {
			found = true
			require.Contains(t, issue.Detail, "config init")
		}
	}
	require.True(t, found, "a Lua save refusal explains how to create the file")
	require.NotContains(t, b2PlainView(model), "model configured")
}

func TestCLuaConfigOnboardingDoesNotOverwriteExistingLua(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	original := "return { model = \"p/m\", providers = {} }\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	model := b2NewModel(t, app.Deps{
		Catalog: emptyCatalog(), ConfigPath: path, ConfigFormat: "lua",
	})
	b2Size(t, model, 100, 30)
	b2Send(t, model, "ctrl+,")
	b2FillOnboarding(t, model, b2ModelServer(t).URL+"/v1")
	b2Send(t, model, "enter")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, string(raw))
	require.Equal(t, 1, model.ModalDepth())

	var found bool
	for _, issue := range model.Issues() {
		if strings.Contains(issue.Text, "configuration is Lua 5.5") {
			found = true
			require.Contains(t, issue.Detail, "$EDITOR")
		}
	}
	require.True(t, found)
}
