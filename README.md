# dot-agents

<p align="center">
  <img src="assets/banner.png" alt="dot-agents" width="640" />
</p>

A [pi](https://pi.dev) extension that lets one lead run many workers at the same time. Every
worker is a normal pi process with your packages, tools and models.

## Install

```sh
bun install
bun run build
pi install .
```

Run `bun run build` again after changing Go code.

## Settings

`~/.pi/agent/dot-agents.json`. Every setting is optional. [config/schema.json](config/schema.json)
describes them and holds their defaults.

```json
{
  "$schema": "../../path/to/dot-agents/config/schema.json",
  "concurrency": 9,
  "model": "provider/model"
}
```

## Tools

| Tool              | Does                                            |
| ----------------- | ----------------------------------------------- |
| `subagent`        | Starts a worker on a task                       |
| `subagent_fork`   | Starts a worker with a copy of the conversation |
| `send_message`    | Messages any agent, also between workers        |
| `wait_agent`      | Waits for the next message or answer            |
| `list_agents`     | Lists the workers and their status              |
| `interrupt_agent` | Stops a worker and the workers below it         |

`/dot-agents` lists, messages and interrupts workers by hand.

## How it works

```
pi (lead) ── bridge/ ── socket ── kernel ── pi --mode rpc (worker)
                                         ── pi --mode rpc (worker)
```

| Path              | Holds                                                               |
| ----------------- | ------------------------------------------------------------------- |
| `bridge/`         | The extension: starts the kernel, registers its tools               |
| `internal/kernel` | Workers, messages and tools, all in memory until the lead's pi ends |
| `internal/pi`     | One worker process, driven over pi's RPC mode                       |
| `internal/text`   | Cleans and shortens what workers pass on                            |
| `instructions/`   | What dot-agents says to a model                                     |
| `config/`         | Settings and their schema                                           |
| `test/`           | End-to-end tests and their fake model                               |
| `proto/`          | The calls between bridge and kernel; `bun run gen` after a change   |

An idle worker's process is stopped after `idleMinutes`. A later message starts it again with its
earlier conversation. Sessions and long answers are saved in
`~/.pi/agent/dot-agents/<lead session>/`.

## Develop

```sh
bun run test   # real pi processes against a fake local model
bun run lint
bun run format
```
