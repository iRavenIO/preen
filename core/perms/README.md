# core/perms

Which app holds which permission. It reads the privacy databases of macOS, a few other lists and the startup
items. It changes none of them by writing. The one change it can make is a reset with `tccutil`, the tool of
Apple.

## Files

| File | What it does |
|---|---|
| `snapshot.go`, `sources.go`, `grant.go`, `tie.go` | `Take`: the rows, their sources and their apps |
| `tcc.go`, `sqlite.go`, `tccplace*.go`, `tccproc.go`, `tcc_release.go` | Reading the privacy databases, read only |
| `plists.go`, `files.go`, `cmdtext.go`, `text.go` | The other lists and the text of system tools |
| `services.go` | The table of privacy services |
| `reset.go`, `resetall.go` | `ResetApp`, `ResetAllApp` |
| `runner.go`, `run_release.go` | The fixed commands |
| `toolstate*.go`, `sqlite_test_tag.go`, `seams_test_tag.go` | Look-up of a program; stand-ins of a test build |
| `*_test.go` | Tests |

## How to use it

```go
snap, err := perms.Take(ctx)
res, err := perms.ResetApp(ctx, store, snapshotID, appKey, []string{serviceKey}, perms.ResetOptions{})
```

## Rules

| Rule | Why | Test |
|---|---|---|
| A source that cannot be read is "unknown" with a reason, never "none" | "None" would be a false promise | `TestSnapshotUnknownSourcesAreNeverNone`, `TestPlistReadersNeverSayNone` |
| The databases are opened read only, and only fixed statements run | They belong to macOS | `TestDatabaseIsOpenedReadOnly` |
| A database of an untested layout is not read | A wrong reading would mislead | `TestUntestedVersionsAreUnknown` |
| A reset names a row of a snapshot, and its argument list is checked | A caller cannot reset something else | `TestVetResetAcceptsOnlyOneResetOfOneService`, `TestResetRunsExactlyTheListsAndTheIdIsTheRowsOwn` |
| `ResetAllApp` is never run as root | It acts on the person's choices | `TestResetAllIsNeverRunAsRoot` |

A snapshot is kept for 15 minutes.

## Depends on

`apps`, `catalogue`, `fsx`, `paths`, `progpath`, `records` and `startup`; SQLite of macOS. Used by
`cmd/preen`, `engine`, `executor`, `plan` and `serve`.

## Test

```sh
go -C core test -tags preentest ./perms
go -C core test ./perms
```

The reading and reset tests need the tag. No test build runs `tccutil`.

## Not finished

No open point.
