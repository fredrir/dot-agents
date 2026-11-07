package configsource_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

const validJSON = `{
  "model": "p/m",
  "thinking": "high",
  "providers": {
    "p": {
      "api": "openai-responses",
      "baseUrl": "https://llm.example.test/v1",
      "apiKey": "$P_KEY",
      "models": [{ "id": "m", "name": "Model", "contextWindow": 1000 }]
    }
  }
}`

const validLua = `return {
  model = "p/m",
  thinking = "high",
  providers = {
    p = {
      api = "openai-responses",
      baseUrl = "https://llm.example.test/v1",
      apiKey = "$P_KEY",
      models = { { id = "m" } },
    },
  },
  display = { theme = "dark", width = 120, compact = true },
  keys = { send = { "ctrl+enter" }, help = { "h" } },
}`

func requireLua(t *testing.T) {
	t.Helper()
	if _, err := luaconfig.Interpreter(); err != nil {
		t.Skipf("Lua 5.5 unavailable: %v", err)
	}
}

func write(t *testing.T, path, body string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// isolate points default resolution at a fresh empty directory.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(config.EnvConfig, "")
	t.Setenv("HOME", filepath.Join(dir, "home"))
	return filepath.Join(dir, "dot-agents")
}

func TestResolvePrefersInitLuaOverSettingsJSON(t *testing.T) {
	dir := isolate(t)
	settings := write(t, filepath.Join(dir, "settings.json"), validJSON)

	path, format, err := configsource.Resolve("")
	require.NoError(t, err)
	require.Equal(t, settings, path)
	require.Equal(t, configsource.FormatJSON, format)

	lua := write(t, filepath.Join(dir, "init.lua"), validLua)
	path, format, err = configsource.Resolve("")
	require.NoError(t, err)
	require.Equal(t, lua, path)
	require.Equal(t, configsource.FormatLua, format)
}

func TestExplicitAndEnvOverrideDefault(t *testing.T) {
	dir := isolate(t)
	write(t, filepath.Join(dir, "init.lua"), validLua)
	explicit := filepath.Join(t.TempDir(), "custom.json")
	write(t, explicit, validJSON)

	path, format, err := configsource.Resolve(explicit)
	require.NoError(t, err)
	require.Equal(t, explicit, path)
	require.Equal(t, configsource.FormatJSON, format)

	t.Setenv(config.EnvConfig, explicit)
	path, format, err = configsource.Resolve("")
	require.NoError(t, err)
	require.Equal(t, explicit, path)
	require.Equal(t, configsource.FormatJSON, format)

	// The argument wins over the environment.
	path, format, err = configsource.Resolve(filepath.Join(dir, "init.lua"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "init.lua"), path)
	require.Equal(t, configsource.FormatLua, format)
}

