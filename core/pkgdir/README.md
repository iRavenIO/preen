# core/pkgdir

Answers one question: does Finder show this folder as one file? Such a package, app library or virtual machine
is offered whole or not at all. The scan, the folder sizes and the check of a picked folder ask here, so that
they agree.

## Files

| File | What it does |
|---|---|
| `pkgdir.go` | `Is`, `ByName`, `BitOf`, `HasBit`, `SystemSays` and the `Names` interface |
| `system_release.go` | Asks macOS whether a folder is a package |
| `system_test_tag.go` | A test build never asks macOS |
| `pkgdir_test.go` | Tests |

## How to use it

```go
if pkgdir.Is(cat, "Photos Library.photoslibrary", path) {
	// offer the folder as one item
}
```

`Is(n Names, name, path string) bool`. `cat` is a catalogue: it says which name endings are packages, app
libraries and virtual machines.

## Rules

| Rule | Why | Test |
|---|---|---|
| Any one of name, package bit or the system's answer makes a package | Missing one could offer a part of a library | `TestIsByNameBitOrSystem` |
| The checks run in the order of cost | A walk asks for every folder | `TestIsByNameBitOrSystem` |
| The system is asked only for a name with a dot that is not first | A folder without an ending cannot be a package | `TestSystemIsAskedOnlyForNamesWithAnEnding` |
| `HasBit` does not follow a link | A link is not the folder | No test with a link |

## Depends on

The system only. Used by `engine`, `records`, `scanner` and `sizes`.

## Test

```sh
go -C core test ./pkgdir
go -C core test -tags preentest ./pkgdir
```

A test build answers "no" for the system, unless a test sets `SystemSays`.

## Not finished

No open point. The real question to macOS has no automated test.
