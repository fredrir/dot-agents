package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/configsource"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

const checkJSONConfig = `{
  "model": "p/m",
  "providers": {
    "p": {
      "api": "openai-responses",
      "baseUrl": "https://llm.example.test/v1",
      "apiKey": "sk-cli-secret",
      "models": [{"id": "m", "name": "Model"}]
    }
  },
  "subagents": {"defaultModel": "p/m"}
}`

// isolateConfig points default resolution at a fresh empty directory.
func isolateConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(config.EnvConfig, "")
	t.Setenv("HOME", filepath.Join(dir, "home"))
	return filepath.Join(dir, "dot-agents")
}

func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// runConfigCLI parses argv exactly as main does, then runs the selected command
// with stdout captured so flag wiring and exit behavior are covered.
func runConfigCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var app cli
	parser, err := kong.New(&app)
	require.NoError(t, err)
	parsed, err := parser.Parse(args)
	require.NoError(t, err)
	return captureCLI(t, func() error {
		return parsed.Run(env{ctx: context.Background()})
	})
}

func captureCLI(t *testing.T, run func() error) (string, error) {
	t.Helper()
	original := os.Stdout
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = writer
	defer func() { os.Stdout = original }()
	runErr := run()
	require.NoError(t, writer.Close())
	out, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	return string(out), runErr
}

func TestConfigCommandsAcceptConfigFlag(t *testing.T) {
	isolateConfig(t)
	path := writeConfigFile(t, checkJSONConfig)

	out, err := runConfigCLI(t, "config", "path", "--config", path)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("path: %s\nformat: json\n", path), out, "human output stays line-oriented")

	out, err = runConfigCLI(t, "config", "path", "--config", path, "--json")
	require.NoError(t, err)
	var resolved pathReport
	require.NoError(t, json.Unmarshal([]byte(out), &resolved))
	require.Equal(t, path, resolved.Path)
	require.Equal(t, "json", resolved.Format)

	out, err = runConfigCLI(t, "config", "check", "--config", path)
	require.NoError(t, err)
	require.Contains(t, out, "model: p/m")
	require.Contains(t, out, "<literal>")
	require.NotContains(t, out, "sk-cli-secret")

	out, err = runConfigCLI(t, "config", "check", "--config", path, "--json")
	require.NoError(t, err, "a valid configuration exits 0")
	require.NotContains(t, out, "sk-cli-secret")
	var report checkReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.True(t, report.Valid)
	require.Equal(t, path, report.Path)
	require.Equal(t, "json", report.Format)
	require.Equal(t, "p/m", report.Model)
	require.Equal(t, "<literal>", report.Providers["p"].APIKey)
	var subagents map[string]any
	require.NoError(t, json.Unmarshal(report.Subagents, &subagents))
	require.Equal(t, "p/m", subagents["defaultModel"], "the report echoes the file, not invented defaults")
}

func TestConfigCheckAcceptsExamples(t *testing.T) {
	if _, err := luaconfig.Interpreter(); err != nil {
		t.Skipf("Lua 5.5 unavailable: %v", err)
	}
	isolateConfig(t)
	// The examples are the documented starting points, so config check must
	// accept them without warnings.
	for _, name := range []string{"init.minimal.lua", "init.lua", "init.team.lua", "settings.json"} {
		t.Run(name, func(t *testing.T) {
			out, err := runConfigCLI(t, "config", "check", "--json", "--config", filepath.Join("..", "..", "examples", name))
			require.NoError(t, err)
			var report checkReport
			require.NoError(t, json.Unmarshal([]byte(out), &report))
			require.True(t, report.Valid)
			require.Empty(t, report.Warnings)
		})
	}
}

func TestConfigFlagPrecedence(t *testing.T) {
	dir := isolateConfig(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	envPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(envPath, []byte(`
{
  "model": "p/env",
  "providers": {"p": {"api": "openai-responses", "baseUrl": "https://x.test", "models": [{"id": "env"}]}}
}`), 0o600))
	explicit := writeConfigFile(t, checkJSONConfig)
	t.Setenv(config.EnvConfig, envPath)

	out, err := runConfigCLI(t, "config", "check", "--config", explicit)
	require.NoError(t, err)
	require.Contains(t, out, "model: p/m", "--config wins over DOT_AGENTS_CONFIG")

	out, err = runConfigCLI(t, "config", "check")
	require.NoError(t, err)
	require.Contains(t, out, "model: p/env", "DOT_AGENTS_CONFIG wins over the default location")

	t.Setenv(config.EnvConfig, "")
	out, err = runConfigCLI(t, "config", "check")
	require.NoError(t, err)
	require.Contains(t, out, "model: p/env", "the default location is settings.json")
}

func TestConfigCheckInvalidExitsNonZero(t *testing.T) {
	isolateConfig(t)
	path := writeConfigFile(t, `{"model": "p/nope", "providers": {}}`)

	_, err := runConfigCLI(t, "config", "check", "--config", path)
	require.Error(t, err)
	require.ErrorContains(t, err, "providers")

	out, err := runConfigCLI(t, "config", "check", "--config", path, "--json")
	require.ErrorIs(t, err, errInvalidConfig, "invalid JSON checks exit 1 without a second detailed error")
	var report checkReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.False(t, report.Valid)
	require.Equal(t, path, report.Path)
	require.NotEmpty(t, report.Errors)
}

