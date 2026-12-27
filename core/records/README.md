# core/records

Keeps the ignore lists, the search folders, the operations log and the restore files of root moves. All live in
one folder that the caller chooses. The log is how a person can see what Preen did.

## Files

| File | What it does |
|---|---|
| `records.go` | `Store`, the ignore lists and the log: one line type per kind of action |
| `roots.go` | The search folders, and `CheckSearchFolder` and `CheckFilesFolder` |
| `restore.go` | Restore files, restore markers and the lock of one root run |
| `*_test.go` | Tests |

In the folder: `ignore.json`, `roots.json`, `operations.jsonl`, `restore/` and `root.lock`.

## How to use it

```go
s, err := records.Open("/private/tmp/demo")
added, err := s.AddIgnore("cleanup", "/private/tmp/demo/keep")
err = s.ReadLog(func(r records.Record) error { return nil })
```

## Rules

| Rule | Why | Test |
|---|---|---|
| A file that cannot be read is `ErrDamaged` and is left as it is | Preen must not repair away a person's choice | `TestDamagedIgnore`, `TestLogDamagedLine` |
| A damaged log line is passed over and named; every other line is read (`*DamagedLog`) | One cut write must not hide the rest | `TestAppendAfterATornLineIsRead` |
| A write that fails is cut off; a cut last line is closed before the next one | The same | `TestAShortWriteIsCutOffAgain` |
| The log only grows, one synced JSON line at a time | A past action stays on record | `TestLogOnlyGrows` |
| Every kind of line that starts an action has an `asked` state for the caller to write first | A crash still leaves a trace | `TestAskedLineRoundTripsWithAction` |
| Lists are written to a temporary file and renamed | A reader sees the old or the new file | No test |
| A change of a list holds a `flock` on the folder | Two processes lose no change | `TestTwoStoresLoseNoChange` |
| A restore file is never replaced; a link, a second name or another owner is refused | Root reads it to put items back | `TestRestoreFilesRefuseLinksAndStrangers`, `TestPutRestoreLeavesNoTornRecord` |
| The restore folder is the owner's alone | The same | `TestRestoreFolderMustBeOwnersAlone` |
| One root run at a time, by `flock` | The system frees the lock of a dead run | `TestLockRunLiveAndDeadProcess` |
| A search folder lies in the home, has no link below it, and is not protected | A scan must not be pointed elsewhere | `TestRootsRefusals`, `TestCheckFilesFolder` |

The log and the two list files are opened by name, so a link at one of them is followed. A save of a list
replaces such a link by a plain file.

## Depends on

`catalogue`, `paths` and `pkgdir`. Used by `agentcheck/act`, `cmd/preen`, `engine`, `executor`, `memory`,
`perms`, `protect/act`, `root`, `serve` and `startup`.

## Test

```sh
go -C core test ./records
go -C core test -tags preentest ./records
```

The search folder tests (`roots_test.go`, `searchfolder_test.go`) need the tag.

## Not finished

Nothing known.
