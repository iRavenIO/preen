# core/disk

Reports the free space of a volume in two ways.

## Files

| File | What it does |
|---|---|
| `disk.go` | `Free`, `Volume` |
| `disk_test.go` | Test |

## How to use it

```go
raw, withPurgeable, err := disk.Free("/")
```

`Free(path string) (raw, withPurgeable int64, err error)`. `raw` is what `statfs` reports. `withPurgeable`
adds the space that macOS frees when it needs room.

`Volume(path string) (total, raw, withPurgeable int64, err error)` gives the size of the volume too.

## Rules

- The package only reads.
- Both figures are given, because Finder counts purgeable space and `statfs` does not.

## Depends on

macOS frameworks, through cgo. Used by `cmd/preen`, `engine`, `serve` and `vitals`.

## Test

```sh
go -C core test ./disk
```

## Not finished

No open point.
