# Architecture

dot-agents has one authoritative kernel and two hosts. The standalone binary runs the kernel in-process and adds a native root agent and TUI; the pi bridge starts the same kernel as a child process and attaches the root pi extension. Kernel state, permissions and transcripts do not depend on the host.

## Components

| Component               | Responsibility                                                                                                                                         |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `cmd/dot-agents`        | CLI entry points: TUI (`chat`), hidden `kernel` and `agent`, config commands, inspection commands                                                      |
| `internal/kernel`       | Team state, root/member attach, lifecycle, mode, task board, inbox, dialogs, child processes, transcripts, records; 150 ms status coalescer            |
| `internal/api`          | Connect RPC over a private Unix socket; converts kernel calls to the generated protobuf service                                                        |
| `internal/bus`          | Bounded in-process event fan-out for subscriptions and resync                                                                                          |
| `internal/session`      | Standalone composition of config, store, kernel, socket server and root agent                                                                          |
| `internal/agent`        | Native agent loop: model turns, context governor/compaction, tool execution, policy/approvals, checkpoints, rewind, prompt, parallel read-only batches |
| `internal/runtime`      | Child process abstraction (`native` standalone, `pirpc` bridge)                                                                                        |
| `internal/client`       | Kernel client, member lease calls, team feed, transcript access, dialogs                                                                               |
| `internal/store`        | SQLite migrations, sqlc queries, FTS5 transcript search, conversation pages, compaction records, rewind truncation                                     |
| `internal/protocol`     | Model-facing tool names, schemas and guidance shared with DeepSeek Harness                                                                             |
| `internal/tools`        | Local workspace tools: read, list, glob, grep, edit, write, bash; atomic writes and spill                                                              |
| `internal/llm`          | Message model and OpenAI-compatible Responses/Completions providers                                                                                    |
| `internal/models`       | Provider/model catalogue, key resolution, child init packing, probing/validation                                                                       |
| `internal/config`       | JSON settings schema, validation, subagent settings parsing                                                                                            |
| `internal/configsource` | Resolution and loading of `init.lua`/`settings.json`, display merge                                                                                    |
| `internal/luaconfig`    | Lua 5.5 sandbox process, table decoding, example config                                                                                                |
| `internal/tui/*`        | TUI shell, app state, compositor, feature dialogs, global FTS find, accessibility toggles and render packages                                          |
| `proto/`                | Bridge/kernel protobuf contract; `bun run gen` regenerates Go and TypeScript bindings                                                                  |
| `index.ts`, `bridge/`   | Thin pi adapter: starts the kernel, attaches root, maps extension tools/events                                                                         |

## Data flow

### Standalone

1. `chatCmd` loads `configsource`, opens the SQLite store, resolves the model catalogue and starts `app.Run`.
2. The TUI calls `session.Open`. That generates a root token, creates the kernel, takes the team lease in SQLite, ensures the root agent row, clears stale children/dialogs/waits, and starts the Unix socket server.
3. `client.AttachRoot` sends the root token in the `X-Dot-Agents-Root-Token` header. The root agent (`internal/agent`) is built with a `client.Member` host and local tools.
4. A submitted prompt enters the agent queue. A turn calls the provider, streams events to the TUI, and gates every tool call through the policy before executing it locally or through the kernel.
5. The host appends the committed message to the kernel transcript. The kernel updates conversation metadata and FTS. The TUI feed turns the same message into display blocks.
6. Before a request, the context governor estimates tokens. When the threshold is crossed, an older prefix is summarized, recent turns stay exact, the summary boundary is persisted in `session_compactions`, and the full transcript remains available for display, export and rewind.
7. A delegation inserts a child agent and inbox task, then starts a native `dot-agents agent` process. The child receives its provider subset and resolved keys as JSON on stdin, attaches as a leased member, and relays lifecycle/tool events back to the kernel.

### Pi bridge

1. `bridge/session.ts` resolves the kernel binary and launcher settings.
2. `KernelProcess.start` generates a 32-byte root token and spawns `dot-agents kernel` with `DOT_AGENTS_ROOT_TOKEN`, the trusted subagent settings, the bridge entry and the launcher on stdin/environment.
3. The kernel announces its socket on stdout. The bridge connects and attaches with the root token.
4. Closing the kernel's stdin (the root pi session ended) makes the kernel stop children and exit. The kernel also stops on context cancellation or a lost lease.

