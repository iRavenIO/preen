# core/progpath

Looks up the program that a launchd property list names: does the path lead to something on the system's own
volumes? The root engine and the startup list share it, so both apply one rule.

## Files

| File | What it does |
|---|---|
| `progpath.go` | `LookUp`, `LookUpPath`, `LookUpHops` and the handle calls |
| `*_test.go` | Tests |

## How to use it

```go
_, found := progpath.LookUp("/usr/local/bin/example", true, progpath.PlainVolume)
```

The second argument says whether links are followed.

## Rules

| Rule | Why | Test |
|---|---|---|
| The path is walked one name at a time through folder handles | No part is followed by chance | `TestOpenFolderRefusesLinksAndBadPaths` |
| It never looks into a network share, another volume or a mount folder | A look there can hang or ask the person | `TestLookUpOtherVolume` |
| What cannot be told is not "missing" | A program that is there must not be called gone | `TestLookUp` |
| It only reads | A look must change nothing | `TestReleaseGuard` |

## Depends on

`paths`. Used by `perms`, `root` and `startup`.

## Test

```sh
go -C core test -tags preentest ./progpath
go -C core test ./progpath
```

The look-up tests need the tag. The plain run holds the handle tests and the release guard.

## Not finished

No open point.
