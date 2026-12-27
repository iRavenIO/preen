# core/agentlog/control

Pause, Continue and Stop for one session of an AI agent, with every program it started. The rules are in
[how Preen is built](../../../docs/how-preen-is-built.md#ai-agents).

## Files

| File | What it does |
|---|---|
| `control.go` | The types, which processes belong to a session, and which are left alone |
| `act.go` | `Pause`, `Continue`, `Stop`, `Plan` (what would be touched) and `Held` (what is paused) |
| `note.go` | The note of what is paused, and the lock |
| `seams_release.go` | The one place a signal is sent from, in a release build |
| `seams_test_tag.go` | The same place in a test build (tag `preentest`) |

## Use

```go
c := &control.Controller{Store: st, Sys: control.Mac()} // Watch: the running watcher, when there is one
r := c.Pause(ctx, control.Key{Agent: "Claude Code", Session: id})
```

The caller names an agent and a session. No number, path or signal is taken from outside.

## Rules

- A session is found from the living agent processes: one that names the session in its arguments, else the one
  that works in a folder of the session. When two sessions at work or two processes fit, the answer is `shared`
  and nothing is signalled. A session whose log names no folder is `not_running`.
- Members are the agent and all that the watcher placed under it, also programs that cut themselves loose, plus
  what the list of processes shows under them now.
- Left alone: number 1, Preen with all that started it and all it started (`preen`), an app that is no agent and
  what it started, except helpers in the agent's own app (`app`), tmux, screen and zellij with what runs in them
  (`terminal`), another user's program (`other_user`), a program that cannot be identified (`changed`).
- Number, start time, user and path are read again right before each signal. Continue, and the last sweep of
  Stop, do not ask for the path: a program whose file was deleted, moved or replaced would stay frozen for ever.
  Stop may end a program in the note whose path cannot be read; a path that reads as another one is always refused.
- A program that execs between the list and its signal is listed again, and its new path noted before the signal.
- What runs Preen is walked through processes of any user. When the chain cannot be read to its end, Pause and
  Stop answer `unknown`.
- The note `agents-paused.json` lies beside the log's folder, 0600, so that Clear does not remove it. A program
  is noted before its signal. A note that is not as Preen writes it is rejected whole; Pause and Stop set it
  aside as `agents-paused.damaged`.
- One engine acts at a time (`busy`).
- Once signals have begun, a cancel does not stop the work.

## The programs of a cut

`Living` gives the programs that Pause would freeze, with the same refusals (`off`, `not_running`, `shared`,
`unknown`) and the count of those left alone. The cut of the network uses it. It signals and notes nothing.

## Test signals

In a test build a signal reaches only a process registered with `AllowForTest` by number and start time; any
other ends the test run. Without the tag, a test binary cannot signal at all. Never change this: real agents run
on the machine that runs the tests.

## Depends on and is used by

Uses `core/agentlog/seen`, `core/agentlog/store` and `core/procs`. Used by `core/serve` and `core/cmd/preen`.

## Test

```
go -C core test -tags preentest ./agentlog/control
go -C core test ./agentlog/control      # the release seam
```

The tests start copies of the test binary under names such as `claude` and `tmux`, and look at no other process.

## Not finished

- The window has no buttons yet.
- A program that cut itself loose before any watcher saw it is not known.
- A child that runs as root (`sudo`) is not in the list of processes and is not named.
