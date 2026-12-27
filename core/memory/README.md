# core/memory

How the memory of the Mac is used and which apps use the most of it. It can also ask an app to quit, open it
again, and empty the file cache. An uninstall and a clean use it to quit the owner of what they remove.

## Files

| File | What it does |
|---|---|
| `stats.go`, `readstats.go` | The memory figures |
| `memory.go`, `rows.go`, `snapshots.go`, `ancestors.go` | `Take`: the list of consumers |
| `quit.go`, `reopen.go` | `Quit`, `ReopenApp` |
| `uninstall.go`, `uninstall_programs.go`, `uninstall_procs_release.go` | What runs of one app, and its quit |
| `free.go`, `purge_release.go` | `Free`: runs `/usr/sbin/purge` |
| `appkit_release.go`, `seams_release.go` | The real system calls |
| `seams_test_tag.go`, `uninstall_seams_test_tag.go` | Stand-ins of a test build |
| `*_test.go`, `appkit/` | Tests; the AppKit calls |

## How to use it

```go
snap, err := memory.Take(ctx)
res, err := memory.Quit(ctx, store, snapshotID, rowKey, false)
```

`store` is a `records.Store`. The last argument asks for Force Quit.

## Rules

| Rule | Why | Test |
|---|---|---|
| A quit names a row of a snapshot the engine took, at most 60 seconds old | A caller must not pick a process | `quit_test.go` |
| The process is checked again before it is asked | A pid can be reused | `TestQuitCountsAReusedPidAsEnded` |
| Force only after a normal quit left the app running, within 2 minutes | Force loses unsaved work | `TestStaysThenForceWorks`, `TestForceIsUsedUp` |
| System processes, background ones, other users' and Preen are not quit | The Mac and Preen must keep running | `TestQuittableRulesAndWhyNot`, `TestEveryNeverRuleRefuses` |
| Every quit is logged | The person can see it | `quit_test.go` |
| `Free` runs only as root, and only a `purge` that passed its checks | It is a system tool | `TestFreeNotRootIsRefusedAndLogged`, `TestFreeUntrustedToolRunsNothing` |
| Without the AppKit layer nothing is asked | A root engine must link no AppKit | `TestNoAppKitFailsClosed` |

A quit waits 10 seconds, a force quit 3. A snapshot is kept for 2 minutes.

## Depends on

`apps`, `fsx`, `procs` and `records`. Used by `cmd/preen`, `engine`, `executor`, `helper`, `netview`,
`overview`, `plan`, `root`, `serve`, `updates` and `vitals`.

## Test

```sh
go -C core test -tags preentest ./memory
go -C core test ./memory
```

The quit and free tests need the tag. No test asks a real process.

## Not finished

If the engine ends between a quit and the reopen, nothing opens the quit apps again.
