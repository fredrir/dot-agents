# dot-agents

The Go kernel (`cmd/dot-agents`, `internal/`) owns all state, processes and concurrency; SQLite at `~/.pi/agent/dot-agents/state.db`. The root pi session's bridge spawns it and it exits with that session.

## Standalone

`dot-agents` opens the TUI with a native Go agent loop; `-c` continues the latest conversation here, `--resume <id>` a specific one. Subagents run as `dot-agents agent` processes under the in-process kernel.

Settings live in `~/.config/dot-agents/settings.json` (or `$XDG_CONFIG_HOME`, `DOT_AGENTS_CONFIG`, `--config`):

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

- `api`: `openai-responses` or `openai-completions`
- `apiKey`: a literal, `$ENV_VAR`, or `!command`; commands run once per provider and children get the key over stdin
- `compat`: `reasoningContent` (replay DeepSeek `reasoning_content`), `encryptedReasoning` (OpenAI with `store: false`), `maxTokens` (send `max_tokens`)
- `AGENTS.md` (or `CLAUDE.md`) from the settings directory and every ancestor of the working directory joins the system prompt

| Key                     |                                  |
| ----------------------- | -------------------------------- |
| `enter` / `shift+enter` | send / newline                   |
| `esc`                   | interrupt; leave a subagent view |
| `ctrl+t` / `ctrl+o`     | thinking / tool output           |
| `shift+tab`             | thinking level                   |
| `ctrl+g`                | subagents                        |
| `/`                     | commands                         |
| `ctrl+c` / `ctrl+d`     | clear, interrupt or quit / quit  |

## Install

```sh
go install ./cmd/dot-agents
```

## APIs

- `Bun.serve()` supports WebSockets, HTTPS, and routes. Don't use `express`.
- `bun:sqlite` for SQLite. Don't use `better-sqlite3`.
- `Bun.redis` for Redis. Don't use `ioredis`.
- `Bun.sql` for Postgres. Don't use `pg` or `postgres.js`.
- `WebSocket` is built-in. Don't use `ws`.
- Prefer `Bun.file` over `node:fs`'s readFile/writeFile
- Bun.$`ls` instead of execa.