func TestMissingDefaultSettingsJSON(t *testing.T) {
	dir := isolate(t)
	path, format, err := configsource.Resolve("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "settings.json"), path)
	require.Equal(t, configsource.FormatJSON, format)

	source, err := configsource.Load("")
	require.NoError(t, err)
	require.True(t, source.Missing)
	require.Equal(t, path, source.Path)
	require.Equal(t, configsource.FormatJSON, source.Format)
	require.Empty(t, source.File.Providers)
	require.Nil(t, source.Display)
	require.Nil(t, source.Keys)
	require.NoFileExists(t, path)
}

func TestMissingExplicitIsAnError(t *testing.T) {
	isolate(t)
	missing := filepath.Join(t.TempDir(), "nope.lua")
	_, err := configsource.Load(missing)
	require.ErrorContains(t, err, missing)
	require.ErrorContains(t, err, "not found")

	t.Setenv(config.EnvConfig, missing)
	_, err = configsource.Load("")
	require.ErrorContains(t, err, missing)
}

func TestLoadJSON(t *testing.T) {
	dir := isolate(t)
	path := write(t, filepath.Join(dir, "settings.json"), validJSON)

	source, err := configsource.Load("")
	require.NoError(t, err)
	require.Equal(t, path, source.Path)
	require.Equal(t, configsource.FormatJSON, source.Format)
	require.False(t, source.Missing)
	require.Equal(t, "p/m", source.File.Model)
	require.Equal(t, "https://llm.example.test/v1", source.File.Providers["p"].BaseURL)
	require.Nil(t, source.Display)
	require.Nil(t, source.Keys)
	require.Empty(t, source.Warnings)
}

func TestLoadJSONWarnings(t *testing.T) {
	dir := isolate(t)
	write(t, filepath.Join(dir, "settings.json"), `{
	  "model": "p/m",
	  "providers": {"p": {"api": "openai-completions", "baseUrl": "https://x", "models": [{"id": "m"}]}},
	  "subagents": {"concurrency": 999, "mystery": 1}
	}`)

	source, err := configsource.Load("")
	require.NoError(t, err)
	require.Len(t, source.Warnings, 2)
	require.Contains(t, source.Warnings, "subagents/concurrency must be from 1 through 64")
	require.Contains(t, source.Warnings, "subagents/mystery unknown")
}

func TestLoadExplicitExtensionlessSniffsLua(t *testing.T) {
	requireLua(t)
	isolate(t)
	path := write(t, filepath.Join(t.TempDir(), "config"), validLua)

	_, format, err := configsource.Resolve(path)
	require.NoError(t, err)
	require.Equal(t, configsource.FormatLua, format)

	source, err := configsource.Load(path)
	require.NoError(t, err)
	require.Equal(t, configsource.FormatLua, source.Format)
	require.Equal(t, "p/m", source.File.Model)
}

func TestLoadLuaDisplayKeysAndWarnings(t *testing.T) {
	requireLua(t)
	dir := isolate(t)
	path := write(t, filepath.Join(dir, "init.lua"), `return {
	  model = "p/m",
	  providers = { p = { api = "openai-responses", baseUrl = "https://x", models = { { id = "m" } } } },
	  display = { theme = "DARK", width = 5, compact = true },
	  keys = { send = { "ctrl+enter" } },
	  subagents = { mystery = 1 },
	}`)

	source, err := configsource.Load("")
	require.NoError(t, err)
	require.Equal(t, path, source.Path)
	require.Equal(t, configsource.FormatLua, source.Format)
	require.NotNil(t, source.Display)
	require.Equal(t, prefs.ThemeDark, source.Display.Theme)
	require.Equal(t, prefs.MinWidth, source.Display.Width)
	require.True(t, source.Display.Compact)
	require.Equal(t, []string{"ctrl+enter"}, source.Keys["send"])
	require.NotEmpty(t, source.Warnings)
	require.Contains(t, source.Warnings[0], "subagents/mystery unknown")
}

func TestInvalidLuaThemeAndKeyAreSurfaced(t *testing.T) {
	requireLua(t)
	for _, test := range []struct {
		name   string
		extra  string
		expect string
	}{
		{"theme", `display = { theme = "neon" }`, "theme"},
		{"key action", `keys = { ["not-an-action"] = { "x" } }`, "unknown action"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := isolate(t)
			write(t, filepath.Join(dir, "init.lua"), `return {
			  model = "p/m",
			  providers = { p = { api = "openai-responses", baseUrl = "https://x", models = { { id = "m" } } } },
			  `+test.extra+`,
			}`)
			_, err := configsource.Load("")
			require.ErrorContains(t, err, test.expect)
		})
	}
}

func TestLoadErrorKeepsPathAndFormat(t *testing.T) {
	requireLua(t)
	isolate(t)
	path := filepath.Join(t.TempDir(), "broken.lua")
	write(t, path, `return {model = `)
	source, err := configsource.Load(path)
	// Syntax errors need no interpreter.
	require.Error(t, err)
	require.Equal(t, path, source.Path)
	require.Equal(t, configsource.FormatLua, source.Format)
}

func TestMergeDisplayPrecedence(t *testing.T) {
	base := prefs.Defaults()

	require.Equal(t, base, configsource.MergeDisplay(base, nil, nil, nil))

	lua := prefs.Display{Theme: prefs.ThemeDark, Width: 5, Compact: true, Notifications: false}
	merged := configsource.MergeDisplay(base, &lua, nil, nil)
	require.Equal(t, prefs.ThemeDark, merged.Theme)
	require.Equal(t, prefs.MinWidth, merged.Width)
	require.True(t, merged.Compact)
	require.False(t, merged.Notifications)

	// display.json is runtime state and replaces the Lua display wholesale.
	saved := prefs.Display{Theme: prefs.ThemeLight, Width: 140, ReducedMotion: true}
	merged = configsource.MergeDisplay(base, &lua, &saved, nil)
	require.Equal(t, prefs.ThemeLight, merged.Theme)
	require.Equal(t, 140, merged.Width)
	require.False(t, merged.Compact)
	require.True(t, merged.ReducedMotion)

	// A nil Lua display keeps the saved display.
	merged = configsource.MergeDisplay(base, nil, &saved, nil)
	require.Equal(t, prefs.ThemeLight, merged.Theme)
	require.True(t, merged.ReducedMotion)
}

