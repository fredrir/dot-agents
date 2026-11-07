# dot-agents

<p align="center">
  <img src="assets/banner.png" alt="dot-agents" width="640" />
</p>

dot-agents is a coding agent for the terminal. A Go kernel owns the conversation state, agent processes, permissions, transcripts and task coordination; SQLite lives at `~/.pi/agent/dot-agents/state.db`. The standalone `dot-agents` binary runs that kernel in-process and hosts a native Go agent loop behind a Bubble Tea v2 TUI. The same kernel also runs behind the pi bridge: the bridge starts one kernel per root pi session, and the kernel exits when that session ends.

Two hosts share one kernel contract. Standalone, `dot-agents` opens the TUI, keeps its own model/provider catalogue and starts native child agents as `dot-agents agent` processes. Inside pi, `index.ts` and `bridge/` are a thin adapter over the pi extension API; they start `dot-agents kernel`, attach as the single root, and expose the kernel's agent tools to pi. Kernel state and security do not depend on which host started it.

The interface follows the project's minimal-text rule: show state and the next action, prefer short labels over prose, and keep decoration out of the way. See [docs/brand.md](docs/brand.md) for the name, voice, color and layout rules.

| Item           | Value                                                                                        |
| -------------- | -------------------------------------------------------------------------------------------- |
| Kernel         | `cmd/dot-agents`, `internal/kernel`, `internal/api` over a private Unix socket               |
| State          | SQLite at `~/.pi/agent/dot-agents/state.db` (override the layout with `PI_CODING_AGENT_DIR`) |
| Standalone TUI | `internal/tui/app` and sibling packages; native agent `internal/agent`                       |
| Bridge         | `index.ts`, `bridge/`; runs inside pi on Node.js                                             |
| Config         | `init.lua` (Lua 5.5) or `settings.json`; see [docs/lua-config.md](docs/lua-config.md)        |
| Requirements   | Go 1.27.3+ to build; Lua 5.5 only when using `init.lua`                                      |

## Install and run

```sh
go install ./cmd/dot-agents     # installs dot-agents from this checkout
bun run build                   # or: builds bin/dot-agents
```

| Command                                            | Effect                                                                                       |
| -------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `dot-agents`                                       | New conversation in the current directory                                                    |
| `dot-agents -c`                                    | Continue the latest conversation recorded for the current directory                          |
| `dot-agents --resume <id>`                         | Resume a conversation by id or unique prefix                                                 |
| `dot-agents --model provider/model`                | Override the configured model                                                                |
| `dot-agents --thinking <level>`                    | Override the configured thinking level                                                       |
| `dot-agents --config <path>`                       | Use an explicit Lua or JSON configuration                                                    |
| `dot-agents config path [--config PATH] [--json]`  | Print the resolved configuration path and format                                             |
| `dot-agents config check [--config PATH] [--json]` | Validate and print the effective configuration without literal API keys; exit 1 when invalid |
| `dot-agents config init [--config PATH] [--force]` | Write a commented `init.lua` example (mode 0600); `--force` overwrites                       |
| `dot-agents config example`                        | Print the example without writing a file                                                     |

Inspection commands:

| Command                             | Effect                              |
| ----------------------------------- | ----------------------------------- |
| `dot-agents ls [--team ID] [--all]` | List teams and agents               |
| `dot-agents context <agent>`        | Show what an agent's model receives |
| `dot-agents pin <agent> <text>...`  | Pin text into an agent's context    |
| `dot-agents unpin <agent> <id>`     | Remove a pin                        |
| `dot-agents pins <agent>`           | List an agent's pins                |

Native children are launched by the kernel as `dot-agents agent`; they are not a user-facing command. `dot-agents kernel` and `dot-agents agent` are hidden implementation details. The config commands accept the same `--config`/`DOT_AGENTS_CONFIG` resolution as the TUI; `config example` has no flags.

### Platforms

