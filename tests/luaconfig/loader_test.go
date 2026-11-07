package luaconfig_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/tui/keymap"
	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

const minimal = `return {
  model = "ntnu/deepseek-ai/DeepSeek-V4.1-Flash",
  thinking = "high",
  providers = {
    ntnu = {
      api = "openai-responses",
      baseUrl = "https://llm.example.com/v1",
      apiKey = "$NTNU_KEY",
      headers = { ["X-Test"] = "yes" },
      compat = { reasoningContent = true },
      models = {
        { id = "deepseek-ai/DeepSeek-V4.1-Flash", name = "DeepSeek", contextWindow = 699050, thinking = { "low", "high" } },
      },
    },
  },
}`

const validProvider = `providers = {
  ntnu = {
    api = "openai-completions",
    baseUrl = "https://llm.example.com/v1",
    models = { { id = "m" } },
  },
}`

func requireLua(t *testing.T) {
	t.Helper()
	if _, err := luaconfig.Interpreter(); err != nil {
		t.Skipf("Lua 5.5 unavailable: %v", err)
	}
}

// validLua builds a valid configuration and appends extra top-level fields.
// A later duplicate field overrides the earlier one, which lets a test replace
// model, providers or any section without rewriting the whole table.
func validLua(extra ...string) string {
	fields := make([]string, 0, 2+len(extra))
	fields = append(fields, `model = "ntnu/m"`, validProvider)
	fields = append(fields, extra...)
	return "return {\n" + strings.Join(fields, ",\n") + "\n}\n"
}

func load(t *testing.T, source string) (luaconfig.Document, error) {
	t.Helper()
	requireLua(t)
	return luaconfig.LoadBytes("init.lua", []byte(source))
}

func TestMinimal(t *testing.T) {
	requireLua(t)
	document, err := luaconfig.LoadBytes("init.lua", []byte(minimal))
	require.NoError(t, err)
	require.Equal(t, "ntnu/deepseek-ai/DeepSeek-V4.1-Flash", document.File.Model)
	require.Equal(t, "high", document.File.Thinking)
	require.Equal(t, "$NTNU_KEY", document.File.Providers["ntnu"].APIKey)
	require.Equal(t, int64(699050), document.File.Providers["ntnu"].Models[0].ContextWindow)
	require.Equal(t, []string{"low", "high"}, document.File.Providers["ntnu"].Models[0].Thinking)
	require.Nil(t, document.Display)
	require.Nil(t, document.Keys)
	require.Empty(t, document.Warnings)
}

func TestExample(t *testing.T) {
	requireLua(t)
	document, err := luaconfig.LoadBytes("init.lua", []byte(luaconfig.Example))
	require.NoError(t, err)
	require.NotNil(t, document.Display)
	require.NotNil(t, document.Keys)
	require.NotEmpty(t, document.File.Providers)
	provider, model, err := document.File.Lookup(document.File.Model)
	require.NoError(t, err)
	require.Equal(t, "ntnu/deepseek-ai/DeepSeek-V4.1-Flash", document.File.Model)
	require.NotEmpty(t, model.ID)
	require.Equal(t, "openai-responses", provider.API)
	// The example must not produce subagents warnings.
	require.Empty(t, document.Warnings)
}

func TestComputedTable(t *testing.T) {
	requireLua(t)
	t.Setenv("LUACONFIG_TEST_KEY", "secret-from-env")
	source := `
local base = {
  api = "openai-completions",
  baseUrl = "https://" .. "example.com" .. "/v1",
  models = { { id = "m", thinking = { "low" } } },
}
local overrides = {
  apiKey = dotagents.env("LUACONFIG_TEST_KEY"),
}
local provider = dotagents.merge(base, overrides)
local function model(id, name)
  return { id = id, name = name, contextWindow = 2 ^ 20, thinking = { "low", "high" } }
end
local name = "ntnu"
local id = "model-" .. 2
provider.models = { model(id, "Model " .. 2) }
return {
  model = name .. "/" .. id,
  providers = { [name] = provider },
  subagents = {
    dir = dotagents.config_dir,
    home = dotagents.home,
    cwd = dotagents.cwd,
    version = dotagents.version,
    missing = dotagents.env("LUACONFIG_NO_SUCH_VARIABLE"),
  },
}
`
	document, err := luaconfig.LoadBytes("init.lua", []byte(source))
	require.NoError(t, err)
	require.Equal(t, "ntnu/model-2", document.File.Model)
	require.Equal(t, "secret-from-env", document.File.Providers["ntnu"].APIKey)
	require.Equal(t, "https://example.com/v1", document.File.Providers["ntnu"].BaseURL)
	require.Equal(t, "Model 2", document.File.Providers["ntnu"].Models[0].Name)
	require.Equal(t, int64(1048576), document.File.Providers["ntnu"].Models[0].ContextWindow)

	var subagents map[string]string
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, ".", subagents["dir"])
	require.NotEmpty(t, subagents["home"])
	require.NotEmpty(t, subagents["cwd"])
	require.Equal(t, "dev", subagents["version"])
	require.Equal(t, "", subagents["missing"])
}

