# core/helper/floor

The downgrade floor of the root helper: the highest build the helper has run, kept in a file only root can use.
It is pure Go, so the command line can forget the floor without linking the helper's listener.

## Files

| File | What it does |
|---|---|
| `floor.go` | `ParseBuild`, `Apply`, `Of`, `Forget` |
| `floor_test.go` | Tests |

The file is `helper-floor` in root's log folder.

## How to use it

`build` is a number of at most 18 digits:

```go
build, err := floor.ParseBuild("00000042")
state, err := floor.Apply(dir, build) // raises the floor when build is higher
n, err := floor.Of(dir)               // 0 when there is no file
```

An administrator goes back to an older build on purpose with `sudo preen root forget-helper-floor`.

## Rules

| Rule | Why | Test |
|---|---|---|
| The floor is raised and never lowered | An old helper with a known fault must not come back | `TestFloorIsRaisedAndNeverLowered` |
| A file that cannot be trusted is an error, and `Forget` keeps it | It must not be read as zero | `TestFileThatCannotBeTrusted`, `TestForgetKeepsWhatItCannotTrust` |
| The file is never emptied before the new number is written | A crash must not lower the floor | `TestTheFloorIsNeverEmptiedBeforeItIsWritten` |

## Depends on

The system only. Used by `cmd/preen` and `helper`.

## Test

```sh
go -C core test ./helper/floor
```