| Platform     | Notes                                                                                                                                                                                                               |
| ------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Linux, macOS | Native build; `bash` is found at `/bin/bash`, `/usr/bin/bash`, `/usr/local/bin/bash` or on `PATH`                                                                                                                   |
| Windows      | Native build; the shell tool needs a POSIX bash (Git Bash or WSL) on `PATH`, or `DOT_AGENTS_BASH` pointing at `bash.exe`. Terminal bell/OSC notifications work in Windows Terminal; desktop notifications stay off. |
| Lua          | Any platform with a native Lua 5.5 executable on `PATH`, or `DOT_AGENTS_LUA` pinned to one. On Windows, use a native Lua 5.5 build (not a 5.4 `lua.exe`).                                                           |

The CI cross-compiles linux/amd64+arm64, darwin/amd64+arm64 and windows/amd64+arm64. Runtime shell execution still requires a POSIX bash; nothing falls back to `cmd.exe` or PowerShell.

## Configuration

Resolution order:

| Order | Source                                                                                 | Missing file                    |
| ----- | -------------------------------------------------------------------------------------- | ------------------------------- |
| 1     | `--config <path>`                                                                      | error                           |
| 2     | `$DOT_AGENTS_CONFIG`                                                                   | error                           |
| 3     | `$XDG_CONFIG_HOME/dot-agents/init.lua`, else `~/.config/dot-agents/init.lua`           | falls through                   |
| 4     | `$XDG_CONFIG_HOME/dot-agents/settings.json`, else `~/.config/dot-agents/settings.json` | first run: welcome and `/setup` |

`init.lua` is preferred whenever it exists. A missing default `settings.json` is not an error: the TUI opens with the welcome screen and an empty catalogue. An explicitly requested file is always required. The format of an explicit file is selected by `.lua`/`.json`, or by content sniffing for an extensionless name. JSON remains supported.

### Lua 5.5

Lua configuration is evaluated by the reference Lua 5.5 interpreter in a short-lived sandbox process. There is no fallback to older Lua.

| Item                    | Value                                                                         |
| ----------------------- | ----------------------------------------------------------------------------- |
| Search order            | `lua5.5`, `lua5.5.1`, `lua5.5.0`, `lua55`, `lua`                              |
| Validation              | the candidate must report `Lua 5.5.x` from `-v`                               |
| Pin                     | `DOT_AGENTS_LUA=/path/to/lua5.5`; when set, no candidate is tried             |
| Install (Arch)          | `pacman -S lua55`                                                             |
| Install (Debian/Ubuntu) | build from <https://www.lua.org/ftp/> when the distribution only packages 5.4 |

`DOT_AGENTS_CONFIG` is exported to native children so they find the same `AGENTS.md`/`CLAUDE.md` directory. The loader timeout, sandbox and error behavior are documented in [docs/lua-config.md](docs/lua-config.md).

### JSON example

```json
{
  "model": "ntnu/deepseek-ai/DeepSeek-V4.1-Flash",
  "thinking": "high",
  "providers": {
    "ntnu": {
      "api": "openai-responses",
      "baseUrl": "https://llm.example.com/v1",
      "apiKey": "!op read op://Private/ntnu/key",
      "models": [
        {
          "id": "deepseek-ai/DeepSeek-V4.1-Flash",
          "name": "DeepSeek V4.1 Flash",
          "contextWindow": 699050,
          "thinking": ["low", "high", "max"]
        }
      ]
    }
  },
  "subagents": { "maxDepth": 1 }
}
```

