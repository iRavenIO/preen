# core/plistx

Reads property lists, XML and binary, from memory. It opens no file.

## Files

| File | What it does |
|---|---|
| `plistx.go` | `Parse` and the limits |
| `plistx_test.go`, `release_test.go` | Tests |

## How to use it

```go
v, err := plistx.Parse([]byte(`<plist><dict><key>a</key><string>b</string></dict></plist>`))
```

A dictionary is a `map[string]any`, an array a `[]any`. A key that comes twice has its first value in a binary
list and its last in an XML one, as in macOS.

## Rules

| Rule | Why | Test |
|---|---|---|
| Limits: 16 MiB input, 1,000,000 objects, depth 64, 64 MiB decoded | A hostile file can only fail | `TestHugeCount` |
| A cycle is an error | It would never end | `TestCycle` |
| Too large is `ErrTooLarge`, not `ErrInvalid` | A large file is unknown, not broken | `TestInputLimit` |
| It touches no file | Callers choose what is opened | `TestReleaseGuard` |

## Depends on

The standard library. Used by `agentcheck`, `protect`, `scanner` and `updates`.

## Test

```sh
go -C core test ./plistx
```

## Not finished

The old text format (OpenStep) and XML in other character sets than UTF-8, UTF-16 with a byte order mark
and ISO-8859-1 are not read.