func TestConfigCheckMissingConfiguration(t *testing.T) {
	isolateConfig(t)
	_, err := runConfigCLI(t, "config", "check")
	require.ErrorContains(t, err, "no configuration found")

	out, err := runConfigCLI(t, "config", "check", "--json")
	require.ErrorIs(t, err, errInvalidConfig)
	var report checkReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.True(t, report.Missing)
	require.False(t, report.Valid)
	require.NotEmpty(t, report.Errors)
}

func TestConfigCheckNeverResolvesKeys(t *testing.T) {
	isolateConfig(t)
	marker := filepath.Join(t.TempDir(), "ran")
	spec := "!touch " + marker
	path := writeConfigFile(t, fmt.Sprintf(`{
	  "model": "p/m",
	  "providers": {"p": {"api": "openai-responses", "baseUrl": "https://x.test", "apiKey": %q, "models": [{"id": "m"}]}}
	}`, spec))

	out, err := runConfigCLI(t, "config", "check", "--config", path, "--json")
	require.NoError(t, err)
	require.NoFileExists(t, marker, "config check must not run key commands")
	var report checkReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, spec, report.Providers["p"].APIKey, "!command specs are shown as written")
}

func TestConfigInitExplicitPath(t *testing.T) {
	isolateConfig(t)
	path := filepath.Join(t.TempDir(), "custom", "init.lua")

	out, err := runConfigCLI(t, "config", "init", "--config", path)
	require.NoError(t, err)
	require.Contains(t, out, "created "+path)
	require.Contains(t, out, "config check --config "+path)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, luaconfig.Example, string(raw))

	_, err = runConfigCLI(t, "config", "init", "--config", path)
	require.ErrorContains(t, err, "already exists", "init never overwrites without --force")
	require.FileExists(t, path)

	require.NoError(t, os.WriteFile(path, []byte("return {}\n"), 0o644))
	_, err = runConfigCLI(t, "config", "init", "--config", path, "--force")
	require.NoError(t, err)
	info, err = os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "--force replacement does not inherit old permissions")
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, luaconfig.Example, string(raw))
}

func TestConfigInitRefusesJSONTarget(t *testing.T) {
	isolateConfig(t)
	path := filepath.Join(t.TempDir(), "settings.json")

	_, err := runConfigCLI(t, "config", "init", "--config", path)
	require.ErrorContains(t, err, "config init writes Lua")
	require.NoFileExists(t, path)
}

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

// validateSource is the single-error view of checkSource used by these tests.
func validateSource(source configsource.Source) ([]string, error) {
	warnings, problems := checkSource(source)
	return warnings, errors.Join(problems...)
}

func subagentSource(subagents, thinking string, levels ...string) configsource.Source {
	return configsource.Source{
		Path: "/tmp/init.lua",
		File: config.File{
			Model: "p/m", Thinking: thinking, Subagents: json.RawMessage(subagents),
			Providers: map[string]config.Provider{
				"p": {
					API: config.APIResponses, BaseURL: "https://x.test",
					Models: []config.Model{{ID: "m", Thinking: levels}},
				},
			},
		},
	}
}

func TestValidateSourceCrossChecksSubagentDefaults(t *testing.T) {
	_, err := validateSource(subagentSource(`{"defaultModel":"p/nope","defaultThinking":"medium"}`, "high", "low", "high"))
	require.ErrorContains(t, err, "subagents/defaultModel")
	require.ErrorContains(t, err, "unknown model")

	warnings, err := validateSource(subagentSource(`{"defaultModel":"p/m","defaultThinking":"max"}`, "high", "low", "high"))
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "subagents/defaultThinking")
	require.Contains(t, warnings[0], "low, high")
	require.Contains(t, warnings[0], "reasoning effort is disabled")

	// Without defaultThinking a fresh subagent inherits the top-level thinking.
	warnings, err = validateSource(subagentSource(`{"defaultModel":"p/m"}`, "max", "low", "high"))
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "thinking: max")

	warnings, err = validateSource(subagentSource(`{"defaultThinking":"low"}`, "high", "low", "high"))
	require.NoError(t, err)
	require.Empty(t, warnings)

	warnings, err = validateSource(subagentSource(`{"defaultThinking":"off"}`, "high", "low", "high"))
	require.NoError(t, err)
	require.Empty(t, warnings, "off is always allowed")

	// A model that advertises no levels cannot honour a level.
	warnings, err = validateSource(subagentSource(`{"defaultThinking":"high"}`, ""))
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "none advertised")
}

func TestValidateSourceReportsDisplayAndKeys(t *testing.T) {
	source := configsource.Source{
		Path:    "/tmp/bad.json",
		Display: &prefs.Display{Theme: "neon"},
		Keys:    map[string][]string{"not-an-action": {"x"}},
		File: config.File{
			Model: "p/m",
			Providers: map[string]config.Provider{
				"p": {API: config.APIResponses, BaseURL: "https://x.test", Models: []config.Model{{ID: "m"}}},
			},
		},
	}
	_, err := validateSource(source)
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
