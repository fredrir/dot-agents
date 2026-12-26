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

## Tools

| Tool | Does |
| --- | --- |
| `subagent` | Starts a worker on a task |
| `subagent_fork` | Starts a worker with a copy of the conversation |
| `send_message` | Messages any agent, also between workers |
| `wait_agent` | Waits for the next message or answer |
| `list_agents` | Lists the workers and their status |
| `interrupt_agent` | Stops a worker and the workers below it |


