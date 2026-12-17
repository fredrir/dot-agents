# Agent instructions

This directory is the single source of truth for every prompt, tool
description, message and instruction that dot-agents gives to agents.

The Go package in this directory embeds all `*.md` files at build time. Each
definition starts with an HTML-comment key marker and ends at the next marker:

```md
<!-- key: example.key -->
Text given to the agent. Use Go text/template syntax such as {{.Name}} for
dynamic values.
```

Rules:

- Add or change agent-facing wording only in these Markdown files.
- Keys are globally unique across all files. Keep the exact key names used by
  the code (`instructions.Text`, `instructions.Render`).
- `README.md` is documentation and is not loaded as definitions.
- Tool descriptions follow `tool.<tool-name>.description` and
  `tool.<tool-name>.arg.<argument-name>`.
