# core/agentlog/seen

Keeps which programs the AI agents on this Mac really started, whatever their session files say. It takes the list
of processes, knows an agent by its program and follows its children. It only reads: it writes no file and sends
no signal. See [how Preen is built](../../../docs/how-preen-is-built.md#ai-agents).

## Files

| File | What it does |
|---|---|
| `agent.go` | `AgentOf`: which agent a program is |
| `watch.go` | `Watcher`, `Program`, `Changes` and the reads of the system |
| `line.go` | Makes the arguments one masked line |

## Use

```go
w := seen.New(seen.Mac())
ch, err := w.Tick(time.Now()) // every 2 seconds, from one goroutine
tree := w.Tree(root)          // the living programs of one agent, parents first
ok := w.Alive(id)             // whether a program lived at the last tick
```

## Which program is an agent

- The program file is named `claude`, `codex`, `gemini`, `copilot`, `opencode` or a release name of Codex. The case
  counts: `Claude` is the Claude app, which is no agent.
- The file is `claude/versions/<version>`, or `claude.exe` of the package of Claude Code.
- A script of `node`, `bun` or `deno` lies in the package of an agent, or in a `bin` folder under its plain name.

## Rules

- Paths are read for new processes only. Arguments and folders are read only for an agent and its tree. One
  exception: the arguments of every new `node`, `bun` or `deno` process are read to see whether it is an agent,
  and dropped at once when it is not.
- The arguments are masked argument by argument, also against the argument before (`--token abc`), then quoted,
  then cut at 4 KiB. An assignment with a secret name is masked whatever its value.
- For an agent, `SessionIDs` holds what its arguments give to `--resume`, `-r`, `--session-id`, `--session`, `-s`
  or `resume`, taken before the masks, which hide the ids of opencode. Only a UUID or a `ses_` id is taken, so no
  secret comes with it.
- `Refresh` reads like `Tick` for a caller that stores nothing; the next `Tick` returns what it found too.
  `Members(pid, start)` gives a process and all under it, with the paths of those above, also ended ones. The paths
  are not masked and stay in the engine. `Agents()` gives the living agent processes. All may be called from any
  goroutine.
- A process whose parent ended stays in the tree. One first seen after its parent ended is not placed.
- A process that execs gets a new record with the same parent. It is noticed by the new name of the process.
- `End` is the time of the tick that missed the program. It ended in the interval before.
- Connections leave out loopback, link-local and listening sockets. At most 200 per program; `MoreConns` counts more.
- At most 5,000 living programs per agent and 50,000 in all; `LeftOut` counts the rest.

## Limits

- A program that starts and ends between two ticks is missed.
- An exec into a program of the same name is not seen.
- An agent whose program file is gone, after an update for example, has no path and is not known as an agent.
- A tick that sees a child between its fork and its exec can record the parent's program for it until the next tick.

## The monitor beside the list

`monitor.go`: `Watcher.Tell` takes the events of the Endpoint Security monitor, `Watcher.Lose` says that some were
lost.

- A process is one program for both sources, by its number and start.
- While the monitor is heard, its start, end, exit code and arguments win, and the list does not end a program that
  it named. After `Lose` the list alone decides.
- A program that the list missed at a look gets its real end when the monitor tells it, up to 2 minutes later.
- Paths, folders and arguments are masked in `Tell`, before anything is stored. The environment is never read.
- An event of a process that no tree holds is dropped. File events come out as `Changes.Files`.

## Depends on and is used by

Uses `core/procs`, `core/netmon` (sockets) and `core/agentlog` (masks). `core/agentlog/control`, `core/agentlog/store` and
`core/serve` use it.

## Test

```sh
go -C core test ./agentlog/seen
```

The tests use an invented process list and programs that they start themselves. `TestRealTree` shows the watcher only
the descendants of the test.
