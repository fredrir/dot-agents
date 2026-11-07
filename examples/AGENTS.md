# Example project instructions

Read from the config directory, the working directory, and its ancestors up to
the git root (or home). Put the same file in a project to guide it.

## Commands

| Task  | Command                   |
| ----- | ------------------------- |
| Test  | `bun run test` (Go suite) |
| Lint  | `bun run lint`            |
| Build | `bun run build`           |

## Conventions

- Use Bun for large JavaScript/TypeScript work, not Node.
- The Go suite is the source of truth: `bun run test`.
- Read a file before editing it; verify with the narrowest relevant test.
- Keep durable facts here. Long procedures belong in a skill under `.agents/skills/`.
