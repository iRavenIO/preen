# core/startup

What starts by itself when the Mac starts or the person logs in: launch agents, launch daemons, app services and
login helpers. It can switch a launch agent of the person off or on, move its property list to the Trash, and
stop the jobs of an app during an uninstall.

## Files

| File | What it does |
|---|---|
| `startup.go`, `take.go`, `folders.go`, `parse.go`, `rows.go`, `snapshots.go` | `Take`: the list |
| `judge.go`, `programs.go`, `loginmap.go`, `ancestors.go` | Ties to apps, locks, login helpers |
| `action.go`, `remove.go`, `fresh.go` | `Disable`, `Enable`, `Remove`, with a second look first |
| `appjobs.go` | The jobs of one app, `StopJob` |
| `system.go`, `systemjobs.go` | Rows and jobs for the root engine |
| `forms.go`, `launchctl_change.go`, `launchctl_release.go`, `runner.go` | The fixed forms of `launchctl` |
| `seams_release.go`, `seams_test_tag.go` | The real calls, and stand-ins |
| `*_test.go` | Tests |

## How to use it

```go
snap, err := startup.Take(ctx)
res, err := startup.Disable(ctx, store, snapshotID, rowID, true) // true: dry run
```

An action names a row of a snapshot, never a label or a path.

## Rules

| Rule | Why | Test |
|---|---|---|
| The arguments and environment of a job are never stored, shown or logged | They can hold secrets | `TestParseServiceDropsSecrets`, `TestSystemRowsDropSecrets` |
| Only fixed forms of `launchctl`, built from a checked label and the engine's user id | No free command | `TestTheSevenForms`, `TestVetRefusesEverythingElse` |
| No link is followed when the folders are read | A link could lead anywhere | `TestTakeDoesNotFollowAFolderLink` |
| A removed property list goes to the Trash | The person can put it back | `TestRemoveStopsThenMovesToTheTrash` |
| Apple's, Preen's and protected jobs, and those of this session, are locked | They must keep running | `TestJudgeDaemonTiesAndLocks` |

A snapshot is kept for 15 minutes, and at most eight. A reading of the system folders holds at most 1,000 rows.

## Depends on

`apps`, `catalogue`, `codesig`, `fsx`, `launchd`, `paths`, `progpath`, `records` and `trash`. Used by
`cmd/preen`, `engine`, `executor`, `overview`, `perms`, `plan`, `protect`, `root`, `scanner` and `serve`.

## Test

```sh
go -C core test -tags preentest ./startup
go -C core test ./startup
```

The action and reading tests need the tag. No test build runs `launchctl`.

## Not finished

After a reset of the login items list, broken items can stay listed; the row of
Preen's own item was not checked against a real one.
