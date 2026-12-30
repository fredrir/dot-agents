# dot-agents

<p align="center">
  <img src="assets/banner.png" alt="dot-agents" width="640" />
</p>

## Install

```sh
bun install
bun run build
pi install .
```

## Settings

`~/.pi/agent/dot-agents.json`. See [config/schema.json](config/schema.json) for more details.

```json
{
  "$schema": "../../path/to/dot-agents/config/schema.json",
  "concurrency": 9,
  "model": "provider/model"
}
```

## MCP

`dot-agents mcp` provides a MCP opening up using dot-agents agents in other harnesses.

## Tools

| Tool | Does |
| --- | --- |
| `subagent` | Starts a worker on a task, optionally on a given `model` and `thinking` |
| `subagent_fork` | Starts a worker with a copy of the conversation |
| `send_message` | Messages any agent, also between workers |
| `wait_agent` | Waits for the next message or answer |
| `list_agents` | Lists the workers and their status |
| `interrupt_agent` | Stops a worker and the workers below it |

### Claude Code CLI

```sh
claude mcp add --scope user dot-agents -- /path/to/dot-agents/bin/dot-agents mcp
claude mcp add --scope user dot-agents-channel -- /path/to/dot-agents/bin/dot-agents channel
```

Optionally
```sh
claude --dangerously-load-development-channels server:dot-agents-channel
```

### Codex

`~/.codex/config.toml`

```toml
# 
[mcp_servers.dot-agents]
command = "/path/to/dot-agents/bin/dot-agents"
args = ["mcp"]
tool_timeout_sec = 86400
```

### Gemini

`~/.gemini/config/mcp_config.json`

```json
{
  "mcpServers": {
    "dot-agents": {
      "command": "/path/to/dot-agents/bin/dot-agents",
      "args": ["mcp"],
      "timeoutSeconds": -1
    }
  }
}
```

## Tools

| Tool | Does |
| --- | --- |
| `subagent` | Starts a worker on a task |
| `subagent_fork` | Starts a worker with a copy of the conversation |
| `send_message` | Messages any agent, also between workers |
| `wait_agent` | Waits for the next message or answer |
| `list_agents` | Lists the workers and their status |
| `interrupt_agent` | Stops a worker and the workers below it |