func TestMergeDisplayKeys(t *testing.T) {
	base := prefs.Defaults()
	lua := prefs.Display{Theme: prefs.ThemeDark, Keybindings: map[string][]string{
		"send": {"ctrl+enter"}, "help": {"h"}, "output": {"ctrl+x"},
	}}
	saved := prefs.Display{Theme: prefs.ThemeLight, Keybindings: map[string][]string{
		"send": {"alt+enter"}, "quit": {},
	}}

	merged := configsource.MergeDisplay(base, &lua, &saved, map[string][]string{
		"send": {"enter"}, "help": {"h"}, "quit": {"ctrl+q"},
	})
	require.Equal(t, prefs.ThemeLight, merged.Theme)
	require.Equal(t, []string{"alt+enter"}, merged.Keybindings["send"], "display.json remaps win")
	require.Equal(t, []string{"h"}, merged.Keybindings["help"], "Lua keys survive")
	require.Equal(t, []string{"ctrl+x"}, merged.Keybindings["output"], "display.keybindings survive")
	require.Equal(t, []string{}, merged.Keybindings["quit"], "empty list disables")

	// Without the keys argument the display section's bindings are the base.
	merged = configsource.MergeDisplay(base, &lua, &saved, nil)
	require.Equal(t, []string{"alt+enter"}, merged.Keybindings["send"])
	require.Equal(t, []string{"h"}, merged.Keybindings["help"])
}

func TestMergeDisplayValidates(t *testing.T) {
	_, err := configsource.MergeDisplayChecked(prefs.Display{Theme: "neon"}, nil, nil, nil)
	require.ErrorContains(t, err, "theme")

	_, err = configsource.MergeDisplayChecked(prefs.Defaults(), &prefs.Display{Theme: "neon"}, nil, nil)
	require.ErrorContains(t, err, "lua display")

	_, err = configsource.MergeDisplayChecked(prefs.Defaults(), nil, &prefs.Display{Theme: "neon"}, nil)
	require.ErrorContains(t, err, "display.json")

	fallback := configsource.MergeDisplay(prefs.Display{Theme: "neon"}, nil, nil, nil)
	require.Equal(t, prefs.Defaults(), fallback)
}

func TestDisplayPath(t *testing.T) {
	require.Equal(t, filepath.Join("/state", "display.json"),
		configsource.DisplayPath(paths.Layout{Home: "/state"}))

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	require.Equal(t, filepath.Join(dir, "dot-agents", "display.json"),
		configsource.DisplayPath(paths.Layout{}))
}

func TestInitPath(t *testing.T) {
	dir := isolate(t)
	path, err := configsource.InitPath("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "init.lua"), path)

	lua := write(t, path, validLua)
	path, err = configsource.InitPath("")
	require.NoError(t, err)
	require.Equal(t, lua, path)

	explicit := filepath.Join(t.TempDir(), "custom", "init.lua")
	path, err = configsource.InitPath(explicit)
	require.NoError(t, err)
	require.Equal(t, explicit, path)
	require.NoFileExists(t, path, "InitPath must not create the file")
}

func TestExplicitPathsExpandTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(config.EnvConfig, "")

	require.Equal(t, filepath.Join(home, "cfg", "init.lua"), configsource.Expand("~/cfg/init.lua"))
	require.Equal(t, home, configsource.Expand("~"))
	require.Equal(t, "~someone/init.lua", configsource.Expand("~someone/init.lua"), "only ~/ is ours")
	require.Equal(t, "/abs/init.lua", configsource.Expand("/abs/init.lua"))

	envPath := write(t, filepath.Join(home, "env", "settings.json"), validJSON)
	t.Setenv(config.EnvConfig, "~/env/settings.json")
	path, format, err := configsource.Resolve("")
	require.NoError(t, err)
	require.Equal(t, envPath, path)
	require.Equal(t, configsource.FormatJSON, format)

	source, err := configsource.Load("")
	require.NoError(t, err)
	require.Equal(t, envPath, source.Path)

	explicitPath := write(t, filepath.Join(home, "arg", "init.lua"), validLua)
	path, format, err = configsource.Resolve("~/arg/init.lua")
	require.NoError(t, err)
	require.Equal(t, explicitPath, path)
	require.Equal(t, configsource.FormatLua, format, "the explicit argument wins over DOT_AGENTS_CONFIG")

	path, err = configsource.InitPath("~/new/custom.lua")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "new", "custom.lua"), path)
}

func TestConfigDirFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	dir, err := configsource.ConfigDir()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".config", "dot-agents"), dir)
}

func TestResolveExtensionlessJSON(t *testing.T) {
	isolate(t)
	path := write(t, filepath.Join(t.TempDir(), "config"), validJSON)
	_, format, err := configsource.Resolve(path)
	require.NoError(t, err)
	require.Equal(t, configsource.FormatJSON, format)
}