| Field               | Value                                                                                                                                           |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `api`               | `openai-responses` or `openai-completions`                                                                                                      |
| `baseUrl`           | Provider base URL, including any `/v1` prefix                                                                                                   |
| `apiKey`            | Literal, `$ENV_VAR`, or `!command`; see secrets below                                                                                           |
| `compat`            | `reasoningContent`, `encryptedReasoning`, `maxTokens`                                                                                           |
| `models[].thinking` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`; `off` cannot be listed as a model level                                              |
| `subagents`         | `concurrency`, `maxDepth`, `maxTasks`, `idleTimeoutMinutes`, `piBinary`, `kernelBinary`, `defaultModel`, `defaultThinking`, `defaultExtensions` |

Secrets are resolved once per provider. A `$ENV_VAR` reference reads the environment; a `!command` reference runs through `/bin/sh -c` with a 30-second timeout. Resolved keys are sent to native children over stdin, never through their environment.

`config check --json` prints a machine-readable report with `valid`, `errors`, warnings and a masked key field; `config path --json` prints `path` and `format`. Literal API keys are never printed.

`AGENTS.md` and `CLAUDE.md` from the configuration directory and the trusted part of the working directory's ancestry join the system prompt. Ancestors stop at the nearest git root (or the home directory); world-writable ancestors are skipped unless they are the working directory or configuration directory. Context-file symlinks are restricted to the same trusted tree.

### Display and key precedence

| Layer                                     | Wins over                              |
| ----------------------------------------- | -------------------------------------- |
| `display.json` written by the settings UI | Lua `display` and defaults             |
| Lua `display`                             | defaults when `display.json` is absent |
| Lua top-level `keys`                      | Lua `display.keybindings` and defaults |
| `display.json` `keybindings`              | Lua `keys`, per action                 |

`display.json` lives at `~/.pi/agent/dot-agents/display.json` by default. Delete it to let the Lua `display` section apply again. The settings panel (`ctrl+,` or `/settings`) edits appearance and keybindings and writes this file atomically with mode 0600. It also stores the runtime accessibility switches `mouse`, `altScreen` and `screenReader` (mouse and alternate screen default on; screen reader defaults off). `DOT_AGENTS_SCREEN_READER=1` forces the screen-reader presentation for one process without saving it. Lua `display` currently accepts the theme, width, compact, reduced-motion, thinking/tools/notifications and keybinding fields; use `display.json`, the settings panel or `/mouse`, `/alt-screen` and `/screen-reader` for the a11y switches.

## Keybindings

Defaults from `internal/tui/keymap`. `mode` has two bindings: `alt+m` is the portable default; `ctrl+m` is an alias for terminals with the Kitty keyboard protocol (plain terminals report it as enter). `esc` is shared by cancel and back; the first binding in the map's precedence order wins.

| Default                  | Action                                                                   |
| ------------------------ | ------------------------------------------------------------------------ |
| `enter`                  | Send now (steer a working agent at its next step)                        |
| `shift+enter`, `ctrl+j`  | Insert newline                                                           |
| `alt+enter`              | Hold until the current turn settles; send now when the recipient is idle |
| `alt+up`                 | Recall the newest held message, or edit the newest queued message        |
| `esc`                    | Cancel current turn; leave a subagent view; close search/completion      |
| `ctrl+d`                 | Quit                                                                     |
| `ctrl+c`                 | Clear composer, close dialog, interrupt recipient, or quit               |
| `?`                      | Help                                                                     |
| `/`                      | Slash-command palette (prefix; only on an empty composer)                |
| `ctrl+k`                 | Filtered command palette                                                 |
| `alt+x`                  | Dismiss the latest issue                                                 |
| `shift+tab`              | Cycle thinking level                                                     |
| `ctrl+r`                 | Searchable prompt history                                                |
| `ctrl+f`                 | Search the rendered transcript                                           |
| `n`                      | Next search match                                                        |
| `N`                      | Previous search match                                                    |
| `ctrl+t`                 | Toggle thinking blocks                                                   |
| `ctrl+o`                 | Toggle tool output                                                       |
| `ctrl+e`                 | Expand all tool blocks                                                   |
| `ctrl+x`                 | Open the selected or newest tool output viewer                           |
| `ctrl+g`                 | Agents overview                                                          |
| `ctrl+y`                 | Timeline                                                                 |
| `alt+m` (`ctrl+m` alias) | Cycle smart → plan → auto → normal                                       |
| `alt+p`                  | Plan mode                                                                |
| `alt+w`                  | Rewind                                                                   |
| `alt+s`                  | Sessions browser                                                         |
| `alt+e`                  | Export transcript                                                        |
| `ctrl+,`                 | Preferences                                                              |
| `ctrl+up`                | Scroll up                                                                |
| `ctrl+down`              | Scroll down                                                              |
| `pgup`                   | Page up                                                                  |
| `pgdown`                 | Page down                                                                |
| `ctrl+end`               | Scroll to bottom / follow output                                         |
| `ctrl+q`                 | Edit the newest queued message                                           |
| `alt+r`                  | Retry the latest failed operation/issue                                  |
| `alt+a`                  | Attach a workspace file                                                  |
| `!`                      | Direct shell command (prefix; only on an empty composer)                 |
| `alt+v`                  | External editor                                                          |
| `tab`                    | Complete a path / cycle completion candidates                            |
| `alt+c`                  | Copy the selected block or newest assistant reply                        |
| `alt+i`                  | Interrupt the current recipient                                          |

All of these actions are configurable. `/` and `!` are prefix characters rather than stand-alone actions: the app checks them while composing a prompt. There are deliberately no `ctrl+shift+letter` defaults: without the Kitty protocol most terminals report them as the unshifted ctrl chord. Use `alt+letter` where a plain ctrl chord is already taken. Override actions in Lua `keys` or `display.json` `keybindings`; an empty list disables an action.

`enter` sends immediately, which steers a working agent at its next step. `alt+enter` is the explicit hold/queue action: it keeps the message in app state and submits it when the recipient's turn settles. An idle recipient has no turn to wait for, so the hold action sends immediately. `alt+up` pulls the newest held message back into the composer first, and falls back to the live queued-message edit when nothing is held locally.

## Commands

| Command                | Effect                                                                                                                                                                  |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `/model`               | Pick a configured provider/model                                                                                                                                        |
| `/thinking`            | Pick a thinking level                                                                                                                                                   |
| `/agents`              | Open the team overview and switch transcript                                                                                                                            |
| `/resume`              | Pick a recent conversation and resume it                                                                                                                                |
| `/new`                 | Start a new conversation                                                                                                                                                |
| `/mode`                | Cycle smart → plan → auto → normal                                                                                                                                      |
| `/plan`                | Enter plan mode                                                                                                                                                         |
| `/sessions`            | Browse conversations with search, project filter, paging and rename                                                                                                     |
| `/setup`               | Open the model setup wizard                                                                                                                                             |
| `/settings`            | Open preferences: theme, reading width, display toggles, accessibility, model setup and keybindings                                                                     |
| `/permissions`         | Show the pending approval, or inspect/revoke standing grants                                                                                                            |
| `/queue`               | Edit the newest live queued message; `alt+up` recalls a held one                                                                                                        |
| `/retry`               | Retry the latest failed operation/issue                                                                                                                                 |
| `/dismiss`             | Dismiss the latest issue (`alt+x`)                                                                                                                                      |
| `/history`             | Search submitted prompts and insert one                                                                                                                                 |
| `/search`              | Search rendered lines in the current transcript (`ctrl+f`)                                                                                                              |
| `/find`, `/search-all` | Search all transcripts with FTS5; grouped-by-conversation mode, project filter, and agent/role/session filters on individual hits; paging and generation-tagged results |
| `/copy`                | Copy the selected block or newest assistant reply                                                                                                                       |
| `/output`              | Open the tool output viewer                                                                                                                                             |
| `/rewind`              | Rewind conversation only, or code and conversation                                                                                                                      |
| `/timeline`            | Full timeline of agent activity                                                                                                                                         |
| `/export`              | Export the transcript                                                                                                                                                   |
| `/attach`              | Attach a workspace file                                                                                                                                                 |
| `/shell`               | Explain direct shell input (`!command`)                                                                                                                                 |
| `/editor`              | Open the composer in `$VISUAL`/`$EDITOR`/`nano`                                                                                                                         |
| `/theme`               | Open the theme row in preferences                                                                                                                                       |
| `/width`               | Open the reading-width row in preferences                                                                                                                               |
| `/compact`             | Toggle compact transcript density (display only, not context compaction)                                                                                                |
| `/toggle-thinking`     | Show or hide thinking blocks                                                                                                                                            |
| `/toggle-tools`        | Show or hide tool output                                                                                                                                                |
| `/screen-reader`       | Toggle the linear, labelled screen-reader presentation                                                                                                                  |
| `/mouse`               | Toggle mouse reporting                                                                                                                                                  |
| `/alt-screen`          | Toggle the alternate screen                                                                                                                                             |
| `/help`                | Keybinding and command reference                                                                                                                                        |
| `/quit`                | Quit                                                                                                                                                                    |

Feature commands registered by the app replace built-in placeholders with the same value; the list above is the merged registry.

Two different searches are intentional. `/search` (`ctrl+f`) searches the rendered lines of the current transcript and uses `n`/`N` to step through matches. `/find` and `/search-all` query the SQLite FTS5 transcript index across conversations and agents; `ctrl+g` groups results by conversation, `tab` moves filters, `enter` opens a conversation or reveals the matching text, and the dialog reports when results are capped.

Context compaction is automatic. Before a request, the agent estimates tokens; when the threshold is crossed it summarizes an older prefix, keeps recent turns exact, persists the summary boundary, and preserves the full transcript for display, export and rewind. The TUI shows the context meter near the limit. There is no manual compaction command; `/compact` toggles transcript density only.

## Modes and permissions

`smart` is the default for new TUI, kernel and native-child sessions. The visible mode is propagated through `Session.SetMode` to the kernel: new children start in it, and live native children receive it before their next tool call.

| Mode              | Tool behavior                                                                                                                                                                            |
| ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `smart` (default) | Allows read-only tools, agent coordination, delegation, edits/writes inside the workspace, and allow-listed safe bash. Asks at the workspace boundary and for unknown/unparseable calls. |
| `normal` (manual) | Allows read-only tools; asks before every mutating, delegating, coordination or unclassified call.                                                                                       |
| `plan`            | Allows read-only tools only. Mutations, delegation, coordination and kernel state changes become a synthetic `plan mode` tool result. A tool already running is not stopped.             |
| `auto`            | Allows every tool without asking.                                                                                                                                                        |

| Item            | Behavior                                                                                                                                                                                                                                                                                            |
| --------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Approval dialog | Requests are queued and shown one at a time. `y` allows once, `a` allows always with the derived scope, `n`/`esc` denies. `D` denies and prefills a rejection note in the composer. `tab`/`left`/`right` select Allow once / Always allow / Deny (starts on Deny); `enter` activates the selection. |
| Focus           | An approval does not steal focus while the composer has a draft or another dialog is open. It stays queued; `/permissions` opens it.                                                                                                                                                                |
| Grants          | `Allow always` creates a scoped in-memory grant: exact or token-prefix bash, an exact path, or a directory `/**` for edits/writes. Grants are not persisted and never widen a protected or outside path. `/permissions` lists and revokes them.                                                     |
| Timeout         | An unanswered request times out after 10 minutes and becomes a denial. Cancellation, handler errors and invalid decisions also deny.                                                                                                                                                                |
| Denial brake    | Three consecutive denials, or twenty denials in one turn, pause further non-read-only calls and end the turn cleanly.                                                                                                                                                                               |
| Children        | A native child has no dialog. A request that needs approval becomes a denial asking it to choose a safer approach or report back.                                                                                                                                                                   |
| Mode switch     | Switching to `auto` allows pending approvals once; switching to `plan` denies them. Switching to `smart`/`normal` leaves them queued.                                                                                                                                                               |
| Parallel tools  | Read-only tool batches may run with up to four workers; mutating, delegating and `wait_agent` calls stay sequential in call order.                                                                                                                                                                  |

Policy details live in [docs/architecture.md](docs/architecture.md); the TUI contract is in [docs/tui.md](docs/tui.md).

## Features

| Area          | Includes                                                                                                                                                                                                                                                                                                                                                                 |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Welcome       | At most three lines: wordmark and version, then either the model/thinking/project, the first-run state or an opening session, and the primary action plus help. Configuration errors and warnings stay in the issue banner above the composer                                                                                                                                                            |
| Composer      | Multiline editing, normalized paste, undo/redo (bounded snapshots), per-recipient drafts (debounced writes), persisted searchable prompt history, external editor, workspace file/image attachments, `!shell` input, path completion, steer (`enter`) vs hold/queue (`alt+enter`), queue recall (`alt+up`), live queued-message edit, retry, and send/interrupt controls |
| Transcript    | Tool cards with categories and state, unified-diff rendering, thinking blocks, expand/collapse with per-block overrides, selected-block copy, rendered-line search with `n`/`N`, full output viewer with its own search and copy, and the context meter near the limit                                                                                                   |
| Global search | `/find` and `/search-all` query the FTS5 transcript ledger across conversations and agents; grouped-by-conversation mode, project filter, agent/role/session filters on individual hits, paging and generation-tagged results                                                                                                                                            |
| Context       | Automatic token estimate and summary boundaries; recent turns stay exact, the full transcript remains for display/export/rewind, and an active compaction can be undone through the agent host API                                                                                                                                                                       |
| Sessions      | Automatic names and previews from the first human turn and assistant reply, configurable project filter, search, paging, rename, resume, and `-c`/`--resume`                                                                                                                                                                                                             |
| Rewind        | Conversation-only truncation at safe user-turn boundaries, or code + conversation restoration from file checkpoints; a reply with several mutating calls rewinds as a unit; bash and oversized files are marked irreversible; rewinding into a summarized region clears the boundary                                                                                     |
| Agents        | Tree overview with status, tool, usage/context and unread counts, transcript switching, chronological timeline with per-agent filter, and completion/failure/input notifications                                                                                                                                                                                         |
| Export        | Markdown, plain text or standalone HTML; optional thinking and tool sections; timestamped safe filename; source text, not ANSI screen renders                                                                                                                                                                                                                            |
| Display       | Auto/dark/light theme from the terminal background, truecolor/ANSI256/ANSI fallback, `NO_COLOR`/`CLICOLOR=0`/`TERM=dumb`, compact density, reduced motion, reading width 60–200 (or auto/108), notification toggle, screen-reader mode, mouse and alternate-screen toggles, keybinding editor                                                                            |
| Config        | JSON or Lua 5.5, `config check/path/init/example` with `--config`/`--json` where applicable, provider/model catalog, display/keys layers, `AGENTS.md`/`CLAUDE.md` context                                                                                                                                                                                                |

Attachments: images up to 12 MiB are embedded as data URLs; non-image files up to 64 KiB are sent as text; larger or binary files become a metadata note. Child agents only receive text, so attachments to a child carry a note instead of bytes.

### Accessibility

| Feature                    | Behavior                                                                                                                                                                                          |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Screen reader              | `/screen-reader` or the settings toggle switches to a linear, labelled, non-animated presentation with ASCII-safe glyphs; `DOT_AGENTS_SCREEN_READER=1` forces it for one process and is not saved |
| Mouse and alternate screen | `/mouse` and `/alt-screen` (and settings) toggle terminal mouse reporting and the alternate screen; both default on                                                                               |
| Color                      | `NO_COLOR`, `CLICOLOR=0` and `TERM=dumb` remove color while keeping bold/italic; theme auto follows the terminal background                                                                       |
| Motion and density         | Reduced motion freezes spinners; compact display removes inter-block gaps and shrinks tool previews without hiding state                                                                          |
| Reading width              | Auto (108-cell default, clamped to the terminal) or explicit 60–200 cells; settings step by 4                                                                                                     |

## Performance

The TUI keeps work proportional to the visible window. The transcript viewport caches block renders by block identity, width, version, theme and display flags, uses an O(1) LRU, and only measures blocks crossed by a scroll. The output viewer wraps source lines lazily, the timeline and overview virtualize their rows, streaming Markdown uses a throttle and a fast partial renderer, and text export reads source fields instead of rendering the viewport. Kernel tool/status writes are coalesced into one SQLite transaction per 150 ms per dirty agent, so high-frequency tool events do not serialize the UI. FTS `/find` queries run in `tea.Cmd`s with generation-tagged results.

Measured on 2026-11-07, AMD Ryzen 7 9800X3D (16 logical CPUs), linux/amd64, Go 1.27.3, `-benchmem`; the table uses `-benchtime=200ms` for the long suites, and ratios remain representative of the default 1 s run.

| Path                                                         |         Current | Previous baseline / ratio                 |
| ------------------------------------------------------------ | --------------: | ----------------------------------------- |
| Transcript resize (500 mixed blocks, four widths/heights)    |    177 µs/frame | 961 µs; ~5.4x faster                      |
| Warm frame over 2,000 user blocks                            |     69 µs/frame | —                                         |
| Tool output, 100k lines: `New` / first rendered frame        | 6.5 ms / 6.7 ms | 158.8 ms and 215 MB for eager wrapping    |
| Timeline, 10k entries, warm frame                            |          2.9 µs | 117.6 ms before virtualization            |
| Markdown streaming, 8 KiB base + 32/512/4096 B delta         |      355–416 µs | 17.6–18.1 ms; ~44–50x faster              |
| Plain-text export, 1,000 blocks                              |          527 µs | 178.8 ms/110 MB; ~340x faster             |
| Store conversation page / page with search                   | 270 µs / 386 µs | —                                         |
| Warm app-shell frame, 100×30 / 200×60                        | 264 µs / 498 µs | —                                         |
| FTS transcript search, 100k rows: common term / cwd-filtered |   26 ms / 29 ms | within the 50 ms target; see bench README |

Commands:

| Task                           | Command                                                                                        |
| ------------------------------ | ---------------------------------------------------------------------------------------------- |
| Benchmarks and smoke paths     | `go test -bench . -benchmem ./tests/bench ./tests/tui/... ./tests/store`                       |
| Smoke paths                    | `go test ./tests/bench/...`                                                                    |
| App shell                      | `go test -run '^$' -bench 'BenchmarkAppShell' -benchmem ./tests/bench`                         |
| Legacy app benches (build tag) | `go test -tags appbench -bench . -benchmem ./tests/bench`                                      |
| One benchmark                  | `go test -run '^$' -bench BenchmarkTimelineRender -benchmem ./tests/tui/agentsview`            |
| CPU profile                    | `go test -run '^$' -bench BenchmarkMarkdownRender100KB -cpuprofile /tmp/cpu.out ./tests/bench` |
| Profile top                    | `go tool pprof -top -nodecount=20 /tmp/cpu.out`                                                |

Numbers are baselines, not CI thresholds. Full tables, hotspots and profiling notes are in [tests/bench/README.md](tests/bench/README.md).

## Troubleshooting

| Symptom                                                    | What to do                                                                                                                                                                                                                                                                                                                                   |
| ---------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Lua 5.5 interpreter not found` or `Lua 5.5 required`      | Install Lua 5.5, or set `DOT_AGENTS_LUA` to a `lua5.5` executable. `dot-agents config check` shows the error.                                                                                                                                                                                                                                |
| `init.lua` fails to load                                   | The TUI still opens with a persistent, dismissible issue and an empty catalogue. Fix the file and restart; `dot-agents config check` gives the path:line error. `/setup` refuses to save Lua so it cannot destroy functions/comments.                                                                                                        |
| Need a fresh Lua config                                    | `dot-agents config init` writes an example; add `--force` to overwrite. `dot-agents config path` prints the file actually in use.                                                                                                                                                                                                            |
| JSON wizard does not apply                                 | If `init.lua` exists it takes precedence. Point `--config` at `settings.json`, or edit/remove `init.lua` deliberately.                                                                                                                                                                                                                       |
| Approval seems stuck                                       | Check `/permissions`; an approval is deferred while a dialog is open or the composer has text. Switch to `auto` to allow pending requests once, or `plan` to deny them. Unanswered requests time out after 10 minutes.                                                                                                                       |
| Kernel exits immediately                                   | It requires `DOT_AGENTS_ROOT_TOKEN` and a valid team/cwd when started directly. Only the bridge or `session.Open` should start it. Do not print or pass the token to tools.                                                                                                                                                                  |
| Notifications do not appear                                | Enable notifications in preferences. The app uses the terminal bell and one OSC 9 sequence, rate-limits each kind to one notice per 3 seconds, suppresses done notices while focused, and leaves desktop notifications off.                                                                                                                  |
| Keys do not match the docs                                 | `ctrl+m` is an alias that only works with the Kitty keyboard protocol; use `alt+m`. The palette (`ctrl+k`), issue dismiss (`alt+x`) and thinking level (`shift+tab`) are normal configurable actions. `ctrl+shift+letter` defaults are intentionally avoided. Rebind in `init.lua` `keys` or `display.json`, then `dot-agents config check`. |
| Display changes do not survive Lua / a11y does not persist | `display.json` wins over Lua `display`. Delete `~/.pi/agent/dot-agents/display.json` to return to Lua/defaults. `DOT_AGENTS_SCREEN_READER=1` intentionally overrides the saved screen-reader setting for one process.                                                                                                                        |
| Bash tool fails on Windows                                 | Install Git Bash or WSL and put `bash.exe` on `PATH`, or set `DOT_AGENTS_BASH` to the bash executable. dot-agents does not fall back to `cmd.exe` or PowerShell.                                                                                                                                                                             |
| Screen reader output looks wrong                           | Use `/screen-reader` (or the settings toggle) for the linear presentation; `DOT_AGENTS_SCREEN_READER=1` forces it. Lua `display` does not accept the a11y switches; use `display.json` or the commands.                                                                                                                                      |

## Project docs and policies

| Document                                         | Contents                                                                                                                                      |
| ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| [docs/architecture.md](docs/architecture.md)     | Components, data flow, state ownership, security boundary, modes/policy, configuration, compaction, FTS and performance strategy              |
| [docs/tui.md](docs/tui.md)                       | Layout, focus/modal contract, rendering pipeline and virtualization, themes/accessibility, keymap/preferences, adding a dialog, tests/goldens |
| [docs/lua-config.md](docs/lua-config.md)         | Lua schema, sandbox, resolution, display/key precedence and interpreter discovery                                                             |
| [docs/brand.md](docs/brand.md)                   | Name, voice, mark, color, typography, minimal-text rules and assets                                                                           |
| [examples/README.md](examples/README.md)         | Runnable Lua/JSON configurations and validation commands                                                                                      |
| [tests/bench/README.md](tests/bench/README.md)   | Benchmark commands, environment, current baselines, hotspots and profiling                                                                    |
| [SECURITY.md](SECURITY.md)                       | Vulnerability reporting and security scope                                                                                                    |
| [LICENSE](LICENSE)                               | MIT license                                                                                                                                   |
| [NOTICE](NOTICE)                                 | DeepSeek Harness attribution for the model-facing protocol text                                                                               |
| [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) | Go and JavaScript dependency licenses                                                                                                         |

dot-agents is MIT licensed. The tool names, schemas and guidance text in `internal/protocol` are copied from DeepSeek Harness under its MIT license and must stay verbatim; see [NOTICE](NOTICE). The generated dependency list is checked with `scripts/gen-notices.sh --check`.
