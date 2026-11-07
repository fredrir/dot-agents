package examples_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/luaconfig"
)

const (
	minimalModel   = "gateway/qwen3-coder"
	minimalBaseURL = "http://127.0.0.1:8080/v1"
)

// examplesDir resolves examples/ from this test file, so the tests do not depend
// on the package working directory.
func examplesDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "resolve test file")
	return filepath.Join(filepath.Dir(file), "..", "..", "examples")
}

func requireLua(t *testing.T) {
	t.Helper()
	if _, err := luaconfig.Interpreter(); err != nil {
		if errors.Is(err, luaconfig.ErrNoInterpreter) || errors.Is(err, luaconfig.ErrInterpreterVersion) {
			t.Skipf("Lua 5.5 unavailable: %v", err)
		}
		t.Fatalf("discover Lua 5.5: %v", err)
	}
}

// clearExampleEnv keeps loads deterministic and makes the fallback "$VAR" specs
// visible instead of inheriting the developer's shell.
func clearExampleEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"GATEWAY_API_KEY", "GATEWAY_BASE_URL", "TEAM_API_KEY"} {
		t.Setenv(name, "")
	}
}

func loadLuaExample(t *testing.T, name string) luaconfig.Document {
	t.Helper()
	document, err := luaconfig.Load(filepath.Join(examplesDir(t), name))
	require.NoError(t, err, name)
	return document
}

func exampleFiles(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(examplesDir(t), pattern))
	require.NoError(t, err)
	require.NotEmpty(t, matches, "no examples match %s", pattern)
	return matches
}

func TestLuaExamplesLoad(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	paths := exampleFiles(t, "*.lua")
	require.GreaterOrEqual(t, len(paths), 3, "expected the minimal, full and team examples")
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			document, err := luaconfig.Load(path)
			require.NoError(t, err)
			require.Empty(t, document.Warnings, "every example must use only valid subagents fields")
			require.NoError(t, document.File.Validate())

			provider, model, err := document.File.Lookup(document.File.Model)
			require.NoError(t, err)
			require.NotEmpty(t, model.ID)
			require.Contains(t, []string{config.APIResponses, config.APICompletions}, provider.API)
		})
	}
}

func TestLuaProviderKeysAreReferences(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	for _, path := range exampleFiles(t, "*.lua") {
		document, err := luaconfig.Load(path)
		require.NoError(t, err)
		for name, provider := range document.File.Providers {
			key := strings.TrimSpace(provider.APIKey)
			if key == "" {
				continue
			}
			require.True(t, strings.HasPrefix(key, "$") || strings.HasPrefix(key, "!"),
				"%s: providers/%s/apiKey must be $ENV or !command, got %q", path, name, key)
		}
	}
}

func TestMinimalExample(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	document := loadLuaExample(t, "init.minimal.lua")
	require.Empty(t, document.Warnings)
	require.Equal(t, minimalModel, document.File.Model)
	require.Empty(t, document.File.Thinking)
	require.Nil(t, document.Display)
	require.Nil(t, document.Keys)

	provider := document.File.Providers["gateway"]
	require.Equal(t, config.APICompletions, provider.API)
	require.Equal(t, minimalBaseURL, provider.BaseURL)
	require.Empty(t, provider.APIKey)
	require.Len(t, provider.Models, 1)
	require.Equal(t, "qwen3-coder", provider.Models[0].ID)

	source, err := os.ReadFile(filepath.Join(examplesDir(t), "init.minimal.lua"))
	require.NoError(t, err)
	require.LessOrEqual(t, len(strings.Split(strings.TrimSpace(string(source)), "\n")), 15,
		"the recommended starting point should stay short")
}

func TestMainExample(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	document := loadLuaExample(t, "init.lua")
	require.Empty(t, document.Warnings)
	require.Equal(t, "gateway/deepseek-v4", document.File.Model)
	require.Equal(t, "high", document.File.Thinking)

	gateway := document.File.Providers["gateway"]
	require.Equal(t, config.APICompletions, gateway.API)
	require.Equal(t, "http://127.0.0.1:4000/v1", gateway.BaseURL, "the base URL fallback must apply when the env var is empty")
	require.Equal(t, "$GATEWAY_API_KEY", gateway.APIKey, "the env fallback must be a spec, not a literal")
	require.True(t, gateway.Compat.ReasoningContent)
	require.Len(t, gateway.Models, 2)

	models := make(map[string]config.Model, len(gateway.Models))
	for _, model := range gateway.Models {
		models[model.ID] = model
	}
	require.Contains(t, models, "deepseek-v4")
	require.Contains(t, models, "qwen3-coder")
	require.Equal(t, int64(131072), models["deepseek-v4"].ContextWindow)
	require.Equal(t, int64(262144), models["qwen3-coder"].ContextWindow)

	require.NotNil(t, document.Display)
	require.Equal(t, "dark", document.Display.Theme)
	require.Equal(t, 100, document.Display.Width)
	require.False(t, document.Display.Compact)
	require.True(t, document.Display.ReducedMotion)
	require.False(t, document.Display.Thinking)
	require.False(t, document.Display.Tools)
	require.True(t, document.Display.Notifications)

	require.Equal(t, []string{"ctrl+g", "alt+g"}, document.Keys["agents"])
	require.Equal(t, []string{"ctrl+comma"}, document.Keys["preferences"])
	require.Equal(t, []string{"?", "h"}, document.Keys["help"])

	settings, warnings := config.Parse(document.File.Subagents)
	require.Empty(t, warnings)
	require.Equal(t, 4, settings.Concurrency)
	require.Equal(t, 2, settings.MaxDepth)
	require.Equal(t, 64, settings.MaxTasks)
	require.Equal(t, 20, settings.IdleTimeoutMin)
	require.Equal(t, "gateway/qwen3-coder", settings.DefaultModel)
	require.Equal(t, "medium", settings.DefaultThinking)
}