### Child and mode propagation

| Step                       | Effect                                                                                                                       |
| -------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `subagent`/`subagent_fork` | Kernel inserts the child, enforces `maxDepth`/concurrency, writes a task prompt to its inbox, schedules a process            |
| Child attach               | Member attach is authorized by agent id + lease epoch; a child can claim only its own new session file                       |
| Init                       | The parent packs only the providers needed by the child; API keys travel on the child's stdin, not its environment           |
| Mode                       | `Kernel.SetMode` changes team state, applies `runtime.ModeSetter` to live native children, and new children inherit the mode |
| Plan                       | Policy denies non-read-only calls before local or kernel execution, so plan mode cannot leak changes through delegation      |
| Events                     | Native stdout records become kernel events; the root TUI/extension sees lifecycle, tool and approval events                  |

## State ownership

| State                                                                              | Owner                                                | Lifetime                                                                                |
| ---------------------------------------------------------------------------------- | ---------------------------------------------------- | --------------------------------------------------------------------------------------- |
| Teams, agents, inbox, waits, tasks, pins, receipts, journal                        | SQLite, written through kernel transactions          | Persistent                                                                              |
| Transcripts and `transcript_fts`                                                   | SQLite, kernel-authorized append/truncate            | Persistent; rewind truncates                                                            |
| Conversations (`teams`) name, summary, cwd, updated time                           | SQLite, kernel                                       | Persistent                                                                              |
| Compaction summary boundaries                                                      | SQLite `session_compactions` + agent memory          | Persistent; cleared by rewind into the summarized region                                |
| Coalesced status writes, tool labels and tool-call deltas                          | Kernel statusWriter (150 ms)                         | Flushed to SQLite; one event per dirty agent per flush                                  |
| Team mode, root attachment, live children, slot capacity, event bus, dialog timers | Kernel memory                                        | Process lifetime; mode resets to smart on restart                                       |
| Messages, queue, usage, pending approvals, grants, file checkpoints/snapshots      | Root or child `agent.Agent`                          | Agent process lifetime                                                                  |
| Feed blocks, viewport cache, modal stack, unread counts, in-memory timeline        | TUI process                                          | TUI process lifetime                                                                    |
| Per-recipient drafts, prompt history                                               | `<layout.Home>/drafts`, `<layout.Home>/history.json` | Persistent                                                                              |
| Display preferences, mouse/alt-screen/screen-reader                                | `<layout.Home>/display.json`                         | Persistent; wins over Lua display; `DOT_AGENTS_SCREEN_READER` overrides for one process |
| Config                                                                             | `init.lua` or `settings.json`                        | Persistent                                                                              |
| Workspace files                                                                    | User's project                                       | Changed by tools; rewound from checkpoints where possible                               |
| Pi session/model/settings                                                          | pi extension context and pi settings                 | Pi session lifetime                                                                     |

## Security boundary

