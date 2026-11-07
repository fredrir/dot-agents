# Examples

Runnable configurations for dot-agents. Start with `init.minimal.lua`; copy it
and edit the provider block. Commands below assume the repository root. Full
schema and sandbox details: [docs/lua-config.md](../docs/lua-config.md).

| File               | Shows                                                                                                 |
| ------------------ | ----------------------------------------------------------------------------------------------------- |
| `init.minimal.lua` | One local OpenAI-compatible provider and model; recommended start                                     |
| `init.lua`         | Env key and base URL, `dotagents.merge`, two models, reasoning replay, subagents, display, key remaps |
| `init.team.lua`    | Concurrency, depth, task and idle limits, default model and thinking for subagents                    |
| `settings.json`    | The minimal setup as JSON; Lua and JSON are interchangeable                                           |
| `AGENTS.md`        | Project instructions picked up from the config directory and the working directory's ancestry         |

## Copy

```sh
cfg="${XDG_CONFIG_HOME:-$HOME/.config}/dot-agents"
mkdir -p "$cfg"
cp examples/init.minimal.lua "$cfg/init.lua"
chmod 600 "$cfg/init.lua"
dot-agents config check
```

`dot-agents config init` writes the built-in example; `--force` replaces an
existing `init.lua`. Editing a copied example keeps the comments and logic.

## Validate

```sh
dot-agents config check --config examples/init.lua
dot-agents config check --config examples/init.team.lua
dot-agents config check --config examples/settings.json
dot-agents config check --config examples/settings.json --json
```

`config check` prints models, providers, display and keys; literal API keys are
masked as `<literal>`. `config path`, `config check` and `config init` accept
`--config PATH`; `config example` has no flags. `--json` prints the machine-readable
report from `config path` or `config check`.

| Requirement | Detail                                                                                           |
| ----------- | ------------------------------------------------------------------------------------------------ |
| Lua         | Reference Lua 5.5 (`lua5.5`, Arch: `pacman -S lua55`); pin with `DOT_AGENTS_LUA=/path/to/lua5.5` |
| JSON        | No interpreter needed                                                                            |
| Editor      | Any editor; `dot-agents config check` is the validator                                           |

## Precedence

| Order | Source                                      | Note                                                               |
| ----- | ------------------------------------------- | ------------------------------------------------------------------ |
| 1     | `--config <path>` or `$DOT_AGENTS_CONFIG`   | applies to `chat`, `config path`, `config check` and `config init` |
| 2     | `$XDG_CONFIG_HOME/dot-agents/init.lua`      | wins over `settings.json` when both exist                          |
| 3     | `$XDG_CONFIG_HOME/dot-agents/settings.json` | first run, empty config                                            |
| 4     | `~/.pi/agent/dot-agents/display.json`       | replaces Lua `display` wholesale; keybindings merge per action     |

Without `XDG_CONFIG_HOME`, the directory is `~/.config/dot-agents`.

## Security

| Item         | Rule                                                                                                                                                                                |
| ------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Lua config   | Trusted code. `io`, `os`, `require`, `load`, filesystem writes and networking are absent, but `dotagents.env` reads any environment variable. Only use files you wrote or reviewed. |
| API keys     | Prefer `"$VAR"` or `"!command"`. A command runs through `/bin/sh -c` as your user, once per provider. A literal key is stored in the file.                                          |
| File mode    | Keep the config at `0600`. `config init` does this; `cp` does not, so run `chmod`.                                                                                                  |
| Check output | `config check` prints `$VAR` and `!command` specs as written and hides literal keys, but it still prints provider URLs and headers.                                                 |

## Schema notes

| Limit              | Detail                                                                                                                 |
| ------------------ | ---------------------------------------------------------------------------------------------------------------------- |
| No per-agent roles | `agentScope` and `agentOverrides` were retired. Subagents fall back to `subagents.defaultModel` and `defaultThinking`. |
| Fixed key actions  | `keys` accepts the actions in `internal/tui/keymap`; function keys such as `F1` are rejected.                          |
| Model thinking     | A model's `thinking` list cannot contain `off`; top-level `thinking` can.                                              |
| Unknown fields     | Top-level and provider fields are errors; unknown `subagents` fields are warnings.                                     |
