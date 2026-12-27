# core/plistcf

Asks CoreFoundation whether it reads some bytes as a property list. The scan of preference files calls a file
broken only when CoreFoundation refuses it too.

## Files

| File | What it does |
|---|---|
| `plistcf.go` | `Reads`, `MaxInput` and the errors |
| `plistcf_darwin.go`, `plistcf_darwin.c`, `plistcf_darwin.h`, `plistcf_other.go` | The call, and the answer elsewhere |
| `plistcf_test.go`, `release_test.go` | Tests |

## How to use it

```go
ok, err := plistcf.Reads(data)
```

## Rules

- An error means the answer is unknown. A file is then not called broken, so that a good file is not removed.
- At most 4 MiB are looked at.
- On macOS the package needs cgo.

## Depends on

CoreFoundation. Used by `scanner`.

## Test

```sh
go -C core test ./plistcf
go -C core test -tags preentest ./plistcf
```

The release guard runs only in the plain run.

## Not finished

No open point.
