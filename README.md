# dot-agents

The Go kernel (`cmd/dot-agents`, `internal/`) owns all state, processes and concurrency; SQLite at `~/.pi/agent/dot-agents/state.db`. The root pi session's bridge spawns it and it exits with that session.

## Install

```sh
go 
```

## APIs

- `Bun.serve()` supports WebSockets, HTTPS, and routes. Don't use `express`.
- `bun:sqlite` for SQLite. Don't use `better-sqlite3`.
- `Bun.redis` for Redis. Don't use `ioredis`.
- `Bun.sql` for Postgres. Don't use `pg` or `postgres.js`.
- `WebSocket` is built-in. Don't use `ws`.
- Prefer `Bun.file` over `node:fs`'s readFile/writeFile
- Bun.$`ls` instead of execa.