func TestMainExampleReadsEnvironment(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)
	t.Setenv("GATEWAY_BASE_URL", "http://127.0.0.1:9999/v1")
	t.Setenv("GATEWAY_API_KEY", "test-key-from-env")

	document := loadLuaExample(t, "init.lua")
	gateway := document.File.Providers["gateway"]
	require.Equal(t, "http://127.0.0.1:9999/v1", gateway.BaseURL)
	require.Equal(t, "test-key-from-env", gateway.APIKey)
}

func TestTeamExample(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	document := loadLuaExample(t, "init.team.lua")
	require.Empty(t, document.Warnings)
	require.Equal(t, "team/deepseek-v4", document.File.Model)
	require.Equal(t, "high", document.File.Thinking)
	require.Nil(t, document.Display)
	require.Nil(t, document.Keys)

	team := document.File.Providers["team"]
	require.Equal(t, config.APICompletions, team.API)
	require.Equal(t, "https://llm.example.com/v1", team.BaseURL)
	require.Equal(t, "$TEAM_API_KEY", team.APIKey)
	require.True(t, team.Compat.ReasoningContent)
	require.Len(t, team.Models, 2)

	settings, warnings := config.Parse(document.File.Subagents)
	require.Empty(t, warnings)
	require.Equal(t, 12, settings.Concurrency)
	require.Equal(t, 3, settings.MaxDepth)
	require.Equal(t, 512, settings.MaxTasks)
	require.Equal(t, 45, settings.IdleTimeoutMin)
	require.Equal(t, "team/qwen3-coder", settings.DefaultModel)
	require.Equal(t, "medium", settings.DefaultThinking)
}

func TestJSONExample(t *testing.T) {
	file, err := config.Load(filepath.Join(examplesDir(t), "settings.json"))
	require.NoError(t, err)
	require.Equal(t, minimalModel, file.Model)
	require.Empty(t, file.Thinking)
	require.Empty(t, file.Subagents)

	provider := file.Providers["gateway"]
	require.Equal(t, config.APICompletions, provider.API)
	require.Equal(t, minimalBaseURL, provider.BaseURL)
	require.Empty(t, provider.APIKey)
	require.Len(t, provider.Models, 1)
	require.Equal(t, "qwen3-coder", provider.Models[0].ID)

	settings, warnings := config.Parse(file.Subagents)
	require.Empty(t, warnings)
	require.Equal(t, config.Defaults(), settings)
}

func TestJSONExampleMatchesMinimalLua(t *testing.T) {
	requireLua(t)
	clearExampleEnv(t)

	jsonFile, err := config.Load(filepath.Join(examplesDir(t), "settings.json"))
	require.NoError(t, err)
	luaDocument := loadLuaExample(t, "init.minimal.lua")

	require.Equal(t, luaDocument.File.Model, jsonFile.Model)
	require.Equal(t, luaDocument.File.Thinking, jsonFile.Thinking)
	require.Equal(t, luaDocument.File.Providers, jsonFile.Providers)
	require.Equal(t, luaDocument.File.Refs(), jsonFile.Refs())
}

func TestExamplesHaveNoSecretsOrTODO(t *testing.T) {
	secret := regexp.MustCompile(`(?i)(sk-[a-z0-9]{8,}|ghp_[a-z0-9]{8,}|AKIA[0-9A-Z]{12,}|xox[baprs]-[a-z0-9-]{8,}|-----BEGIN [A-Z ]*PRIVATE KEY-----)`)
	todo := regexp.MustCompile(`(?i)\b(TODO|FIXME|XXX)\b`)
	apiKeyLiteral := regexp.MustCompile(`(?i)api[_-]?key\s*[=:]\s*"([^"]*)"`)

	for _, path := range exampleFiles(t, "*") {
		info, err := os.Stat(path)
		require.NoError(t, err)
		if info.IsDir() {
			continue
		}
		source, err := os.ReadFile(path)
		require.NoError(t, err)
		body := string(source)
		require.NotRegexp(t, secret, body, "%s must not contain a secret", path)
		require.NotRegexp(t, todo, body, "%s must not contain TODO/FIXME/XXX", path)

		for _, match := range apiKeyLiteral.FindAllStringSubmatch(body, -1) {
			value := strings.TrimSpace(match[1])
			if value == "" || strings.HasPrefix(value, "$") || strings.HasPrefix(value, "!") {
				continue
			}
			t.Errorf("%s embeds an API key %q; use $ENV or !command", path, value)
		}
	}
}

func TestAGENTSExampleIsShort(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(examplesDir(t), "AGENTS.md"))
	require.NoError(t, err)
	body := strings.TrimSpace(string(source))
	require.Contains(t, body, ".agents/skills/")
	lines := strings.Split(body, "\n")
	require.GreaterOrEqual(t, len(lines), 10)
	require.LessOrEqual(t, len(lines), 20)
}

func TestREADMEIndexesEveryExample(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(examplesDir(t), "README.md"))
	require.NoError(t, err)
	for _, name := range []string{"init.minimal.lua", "init.lua", "init.team.lua", "settings.json", "AGENTS.md"} {
		require.Contains(t, string(source), "`"+name+"`")
	}
}
