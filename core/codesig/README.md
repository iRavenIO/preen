# core/codesig

Reads who signed a program or a bundle, and whether the signature still checks
out on disk. It uses the Security framework of macOS. It only reads: it changes
no signature, attribute or quarantine flag, and it starts no program.

## Files

| File | What it does |
|---|---|
| `codesig.go` | `Checker`, the kinds of signature and the bounds |
| `codesig_darwin.c`, `codesig_darwin.h` | The calls into the Security framework |
| `real_darwin.go`, `real_other.go` | The Go side of those calls |
| `chain_darwin.go`, `chain_other.go` | A look at a path with no link followed |
| `seams_test_tag.go` | `FactsForTest`, in a test build only |

## How to use it

```go
c := codesig.New()
quick, err := c.Bundle("/path/to/App.app")
full, err := c.VerifyStrict(ctx, "/path/to/App.app")
```

| Call | What is checked | Limit |
|---|---|---|
| `Program` | One program, resources not validated | 2 seconds |
| `Bundle` | One bundle, resources not validated | 2 seconds |
| `VerifyBundle` | One bundle with its resources | 2 seconds |
| `VerifyStrict` | As Gatekeeper: strict, every nested program, every file, all processors, no link out, nothing beside the signed files | 5 minutes |

## Rules

- One read runs at a time, and a `Checker` reads at most 200 programs.
  `VerifyStrict` has its own slot and is not counted.
- The path is looked at before and after a read. A link, or another object at
  the end, gives an error.
- A read that ran out of time, or was cancelled, goes on in the background and
  keeps its slot until it returns.
- `VerifyStrict` waits for its slot as long as its context and its limit
  allow. The other reads say `ErrBusy` at once.
- The team id is never printed.

## Depends on

The Security and CoreFoundation frameworks. `scanner`, `protect`, `root` and
`updates` depend on this package.

## Tests

```
go -C core test ./codesig/
```

One test reads programs of this Mac. `strict_darwin_test.go` signs a made app
ad hoc with `/usr/bin/codesign` and changes it. `release_test.go` fails when the
package writes, or calls a function that is not on its list.

## Not built

On other systems than macOS every read fails.
