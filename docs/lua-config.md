# Lua configuration

`init.lua` is evaluated by the reference Lua 5.5 interpreter and must return one table. It is the same configuration as `settings.json`, plus `display` and `keys`. JSON remains supported.

## Resolution

| Order | Source | Missing file |
| ----- | ------ | ------------ |
| 1 | `--config <path>` | error |
| 2 | `$DOT_AGENTS_CONFIG` | error |
| 3 | `$XDG_CONFIG_HOME/dot-agents/init.lua` | falls through |
| 4 | `$XDG_CONFIG_HOME/dot-agents/settings.json` | first run, empty config |

Without `XDG_CONFIG_HOME`, the directory is `~/.config/dot-agents`. The format of an explicit file is `.lua`/`.json`, or content sniffing for any other name. `DOT_AGENTS_CONFIG` is exported to native children so they find the same `AGENTS.md`/`CLAUDE.md` directory.

## Commands

| Command | Effect |
| ------- | ------ |
| `dot-agents config path` | print resolved path and `json`/`lua` |
| `dot-agents config check` | validate; print models, providers, display, keys, warnings; exit 1 on error |
| `dot-agents config init` | write `<configdir>/init.lua` from the example, atomically, mode 0600 |
| `dot-agents config init --force` | overwrite an existing file |
| `dot-agents config example` | print the example without writing |

`config check` prints `$ENV_VAR` and `!command` key specs as written, and replaces literal API keys with `<literal>`.

## Example

```lua
-- Provider and model configuration is the settings.json schema.
local api_key = dotagents.env "NTNU_API_KEY"

local function model(id, name, context_window, thinking)
  return { id = id, name = name, contextWindow = context_window, thinking = thinking }
end

return {
  model = "ntnu/deepseek-ai/DeepSeek-V4.1-Flash",
  thinking = "high",

  providers = {
    ntnu = {
      api = "openai-responses", -- or openai-completions
      baseUrl = "https://llm.example.com/v1",
      apiKey = api_key ~= "" and api_key or "$NTNU_API_KEY",
      headers = { ["X-Example"] = "dot-agents" },
      compat = { reasoningContent = true }, -- encryptedReasoning, maxTokens
      models = {
        model("deepseek-ai/DeepSeek-V4.1-Flash", "DeepSeek V4.1 Flash", 699050, { "low", "high", "max" }),
      },
    },
  },

  subagents = { concurrency = 8, maxDepth = 2 },

  display = { theme = "auto", width = 0, compact = false, reducedMotion = false },
  keys = { send = { "enter" }, newline = { "shift+enter", "alt+enter", "ctrl+j" } },
}
```

`luaconfig.Example` is the authoritative starter; `dot-agents config example` prints it.

## Fields

| Field | Value |
| ----- | ----- |
| `model` | `provider/model`; model ids may contain `/` |
| `thinking` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` |
| `providers` | same table as JSON: `api`, `baseUrl`, `apiKey`, `headers`, `compat`, `models` |
| `subagents` | `concurrency`, `maxDepth`, `maxTasks`, `idleTimeoutMinutes`, `piBinary`, `kernelBinary`, `defaultModel`, `defaultThinking`, `defaultExtensions` |
| `display` | `theme`, `width`, `compact`, `reducedMotion`, `thinking`, `tools`, `notifications`, `keybindings` |
| `keys` | action name to a list of keys; replaces that action's defaults, `{}` disables it |

Unknown fields are errors. `prefs.Validate` normalizes the theme and clamps width to 60..200.

## Precedence

| Layer | Wins over |
| ----- | --------- |
| `display.json` (runtime settings UI) | Lua `display` and defaults |
| Lua `display` | defaults when `display.json` is absent |
| Lua `keys` / `display.keybindings` | defaults |
| `display.json` `keybindings` | Lua keys, per action |

`display.json` lives at `<layout.Home>/display.json` (`~/.pi/agent/dot-agents/display.json` by default). It is written when the settings panel changes appearance or keybindings, so it wins wholesale; delete it to let Lua `display` apply again.

## Sandbox and limits

| Available | Unavailable |
| --------- | ----------- |
| base essentials, `table`, `string`, `math`, `utf8` | `io`, `os`, `package`, `debug`, `coroutine`, `require`, `load`, `loadfile`, `dofile`, `print` |
| `dotagents.env(name)` | filesystem writes, process execution, network |
| `dotagents.merge(base, over)` | `arg`, `collectgarbage`, `warn` |
| `dotagents.home`, `dotagents.config_dir`, `dotagents.cwd`, `dotagents.version` | |

| Limit | Value |
| ----- | ----- |
| evaluation timeout | 2 s (`DOT_AGENTS_LUA` interpreter startup included) |
| source size | 8 MiB |
| table/string conversion | 32 levels, 10 000 values, 1 MiB per string |
| errors | keep `file:line` from Lua; files are never evaluated twice |

## Lua 5.5

The reference interpreter is required; older Lua is never used as a fallback.

| Item | Value |
| ---- | ----- |
| search order | `lua5.5`, `lua5.5.1`, `lua5.5.0`, `lua55`, `lua` |
| validation | each candidate must report `Lua 5.5.x` from `-v` |
| pin | `DOT_AGENTS_LUA=/path/to/lua5.5`; when set, no candidate is tried |
| missing / wrong version | `ErrNoInterpreter` / `ErrInterpreterVersion` |

Arch Linux: `pacman -S lua55`. Debian/Ubuntu: build from <https://www.lua.org/ftp/> when the distribution only packages 5.4.

## Onboarding and errors

| Situation | Behavior |
| --------- | -------- |
| config fails to load | one-line stderr warning; TUI still opens with an empty catalog and a retryable issue |
| ctrl+, or `/setup` with a Lua path | wizard runs, but save is refused: it cannot preserve functions/comments |
| refused save | issue `configuration is Lua 5.5; edit <path>`; missing file says `dot-agents config init` |
| warnings | shown as dismissible `configuration warning` issues |

Edit the file with `$EDITOR <path>` or `dot-agents config init --force` for a fresh example. JSON `settings.json` still gets the normal wizard save behavior.
