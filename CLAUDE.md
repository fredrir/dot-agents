## Runtime

- The Go kernel (`cmd/dot-agents`, `internal/`) owns all state, processes and concurrency
- SQLite at `~/.pi/agent/dot-agents/state.db`. 
- `index.ts` and `bridge/` are a thin adapter that runs inside pi on Node.js
-  (loaded by jiti):
   
Keep logic in Go; the bridge only touches the pi API.

Model-facing tool names, schemas and guidance in `internal/protocol` are copied verbatim from DeepSeek Harness (see `NOTICE`); do not reword them.

Config lives in pi's `settings.json` under `subagents`, read through `pi.getSettings()` and validated in `internal/config`.

## Standalone

- `dot-agents` (`cmd/dot-agents/chat.go`) runs the kernel in-process (`internal/session`) and a native root agent (`internal/agent`) behind the Bubble Tea v2 TUI (`internal/tui`)
- Native children are `dot-agents agent` processes (`internal/runtime/native`); the agent loop reaches the kernel only through `agent.Host`, implemented over the socket by `internal/client`
- Providers live in `internal/llm` (`openai` adapters), resolved from `~/.config/dot-agents/settings.json` by `internal/models`; native transcripts are kernel-owned rows in `transcripts`
- TUI layers: `ui` composites windows on a cell canvas, `transcript` is a virtualized block list, `app` owns state and wiring

- `proto/` is the bridge/kernel contract; `bun run gen` regenerates `internal/gen`, `bridge/gen` and sqlc's `internal/store/storedb`
- `bun run build`: builds `bin/dot-agents`, which the bridge spawns
- `bun run test`: Go tests in `tests/`, mirroring `internal/`
- `bun run lint`: oxlint (type-aware) + `bun check` + golangci-lint. The parent `.gitignore` ignores everything, so oxlint only sees explicitly listed files
- `bun run format`: prettier + golangci-lint fmt

## Tooling

Default to using Bun instead of Node.js.

- Use `bun <file>` instead of `node <file>` or `ts-node <file>`
- Use `bun test` instead of `jest` or `vitest`
- Use `bun check` instead of `tsc --noEmit`
- Use `bun build <file.html|file.ts|file.css>` instead of `webpack` or `esbuild`
- Use `bun install` instead of `npm install` or `yarn install` or `pnpm install`
- Use `bun run <script>` instead of `npm run <script>` or `yarn run <script>` or `pnpm run <script>`
- Use `bunx <package> <command>` instead of `npx <package> <command>`
- Bun automatically loads .env, so don't use dotenv.

## APIs

- `Bun.serve()` supports WebSockets, HTTPS, and routes. Don't use `express`.
- `bun:sqlite` for SQLite. Don't use `better-sqlite3`.
- `Bun.redis` for Redis. Don't use `ioredis`.
- `Bun.sql` for Postgres. Don't use `pg` or `postgres.js`.
- `WebSocket` is built-in. Don't use `ws`.
- Prefer `Bun.file` over `node:fs`'s readFile/writeFile
- Bun.$`ls` instead of execa.

## Testing

Use `bun test` to run tests.

```ts#index.test.ts
import { test, expect } from "bun:test";

test("hello world", () => {
  expect(1).toBe(1);
});
```

## Type checking

Use `bun check` to type check the project. It reads `tsconfig.json` and reports the same errors as `tsc`.

- `bun check src/index.ts` checks one file and what it imports
- `bun --check src/index.ts`, `bun test --check` and `bun build --check` type check first, and do nothing else if there is an error