func TestDisplayAndKeys(t *testing.T) {
	document, err := load(t, validLua(
		`display = { theme = "DARK", width = 5, compact = true, notifications = false, thinking = true }`,
		`keys = { send = { "ctrl+enter" }, help = {} }`,
	))
	require.NoError(t, err)
	require.NotNil(t, document.Display)
	require.Equal(t, prefs.ThemeDark, document.Display.Theme)
	require.Equal(t, prefs.MinWidth, document.Display.Width)
	require.True(t, document.Display.Compact)
	require.True(t, document.Display.Thinking)
	require.False(t, document.Display.Notifications)
	require.Equal(t, []string{"ctrl+enter"}, document.Keys["send"])
	require.Equal(t, []string{}, document.Keys["help"])
	require.Equal(t, document.Keys, document.Display.Keybindings)
}

func TestDisplayKeybindingsAndTopLevelKeysMerge(t *testing.T) {
	document, err := load(t, validLua(
		`display = { theme = "light", keybindings = { send = { "ctrl+enter" }, help = { "h" } } }`,
		`keys = { send = { "enter" } }`,
	))
	require.NoError(t, err)
	require.Equal(t, []string{"enter"}, document.Keys["send"])
	require.Equal(t, []string{"h"}, document.Keys["help"])
	require.Equal(t, document.Keys, document.Display.Keybindings)
}

func TestDisplayWidthClamp(t *testing.T) {
	for _, test := range []struct {
		width string
		want  int
	}{
		{"5", prefs.MinWidth},
		{"120", 120},
		{"9999", prefs.MaxWidth},
	} {
		document, err := load(t, validLua("display = { width = "+test.width+" }"))
		require.NoError(t, err)
		require.Equal(t, test.want, document.Display.Width, "width %s", test.width)
	}
}

func TestSubagentsRoundTrip(t *testing.T) {
	document, err := load(t, validLua(
		`subagents = { concurrency = 4, maxDepth = 2, defaultExtensions = { "a", "b" } }`,
	))
	require.NoError(t, err)
	var subagents struct {
		Concurrency       int      `json:"concurrency"`
		MaxDepth          int      `json:"maxDepth"`
		DefaultExtensions []string `json:"defaultExtensions"`
	}
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, 4, subagents.Concurrency)
	require.Equal(t, 2, subagents.MaxDepth)
	require.Equal(t, []string{"a", "b"}, subagents.DefaultExtensions)
	require.Empty(t, document.Warnings)
}

func TestSubagentsComputedIntegers(t *testing.T) {
	document, err := load(t, validLua(`subagents = { concurrency = 2 ^ 2, maxDepth = 1 + 1 }`))
	require.NoError(t, err)
	require.Empty(t, document.Warnings)
	var subagents struct {
		Concurrency int `json:"concurrency"`
		MaxDepth    int `json:"maxDepth"`
	}
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, 4, subagents.Concurrency)
	require.Equal(t, 2, subagents.MaxDepth)
}

func TestSubagentsWarnings(t *testing.T) {
	document, err := load(t, validLua(`subagents = { concurrency = 999, mystery = 1 }`))
	require.NoError(t, err)
	require.Len(t, document.Warnings, 2)
	require.Contains(t, document.Warnings[0], "init.lua: subagents/concurrency")
	require.Contains(t, document.Warnings[1], "init.lua: subagents/mystery")
}

