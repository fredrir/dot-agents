## Runtime

- The Go kernel (`cmd/dot-agents`, `internal/`) owns all state, processes and concurrency. SQLite is at `~/.pi/agent/dot-agents/state.db` (paths derive from `PI_CODING_AGENT_DIR` when set).
- `index.ts` and `bridge/` are a thin adapter that runs inside pi on Node.js (loaded by jiti). Keep logic in Go; the bridge only touches the pi API and the kernel socket.
- The bridge generates the root token and spawns `dot-agents kernel` per pi session. The kernel exits on stdin EOF, context cancellation or lost lease.
- Configuration in the pi host comes from pi's `settings.json` under `subagents`, read through `pi.getSettings()` and validated in `internal/config`.
- Model-facing tool names, schemas and guidance in `internal/protocol` are copied verbatim from DeepSeek Harness (see `NOTICE`); do not reword them.

## Standalone

- `dot-agents` (`cmd/dot-agents/chat.go`) loads `internal/configsource`, opens the store, runs the kernel in-process (`internal/session`) and a native root agent (`internal/agent`) behind the Bubble Tea v2 TUI (`internal/tui`).
- Native children are `dot-agents agent` processes (`internal/runtime/native`). The agent loop reaches the kernel only through `agent.Host`, implemented over the socket by `internal/client`; children receive provider config and resolved keys as an init record on stdin.
- Providers live in `internal/llm` (`openai` Responses/Completions adapters), resolved from `init.lua` or `settings.json` by `internal/models`. Native transcripts are kernel-owned rows in `transcripts` with an FTS5 search index (`transcript_fts`); checkpoints and rewind are agent state plus transcript truncation. Compaction boundaries are persisted in `session_compactions` and applied only to the model-facing view; the full transcript remains.
- Kernel writes for agent status/tool labels are coalesced by `internal/kernel/status.go` (150 ms, one transaction and one publish per dirty agent). `transcript_fts` is maintained by triggers and supports `/find`/`/search-all` across conversations; `/search` is the local rendered-line path in `internal/tui/find`/`searchui.go`.
- Kernel/team mode is `smart` by default, with `normal`, `plan` and `auto`. `Session.SetMode` propagates it to live native children and new children; plan mode is enforced in the agent policy before local or kernel tools.
- TUI layers: `ui` composites windows on a reusable cell canvas; `overlay` defines the focused modal contract; `transcript` is a virtualized block list with a render cache; `app` owns state, feature registries, dialogs, global find and wiring. Feature packages include composer/input, markdown, output viewer, agents view, sessions, find, diff, export, theme, notify, prefs and keymap.
- `internal/configsource` resolves JSON/Lua and merges display layers; `internal/luaconfig` evaluates `init.lua` in a sandboxed Lua 5.5 child process. Lua `display` does not accept the newer `mouse`/`altScreen`/`screenReader` switches; those live in `display.json`, settings and the `/mouse`, `/alt-screen`, `/screen-reader` commands. `DOT_AGENTS_SCREEN_READER=1` forces the screen-reader presentation for one process.
- `internal/agent/policy.go` owns modes, risk classification and scoped grants; `internal/agent/compact.go` owns the context governor and summary boundaries; `internal/textsafe` sanitizes untrusted terminal/document text. Windows builds use a native bash (Git Bash/WSL) or `DOT_AGENTS_BASH`; there is no `cmd.exe` fallback.
- Performance is guarded by tests in `tests/bench`, `tests/tui/*/bench_test.go` and `tests/store`: viewport LRU/virtualization, lazy output layout, virtualized timeline/overview, streaming Markdown, source-based export and FTS. See `tests/bench/README.md`.

## Tooling

- `proto/` is the bridge/kernel contract; `bun run gen` regenerates `internal/gen`, `bridge/gen` and sqlc's `internal/store/storedb`.
- `bun run build`: builds `bin/dot-agents`, which the bridge spawns.
- `bun run test`: runs `go test ./tests/...` (Go tests only; there is no TypeScript test suite).
- `bun run lint`: oxlint (type-aware) on explicit TS files + `bun check` + golangci-lint.
- `bun run format`: prettier + golangci-lint fmt. Generated `THIRD_PARTY_NOTICES.md` is excluded from prettier because `scripts/gen-notices.sh --check` owns its byte-exact content.
- `scripts/check.sh`: local mirror of CI (verify, build, vet, Go tests, race, repolint, bridge typecheck/lint, Go lint, generated-code check, cross-compile, reproducible build, govulncheck). `scripts/gen-notices.sh --check` validates the dependency notices; `scripts/release.sh` builds release artifacts.
- Keep TypeScript changes limited to the bridge/pi adapter and typecheck them with `bun check`; Go owns behavior.

Default to using Bun instead of Node.js.

- Use `bun <file>` instead of `node <file>` or `ts-node <file>`
- Use `bun test` instead of `jest` or `vitest` for JS/TS, but this project has no TS tests; use `bun run test` for the Go suite
- Use `bun check` instead of `tsc --noEmit`
- Use `bun build <file.html|file.ts|file.css>` instead of `webpack` or `esbuild`
- Use `bun install` instead of `npm install` or `yarn install` or `pnpm install`
- Use `bun run <script>` instead of `npm run <script>` or `yarn run <script>` or `pnpm run <script>`
- Use `bunx <package> <command>` instead of `npx <package> <command>`
- Bun automatically loads .env, so don't use dotenv.

## Testing

Run `bun run test` (`go test ./tests/...`) for the full suite. Tests mirror `internal/` under `tests/`:

- Core: `tests/kernel`, `tests/api`, `tests/session`, `tests/store`, `tests/agent`, `tests/tools`, `tests/llm`, `tests/config`, `tests/luaconfig`, `tests/configsource`, `tests/models`, `tests/protocol`, `tests/runtime`, `tests/textsafe`
- TUI: `tests/tui/app` and sibling packages, including deterministic e2e and golden frames; `tests/tui/app` covers dialogs, focus, narrow sizes, queue/steer, find and a11y
- Repository checks: `tests/repolint` (banned characters), `tests/license` (LICENSE/NOTICE/THIRD_PARTY_NOTICES), `tests/examples` (Lua/JSON examples)
- Performance: `tests/bench` for benchmarks and smoke paths; `tests/store` for store/search benchmarks

Useful commands:

```sh
go test ./tests/...
go test ./tests/tui/app -run TestE2EGolden
E2E_UPDATE_GOLDEN=1 go test ./tests/tui/app -run TestE2EGolden
go test -bench . -benchmem ./tests/bench ./tests/tui/... ./tests/store
scripts/check.sh
```

Type checking: `bun check` reads `tsconfig.json` and checks the bridge/pi adapter. `bun check src/index.ts` checks one file and its imports; `bun --check`, `bun test --check` and `bun build --check` typecheck first.

## APIs

- `Bun.serve()` supports WebSockets, HTTPS, and routes. Don't use `express`.
- `bun:sqlite` for SQLite. Don't use `better-sqlite3`.
- `Bun.redis` for Redis. Don't use `ioredis`.
- `Bun.sql` for Postgres. Don't use `pg` or `postgres.js`.
- `WebSocket` is built-in. Don't use `ws`.
- Prefer `Bun.file` over `node:fs`'s readFile/writeFile
- Bun.$`ls` instead of execa.
