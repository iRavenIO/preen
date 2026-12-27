# core/sharedlist

Ends the person's own copy of `/System/Library/CoreServices/sharedfilelistd`, the service of macOS that keeps the
lists of recent items in memory. macOS starts it again when it is needed.

## Files

| File | What it does |
|---|---|
| `sharedlist.go` | `End` and `System`, what `End` asks of the Mac |
| `real_release.go` | `Real` in a release build: the real process list and signal |
| `real_test_tag.go` | `Real` in a test build: no service, or the stand-in of `SetForTest` |

## Use

```go
ok := sharedlist.End(ctx, sharedlist.Real()) // false: tell the person to log out and in
```

## Rules

- Only a process of the person with that exact path, on the sealed system volume (`root.VetSealedBinary`).
- Start time and path are read again right before the signal.
- SIGTERM only, never SIGKILL, never as root. It waits 2 seconds.
- A test build can not reach a real process.

## Depends on

`core/procs`, and `core/root` in a release build. `core/engine` gives it to `core/executor`.

## Test

```sh
go -C core test -tags preentest ./sharedlist/
```

The real service is not ended by any test.