func TestCommentsAndMultiline(t *testing.T) {
	source := `-- a line comment
--[[ a block
comment ]]
local providers = { -- inline
  ntnu = {
    api = "openai-completions",
    baseUrl = "https://example.com/v1",
    models = {
      -- one model
      { id = "m" },
    },
  },
}
return {
  model = "ntnu/m",
  providers = providers, -- trailing
}
`
	document, err := load(t, source)
	require.NoError(t, err)
	require.Equal(t, "ntnu/m", document.File.Model)
}

func TestMissingFile(t *testing.T) {
	requireLua(t)
	path := filepath.Join(t.TempDir(), "nope.lua")
	_, err := luaconfig.Load(path)
	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "no such file")

	_, err = luaconfig.Load("")
	require.ErrorContains(t, err, "empty path")
}

func TestSyntaxErrorLine(t *testing.T) {
	_, err := load(t, "return {\n  model = ,\n}\n")
	require.ErrorContains(t, err, "init.lua:2:")
}

func TestRuntimeErrorLine(t *testing.T) {
	_, err := load(t, "return {\n  model = error(\"boom\"),\n}\n")
	require.ErrorContains(t, err, "init.lua:2: boom")
}

func TestNonTableReturn(t *testing.T) {
	for _, source := range []string{"return 42", "return nil", "return \"table\"", ""} {
		_, err := load(t, source)
		require.ErrorContains(t, err, "must return a table", "source %q", source)
	}
	_, err := load(t, "return nil")
	require.ErrorContains(t, err, "got nil")
}

func TestWrongTypes(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"model number", validLua("model = 1"), "model: must be a string, got number"},
		{"thinking table", validLua("thinking = {}"), "thinking: must be a string, got table"},
		{"providers string", validLua(`providers = "x"`), "providers: must be a table, got string"},
		{"provider string", validLua(`providers = { ntnu = "x" }`), "providers.ntnu: must be a table, got string"},
		{
			"models string",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = "x" } }`),
			"providers.ntnu.models: must be an array, got string",
		},
		{
			"model id number",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = { { id = 1 } } } }`),
			"providers.ntnu.models[0].id: must be a string, got number",
		},
		{
			"contextWindow string",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = { { id = "m", contextWindow = "big" } } } }`),
			"providers.ntnu.models[0].contextWindow: must be an integer, got string",
		},
		{
			"thinking string on model",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = { { id = "m", thinking = "high" } } } }`),
			"providers.ntnu.models[0].thinking: must be an array, got string",
		},
		{
			"header value number",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", headers = { X = 1 }, models = { { id = "m" } } } }`),
			"providers.ntnu.headers.X: must be a string, got number",
		},
		{
			"compat boolean",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", compat = { reasoningContent = "yes" }, models = { { id = "m" } } } }`),
			"providers.ntnu.compat.reasoningContent: must be a boolean, got string",
		},
		{"display width", validLua(`display = { width = "wide" }`), "display.width: must be an integer, got string"},
		{"display compact", validLua(`display = { compact = "yes" }`), "display.compact: must be a boolean, got string"},
		{"keys action string", validLua(`keys = { send = "enter" }`), "keys.send: must be an array, got string"},
		{"keys element", validLua(`keys = { send = { 1 } }`), "keys.send[0]: must be a string, got number"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := load(t, test.source)
			require.ErrorContains(t, err, test.want)
		})
	}
}

func TestUnknownFields(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   []string
	}{
		{
			"top level",
			validLua("bogus = 1"),
			[]string{`unknown top-level field "bogus"`, "valid fields:", "providers", "thinking"},
		},
		{
			"display",
			validLua(`display = { tehme = "dark" }`),
			[]string{`display.tehme: unknown field "tehme"`, "valid fields:", "theme"},
		},
		{
			"provider",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", baseURL = "x", models = { { id = "m" } } } }`),
			[]string{`providers.ntnu.baseURL: unknown field "baseURL"`, "valid fields:", "baseUrl"},
		},
		{
			"model",
			validLua(`providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = { { id = "m", context_window = 1 } } } }`),
			[]string{`providers.ntnu.models[0].context_window: unknown field "context_window"`, "valid fields:", "contextWindow"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := load(t, test.source)
			require.Error(t, err)
			for _, want := range test.want {
				require.ErrorContains(t, err, want)
			}
		})
	}
}

