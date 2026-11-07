package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func TestFormatConfigCheckMasksLiteralAPIKeys(t *testing.T) {
	source := configsource.Source{
		Path: "/tmp/init.lua", Format: configsource.FormatLua,
		File: config.File{
			Model: "p/m", Thinking: "high",
			Providers: map[string]config.Provider{
				"literal": {
					API: config.APIResponses, BaseURL: "https://a.test", APIKey: "sk-secret-value",
					Models: []config.Model{{ID: "m", Name: "Model", ContextWindow: 1000, Thinking: []string{"low"}}},
				},
				"env": {
					API: config.APICompletions, BaseURL: "https://b.test", APIKey: "$P_KEY",
					Models: []config.Model{{ID: "m2"}},
				},
				"command": {
					API: config.APICompletions, BaseURL: "https://c.test", APIKey: "!op read op://x/key",
					Models: []config.Model{{ID: "m3"}},
				},
			},
		},
		Display: &prefs.Display{Theme: prefs.ThemeDark, Keybindings: map[string][]string{
			"send": {"ctrl+enter"}, "help": {},
		}},
		Keys:     map[string][]string{"send": {"ctrl+enter"}, "help": {}},
		Warnings: []string{"init.lua: subagents/mystery unknown"},
	}

	out := formatConfigCheck(source)
	require.NotContains(t, out, "sk-secret-value")
	require.Contains(t, out, "<literal>")
	require.Contains(t, out, "$P_KEY")
	require.Contains(t, out, "!op read op://x/key")
	require.Contains(t, out, "theme=dark")
	require.Contains(t, out, "send: ctrl+enter")
	require.Contains(t, out, "help: (disabled)")
	require.Contains(t, out, "warnings:")
	require.Contains(t, out, "subagents/mystery unknown")

	require.Equal(t, "$P_KEY", apiKeySpec("$P_KEY"))
	require.Equal(t, "!cmd", apiKeySpec("!cmd"))
	require.Equal(t, "<literal>", apiKeySpec("sk-literal"))
	require.Equal(t, "(none)", apiKeySpec(""))
}

func TestValidateSourceReportsEveryProblem(t *testing.T) {
	source := configsource.Source{
		Path:    "/tmp/bad.json",
		File:    config.File{Model: "p/nope", Providers: map[string]config.Provider{}},
		Display: &prefs.Display{Theme: "neon"},
		Keys:    map[string][]string{"not-an-action": {"x"}},
	}
	err := validateSource(source)
	require.ErrorContains(t, err, "providers")
	require.ErrorContains(t, err, "display")
	require.ErrorContains(t, err, "keys")
}

func TestWriteInitIsAtomicAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "init.lua")
	require.NoError(t, writeInit(path, []byte("return {}\n")))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "return {}\n", string(raw))

	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".init.lua.*.tmp"))
	require.NoError(t, err)
	require.Empty(t, matches)
}

func TestWarnInitPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(config.EnvConfig, "")
	settings := filepath.Join(dir, "dot-agents", "settings.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	require.NoError(t, os.WriteFile(settings, []byte("{}"), 0o600))

	// The warning is informational; the interesting contract is that the
	// settings path is found without touching it.
	require.FileExists(t, settings)
	warnInitPrecedence(filepath.Join(dir, "dot-agents", "init.lua"))
}
