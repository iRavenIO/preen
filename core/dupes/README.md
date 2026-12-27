# core/dupes

Finds files with equal content. The caller walks the folder and hands over candidates. This package compares
them. The Files module uses it for duplicates.

## Files

| File | What it does |
|---|---|
| `dupes.go` | `Run`, the groups, the limits and the notes |
| `read.go` | Opens a file, checks it and reads it |
| `source.go` | The `File` and `Folder` seams; `NewFolder` |
| `priority.go` | Lowers the disk priority of the reading thread |
| `*_test.go` | Tests, with fuzz tests |

## How to use it

`folder` is an open `*fsx.Dir` and `d` one `fsx.Detail` of it:

```go
c := dupes.FromDetail(dupes.NewFolder(folder), d)
res, err := dupes.Run(ctx, []dupes.Candidate{a, b}, dupes.Options{RootDev: dev})
```

Files are compared in steps: hard links count as one; then size; then the SHA-256 of the first and last
64 KiB; then the SHA-256 of the whole file. Files that share a clone id are not read twice.

## Rules

| Rule | Why | Test |
|---|---|---|
| A file is read only after the handle shows the scanned identity, size and times | It may have changed | `TestRealFileEditedSinceScan`, `TestRealReplacedFileIsRefused` |
| No link is followed | A link could lead anywhere | `TestRealLinkSwapIsRefused`, `TestFolderOpenRefusesLinksAndNonRegular` |
| A cloud-only file is not read | Reading would download it | `TestDatalessAtFstatIsNotRead` |
| A clone id counts only after a sync of the open file | A change through a memory map shows only then | `TestRealCloneChangedByMapIsNotEqual`, `TestAFailedSyncMeansTheCloneIsRead` |
| A file with a resource fork is left out and counted | Removing a copy would lose the fork | `TestRealResourceForkIsLeftOut` |
| Hard links are never duplicates | They are one file | `TestHardLinksFoldedAndNeverDuplicates` |
| A cancelled run returns no groups | A cancelled scan makes no plan | `TestCancelBetweenBlocks`, `TestCancelledBeforeStartReadsNothing` |
| What is left out is counted in `Notes` | Nothing is cut in silence | `TestCapStopsAndKeepsCompleteGroups` |

Limits: files smaller than 100,000 bytes are not compared, and one run reads at most 1 TB. At that bound the
finished groups are kept and `CapReached` is set.

Tags, comments and other extended attributes are not compared.

## Depends on

`fsx`. Used by `scanner` and `serve`.

## Test

```sh
go -C core test ./dupes
```

## Not finished

The tests of the protocol and of the command line around duplicates have gaps.