func TestUnknownKeyAction(t *testing.T) {
	_, err := load(t, validLua(`keys = { ssend = { "enter" } }`))
	require.ErrorContains(t, err, `keys.ssend: unknown action "ssend"`)
	require.ErrorContains(t, err, "valid actions:")
	require.ErrorContains(t, err, string(keymap.Send))
}

func TestInvalidKeySyntax(t *testing.T) {
	_, err := load(t, validLua(`keys = { send = { "ctrl+" } }`))
	require.ErrorContains(t, err, `keys: keymap: action "send": invalid key "ctrl+"`)
}

func TestFunctionInTable(t *testing.T) {
	_, err := load(t, `return { model = function() end }`)
	require.ErrorContains(t, err, "model: unsupported value of type function")

	_, err = load(t, validLua(`subagents = { f = function() end }`))
	require.ErrorContains(t, err, "subagents.f: unsupported value of type function")
}

func TestCyclicTable(t *testing.T) {
	_, err := load(t, `local t = {}; t.self = t; return { model = "ntnu/m", subagents = t }`)
	require.ErrorContains(t, err, "cyclic table reference")
	require.ErrorContains(t, err, "subagents.self")
}

func TestDeepTableLimit(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("return {\nmodel = \"ntnu/m\",\n")
	builder.WriteString(validProvider)
	builder.WriteString(",\nsubagents = ")
	for range 40 {
		builder.WriteString("{ a = ")
	}
	builder.WriteString("1")
	for range 40 {
		builder.WriteString(" }")
	}
	builder.WriteString("\n}\n")
	_, err := load(t, builder.String())
	require.ErrorContains(t, err, "table nesting exceeds 32")
}

func TestLargeTableLimit(t *testing.T) {
	source := `local values = {}
for i = 1, 10001 do
  values[i] = 1
end
return {
  model = "ntnu/m",
  providers = { ntnu = { api = "openai-completions", baseUrl = "u", models = { { id = "m" } } } },
  subagents = values,
}`
	_, err := load(t, source)
	require.ErrorContains(t, err, "too many values")
}

func TestLargeStringLimit(t *testing.T) {
	_, err := load(t, validLua(`subagents = { s = string.rep("x", 1048577) }`))
	require.ErrorContains(t, err, "string is larger than")
}

func TestTimeout(t *testing.T) {
	requireLua(t)
	previous := luaconfig.Timeout
	luaconfig.Timeout = 300 * time.Millisecond
	t.Cleanup(func() { luaconfig.Timeout = previous })

	started := time.Now()
	_, err := luaconfig.LoadBytes("init.lua", []byte("while true do end"))
	require.ErrorContains(t, err, "timed out after 300ms")
	require.Less(t, time.Since(started), 3*time.Second)
}

func TestSandboxDenials(t *testing.T) {
	tests := map[string]string{
		"os.execute": `os.execute("true")`,
		"io.open":    `io.open("/etc/passwd")`,
		"require":    `require("anything")`,
		"print":      `print("hello")`,
		"dofile":     `dofile("/etc/passwd")`,
		"loadfile":   `loadfile("/etc/passwd")`,
		"load":       `load("return 1")`,
		"loadstring": `loadstring("return 1")`,
		"debug":      `debug.getinfo(1)`,
		"package":    `return package.path`,
		"coroutine":  `coroutine.create(function() end)`,
	}
	for name, snippet := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, snippet+"\n")
			require.ErrorContains(t, err, "init.lua:1:")
		})
	}
}

func TestSandboxAbsentGlobals(t *testing.T) {
	document, err := load(t, validLua(
		`subagents = {
  os = type(os), io = type(io), require = type(require), print = type(print),
  dofile = type(dofile), loadfile = type(loadfile), load = type(load), loadstring = type(loadstring),
  package = type(package), debug = type(debug), coroutine = type(coroutine), collectgarbage = type(collectgarbage),
}`,
	))
	require.NoError(t, err)
	var subagents map[string]string
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	for key, value := range subagents {
		require.Equal(t, "nil", value, "global %s", key)
	}
	require.Len(t, subagents, 12)
}

