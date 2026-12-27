# core/helper/fwlists

Loads the built-in block lists of the firewall from their signed data files. It is pure Go, so the command line
can use it without linking the helper's listener.

## Files

| File | What it does |
|---|---|
| `fwlists.go` | `Kinds` and `Lists` |
| `fwlists_*_test.go`, `fwlists_test.go` | Tests |

## How to use it

```go
lists := fwlists.Lists(places, version) // places: func(kind string) datafile.Places
data := lists()
```

`Lists` returns the function that `firewall.Service` calls. `Kinds` maps each list id to its data kind.

## Rules

| Rule | Why | Test |
|---|---|---|
| The signature is checked before the content is used | The lists steer the firewall of a root process | `TestHelperBadBlocklistIsAbsent` |
| A kept result is used again only while the file and every folder above it are unchanged and safe | A swapped file must be checked again | `TestAListFileReplacedByAnotherInodeIsCheckedAgain`, `TestAKeptListIsNotReusedWhenAParentFolderBecomesWritableByOthers` |
| A list that does not load is left out | A bad file must not block or allow anything | `TestARefusedListFileIsCheckedAgainEveryTime` |

## Depends on

`datafile` and `firewall`. Used by `cmd/preen` and `cmd/preen-helper`.

## Test

```sh
go -C core test -tags preentest ./helper/fwlists
```

A plain run has no test.

## Not finished

The helper has not run with real list files.