| Item             | Enforcement                                                                                                                                                                                                                          |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Root token       | 32 random bytes, base64url; generated by `session.Open` or the bridge; only the kernel and the one root attach see it                                                                                                                |
| Root attach      | `X-Dot-Agents-Root-Token` is compared in constant time; missing/wrong token rejected; a second root attach is rejected                                                                                                               |
| Attach fields    | Root settings, bridge entry and launcher in the attach request are legacy and ignored; trusted values come from kernel options                                                                                                       |
| Socket           | Unix socket under a 0700 layout, socket mode 0600; Connect RPC; no TCP listener                                                                                                                                                      |
| Member calls     | Agent id + lease epoch; stale/fenced leases rejected; messages, interrupts, waits and transcripts are limited to the caller's subtree/session                                                                                        |
| Session claiming | A child may record only a new session file; it cannot swap an existing file or claim the team/root session                                                                                                                           |
| Shutdown         | Root-only kernel shutdown; stdin EOF/context cancellation stops all children                                                                                                                                                         |
| Tool shell       | `bash` receives the normal environment with every `DOT_AGENTS_*` variable removed and `NO_COLOR=1`; the root token, socket, lease and ID are not exposed. Windows requires Git Bash/WSL or `DOT_AGENTS_BASH`; no `cmd.exe` fallback. |
| Provider keys    | Resolved once per provider; native children get keys in their init JSON over stdin; environment references are not re-run in the child                                                                                               |
| Context files    | `AGENTS.md`/`CLAUDE.md` only from the config dir and trusted cwd ancestry; world-writable ancestors skipped; symlinks must stay inside the trusted tree                                                                              |
| Terminal text    | Model/tool-controlled text passes through `internal/textsafe` before terminal rendering, notifications and documents; SGR is kept only where styled output is intended                                                               |
| Paths            | Policy checks workspace boundary and protected paths (`~/.ssh`, `~/.aws`, `.git`, `.agents`, secrets/credentials, `.env*`, key files, and similar) before asking/allowing                                                            |
| File tools       | Regular-file checks, bounded reads, atomic writes; FIFOs/devices/sockets rejected                                                                                                                                                    |
| Notifications    | Control characters stripped, fields truncated, one OSC 9 channel plus the terminal bell, per-kind rate limit; done notices are suppressed while focused; the app hardcodes desktop notifications off                                 |

### Prompt trust

`BuildPrompt` combines a fixed base prompt, environment, kernel subagent guidance and discovered instruction files. The ancestry walk stops at the nearest git root or, without git, at the home directory. The configured directory and the working directory itself remain trusted even if world-writable; other world-writable ancestors are skipped. A symlinked context file is followed only when its real target is inside the allowed tree.

## Modes and policy

Modes are `smart` (default), `normal` (manual), `plan` and `auto`. `agent.Policy.Decide` is deterministic for a call and never reads the workspace or executes anything.

| Mode     | Read-only | Coordination | Delegation | Workspace edit/write | Safe bash | Boundary/unknown |
| -------- | --------- | ------------ | ---------- | -------------------- | --------- | ---------------- |
| `smart`  | allow     | allow        | allow      | allow                | allow     | ask              |
| `normal` | allow     | ask          | ask        | ask                  | ask       | ask              |
| `plan`   | allow     | deny         | deny       | deny                 | deny      | deny             |
| `auto`   | allow     | allow        | allow      | allow                | allow     | allow            |

`safe bash` is a conservative token parser: allow-listed readers (`rg`, `grep`, `ls`, `cat`, `head`, `tail`, `wc`, `pwd`, `echo`, `printf`, `which`, `test`, `true`, `false`), read-only `git status/log/show/diff/branch`, `go test/build/vet/fmt`, `command -v`, safe `find`, `sed -n`, and `mkdir`/`touch` inside the workspace. Shell metacharacters, mutating options, network/package/container/privilege commands and unknown first tokens ask instead of running.

| Approval behavior       | Value                                                                                                                                               |
| ----------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Scope of `Allow always` | Bash: the exact command, or a `token *` prefix that still parses as safe. Edit/write: exact file or directory `/**`; never a protected/outside file |
| Storage                 | In-memory agent grants, cleared on exit; `/permissions` lists and revokes them                                                                      |
| Queue                   | Oldest request first; one dialog; duplicate or stale call ids are no-ops                                                                            |
| Focus rule              | A permission request does not steal focus from a non-empty composer or another dialog                                                               |
| Timeout                 | 10 minutes, then deny                                                                                                                               |
| Child                   | No dialog; a request that needs approval becomes a denial result telling the child to choose a safer path or report back                            |
| Denial brake            | 3 consecutive denials or 20 in one turn pause non-read-only calls and end the turn                                                                  |
| Read-only parallelism   | Up to four read-only calls per reply; `wait_agent` and all mutating/delegating calls remain sequential                                              |

## Configuration