func TestAPIKeyFormsPreserved(t *testing.T) {
	for _, key := range []string{"literal-key", "$NTNU_KEY", "!op read op://Private/ntnu/key"} {
		source := fmt.Sprintf(`return {
  model = "ntnu/m",
  providers = { ntnu = { api = "openai-completions", baseUrl = "u", apiKey = %q, models = { { id = "m" } } } },
}`, key)
		document, err := load(t, source)
		require.NoError(t, err)
		require.Equal(t, key, document.File.Providers["ntnu"].APIKey)
	}
}

func TestValidationFailures(t *testing.T) {
	source := `return {
  model = "ntnu/nope",
  thinking = "huge",
  providers = {
    ntnu = {
      api = "bad-api",
      baseUrl = "",
      models = {
        { id = "m", thinking = { "off" } },
        { id = "m" },
      },
    },
  },
}`
	_, err := load(t, source)
	require.ErrorContains(t, err, "providers/ntnu/api: must be one of")
	require.ErrorContains(t, err, "providers/ntnu/baseUrl: required")
	require.ErrorContains(t, err, "providers/ntnu/models/1/id: duplicate m")
	require.ErrorContains(t, err, "providers/ntnu/models/0/thinking: unknown level off")
	require.ErrorContains(t, err, "model: unknown model ntnu/nope")
	require.ErrorContains(t, err, "thinking: must be one of")
}

func TestInvalidDisplay(t *testing.T) {
	_, err := load(t, validLua(`display = { theme = "purple" }`))
	require.ErrorContains(t, err, "display: theme")
	require.ErrorContains(t, err, "auto")
}

func TestEmptyTable(t *testing.T) {
	_, err := load(t, "return {}")
	require.ErrorContains(t, err, "providers: at least one required")
	require.ErrorContains(t, err, "model: want provider/model")
}

func TestUnicode(t *testing.T) {
	source := `return {
  model = "例え/モデル/🚀",
  providers = {
    ["例え"] = {
      api = "openai-completions",
      baseUrl = "https://例え.example/ü",
      headers = { ["X-Ü"] = "✓" },
      models = { { id = "モデル/🚀", name = "模型 🚀" } },
    },
  },
  subagents = { note = "こんにちは 🌍" },
}`
	document, err := load(t, source)
	require.NoError(t, err)
	provider, model, err := document.File.Lookup("例え/モデル/🚀")
	require.NoError(t, err)
	require.Equal(t, "模型 🚀", model.Name)
	require.Equal(t, "✓", provider.Headers["X-Ü"])
	require.Equal(t, "https://例え.example/ü", provider.BaseURL)
	var subagents map[string]string
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, "こんにちは 🌍", subagents["note"])
}

func TestCRLF(t *testing.T) {
	source := strings.ReplaceAll(validLua(), "\n", "\r\n")
	document, err := load(t, source)
	require.NoError(t, err)
	require.Equal(t, "ntnu/m", document.File.Model)
}

func TestPathsAndConfigDir(t *testing.T) {
	requireLua(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "init.lua")
	source := validLua(`subagents = { dir = dotagents.config_dir, cwd = dotagents.cwd }`)
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))

	document, err := luaconfig.Load(path)
	require.NoError(t, err)
	var subagents map[string]string
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, dir, subagents["dir"])

	cwd, err := os.Getwd()
	require.NoError(t, err)
	require.Equal(t, cwd, subagents["cwd"])

	t.Chdir(dir)
	document, err = luaconfig.Load("init.lua")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, ".", subagents["dir"])

	document, err = luaconfig.LoadBytes("nested/init.lua", []byte(source))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(document.File.Subagents, &subagents))
	require.Equal(t, "nested", subagents["dir"])
}

