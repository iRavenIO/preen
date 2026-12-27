# core/engine

The front door to the core. The command line and `preen serve` call it for scans, plans and runs. It wires
the real parts together and keeps the rules about what may run at the same time.

It has two engines. `Engine` acts for the person. `RootEngine` does the work that needs an administrator, for
a named person, and is what the root helper calls.

## Contents

| Path | What it does |
|---|---|
| `core/engine/engine.go` | `Engine`: options, scan, plan, execute |
| `core/engine/rootengine.go` | `RootEngine`: scan, plan, execute, restore as root, the plug-ins of `/Library` included |
| `core/engine/rootprotect.go`, `core/engine/rootnet.go` | Protection and connections as root |
| `core/engine/overview.go`, `core/engine/overview_only.go`, `core/engine/overview_plan.go` | The Overview and its one plan |
| `core/engine/uninstall.go` | Quits, permissions and waiting for the person during an uninstall |
| `core/engine/memory.go` | Memory snapshot, quit and free |
| `core/engine/startup.go`, `core/engine/startupgrants.go` | Startup items and what they may do |
| `core/engine/filesopen.go`, `core/engine/exe.go` | Open files, and the engine's own program, which is never moved |
| `core/engine/hooks_release.go`, `core/engine/scanowner_release.go` | Real behaviour where tests have seams |
| `*_test.go`, `*_test_tag.go` | Tests and their seams |

## Use

`New(Options{})` makes an `Engine`, `NewRoot()` a `RootEngine`. A run is a scan, then `Plan` with item ids of
that scan, then `Execute` with the plan id. From the root of the repository:

```sh
go -C core run ./cmd/preen help
```

## Dependencies

- Uses `core/scanner`, `core/plan`, `core/executor`, `core/catalogue`, `core/root`, `core/records`,
  `core/apps`, `core/startup`, `core/memory`, `core/perms`, `core/protect/scan`, `core/protect/act` and
  others. See `go -C core list -deps ./engine`.
- Used by `core/serve`, `core/helper`, `core/cmd/preen` and `core/cmd/preen-helper`.

## Rules

- No method takes a path to remove. A plan is made from scanned items and run by its id.
- The Overview has no step for `files`, `privacy` or `extensions`.
- A scan must be recent to make a plan from, and a plan expires and runs once.
- Only one run at a time. A scan of a module that the run touches is refused as busy.
- A failed move to the Trash never becomes a delete.
- A release build always reads the real process list, and refuses a module that is not ready.

## Test

```sh
go -C core test -count=1 ./engine
go -C core test -count=1 -tags preentest ./engine
```

`./engine`, `./serve` and `./cmd/preen` write no test log (`testlog_test.go`), so Go keeps no result of them
and each tagged run is a real one. Go would otherwise read back millions of looked-up paths to key its cache.

## Not finished

- Some Startup and Overview tests stat large folders again and again. That causes the problem above.