| Layer                                     | Loader                                        | Notes                                                                                                                                    |
| ----------------------------------------- | --------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| Explicit `--config` / `DOT_AGENTS_CONFIG` | `configsource.Load`                           | Missing file is an error; `.lua`/`.json` or content sniff; `config path/check/init` accept `--config`, `path/check` also accept `--json` |
| Default `init.lua`                        | `luaconfig.Load`                              | Preferred when present; reference Lua 5.5 child process, 2 s default timeout, sandboxed                                                  |
| Default `settings.json`                   | `config.Load`                                 | Missing file is first run; strict unknown-field validation                                                                               |
| Display                                   | `prefs.Load` + `configsource.MergeDisplay`    | `display.json` wholesale wins over Lua `display`; keybindings merge per action                                                           |
| Subagent limits                           | `config.Parse` on the trusted kernel settings | Bridge settings from pi, or the standalone config; warnings for unknown/retired fields                                                   |
| Accessibility                             | `prefs.Display` + app a11y commands           | `mouse`/`altScreen` default on, `screenReader` off; `DOT_AGENTS_SCREEN_READER=1` forces screen-reader mode without saving                |

The Lua child is isolated: no `io`, `os`, `package`, `debug`, `coroutine`, `require`, `load`, `dofile`, `loadfile` or `print`; no filesystem writes, process execution or network. Source size, conversion depth/count/bytes and evaluation time are bounded. Errors retain `file:line` and are never retried or evaluated twice. Lua `display` currently accepts the original display fields; the a11y switches are `display.json`/settings/commands only. See [lua-config.md](lua-config.md) for the schema and exact limits.

## Global search

`/find` and `/search-all` query the kernel store, not the rendered viewport: `store.SearchTranscripts` searches prose, tool calls and tool results with FTS5; `store.SearchSessions` groups hits by conversation. The dialog debounces queries, tags every result with a generation token, and pages with `limit`/`offset`; filters push down to the store where the API supports them. `/search` remains the local rendered-line search in the current transcript. FTS rows are maintained by triggers on append and rewind truncation; thinking and image data are deliberately not indexed. The generated-events boundary keeps store I/O out of Update/Render.

## Performance strategy

| Area              | Approach                                                                                                                                                                                                                                                                             |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Transcript        | Virtualized block list; render cache keyed by block/width/version/display flags/theme; immutable cached lines; O(1) LRU; height-only resizes never re-render; width variants stay cached within a bound; search highlighting is applied per draw so it never invalidates raw renders |
| Scrolling         | Anchor by block identity + line offset; follow mode at the bottom; a measurement budget stops pathological history walks                                                                                                                                                             |
| Streaming         | Live blocks are throttled and committed/streamed blocks hand over expansion state; streaming Markdown uses a fast partial renderer; committed documents use a bounded hot cache                                                                                                      |
| Tool output       | One sanitize pass at open, then lazy wrapping of source lines, bounded line-layout cache, append-only streaming fast path, windowed render and incremental search levels                                                                                                             |
| Timeline/overview | Only visible rows are rendered; per-entry line counts and visible-line caches are versioned by width/theme/filter                                                                                                                                                                    |
| Diffs             | Cheap raw scan for collapsed stats; parse only the preview prefix; expanded body cached by width/theme/version                                                                                                                                                                       |
| Export            | Markdown/HTML from source text; plain text from source fields with one reusable buffer and bounded ANSI stripping; no glamour/viewport path                                                                                                                                          |
| Store             | Indexed conversation pages; FTS5 transcript index with cwd/query filters; append-only triggers; rewind truncation keeps the index consistent                                                                                                                                         |
| Agent             | Read-only tool batches run in parallel; mutating/delegating calls keep approval order; snapshots bounded per file and per agent; O(1) warm context estimates and summary boundaries                                                                                                  |

Measured baselines and commands live in [../tests/bench/README.md](../tests/bench/README.md). Current highlights: transcript resize ~177 µs/frame, 10k timeline warm frame ~2.9 µs, 100k output open ~6.7 ms after one sanitize pass, text export 1,000 blocks ~527 µs, streaming Markdown ~355–416 µs. FTS queries at 100k rows are within the 50 ms target in the current bench snapshot (common ~26 ms, cwd-filtered ~29 ms).

## Related docs

- [TUI architecture](tui.md)
- [Lua configuration](lua-config.md)
- [Brand and minimal-text rules](brand.md)
- [Example configurations](../examples/README.md)
- [Security policy](../SECURITY.md)
- [README](../README.md)