func TestIsLua(t *testing.T) {
	requireLua(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	require.True(t, luaconfig.IsLua(filepath.Join(dir, "init.lua")))
	require.True(t, luaconfig.IsLua(filepath.Join(dir, "INIT.LUA")))
	require.False(t, luaconfig.IsLua(filepath.Join(dir, "settings.json")))
	require.False(t, luaconfig.IsLua(filepath.Join(dir, "missing")))
	require.True(t, luaconfig.IsLua(write("lua-config", "return {}\n")))
	require.False(t, luaconfig.IsLua(write("json-config", `{"model":"ntnu/m"}`+"\n")))
	require.False(t, luaconfig.IsLua(write("text-config", "hello\n")))
	require.True(t, luaconfig.IsLua(write("lua.conf", "-- comment\nreturn {}\n")))
	require.True(t, luaconfig.IsLua(write("json.lua", `{"model":"ntnu/m"}`)))
}

func TestInterpreterDiscoveryFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "lua5.5")
	t.Setenv("DOT_AGENTS_LUA", missing)
	_, err := luaconfig.Interpreter()
	require.Error(t, err)
	require.True(t, errors.Is(err, luaconfig.ErrNoInterpreter), "error: %v", err)
	_, err = luaconfig.LoadBytes("init.lua", []byte("return {}"))
	require.True(t, errors.Is(err, luaconfig.ErrNoInterpreter), "error: %v", err)
}

func TestInterpreterWrongVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	script := filepath.Join(t.TempDir(), "lua5.5")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\necho 'Lua 5.4.9' >&2\n"), 0o700))
	t.Setenv("DOT_AGENTS_LUA", script)
	_, err := luaconfig.Interpreter()
	require.Error(t, err)
	require.True(t, errors.Is(err, luaconfig.ErrInterpreterVersion), "error: %v", err)
	require.Contains(t, err.Error(), "5.5")
	_, err = luaconfig.LoadBytes("init.lua", []byte("return {}"))
	require.True(t, errors.Is(err, luaconfig.ErrInterpreterVersion), "error: %v", err)
}

func TestHarnessJSON(t *testing.T) {
	document, err := load(t, validLua(`subagents = {
  list = { 1, 2.5, "x", true },
  nested = { a = { b = 2 } },
  gone = nil,
  unicode = "模型 🚀",
  big = 9007199254740993,
  empty = {},
}`))
	require.NoError(t, err)
	decoder := json.NewDecoder(strings.NewReader(string(document.File.Subagents)))
	decoder.UseNumber()
	var subagents map[string]any
	require.NoError(t, decoder.Decode(&subagents))

	require.Equal(t, []any{json.Number("1"), json.Number("2.5"), "x", true}, subagents["list"])
	require.Equal(t, map[string]any{"a": map[string]any{"b": json.Number("2")}}, subagents["nested"])
	require.NotContains(t, subagents, "gone")
	require.Equal(t, "模型 🚀", subagents["unicode"])
	require.Equal(t, json.Number("9007199254740993"), subagents["big"])
	require.Equal(t, map[string]any{}, subagents["empty"])
}

func TestInvalidUTF8(t *testing.T) {
	_, err := load(t, validLua(`subagents = { s = string.char(0xFF) }`))
	require.ErrorContains(t, err, "subagents.s: string must be valid UTF-8")
}

func TestSubagentsHTMLNotEscaped(t *testing.T) {
	document, err := load(t, validLua(`subagents = { html = "<a&b>" }`))
	require.NoError(t, err)
	require.Contains(t, string(document.File.Subagents), "<a&b>")
	require.NotContains(t, string(document.File.Subagents), `\u003c`)
}

func TestLUAInitIgnored(t *testing.T) {
	requireLua(t)
	t.Setenv("LUA_INIT", `print("PWN")`)
	t.Setenv("LUA_INIT_5_5", `print("PWN2")`)
	document, err := luaconfig.LoadBytes("init.lua", []byte(validLua()))
	require.NoError(t, err)
	require.Equal(t, "ntnu/m", document.File.Model)
}

func TestHugeErrorIsCapped(t *testing.T) {
	_, err := load(t, `error(string.rep("x", 200000))`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "stderr truncated")
	require.Less(t, len(err.Error()), 70000)
}

func TestLoadBytesName(t *testing.T) {
	_, err := load(t, "return 42")
	require.ErrorContains(t, err, "init.lua must return a table")
	_, err = luaconfig.LoadBytes("custom-name", []byte("return 42"))
	require.ErrorContains(t, err, "custom-name must return a table")
	_, err = luaconfig.LoadBytes("", []byte("return 42"))
	require.ErrorContains(t, err, "init.lua must return a table")
}
