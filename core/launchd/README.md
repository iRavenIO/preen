# core/launchd

The rules about `launchctl` that the root engine and the startup list share. The package runs nothing and reads
nothing.

## Files

| File | What it does |
|---|---|
| `launchd.go` | `ValidLabel`, `ParsePrintPath` |
| `wait.go` | `Waiter`: waits until a job is gone |
| `wait_test_tag.go` | A short wait in a test build |
| `*_test.go` | Tests |

## How to use it

```go
if err := launchd.ValidLabel("com.example.agent"); err != nil {
	return err
}
path, ok := launchd.ParsePrintPath(text) // text of "launchctl print"
```

`StopWaiter().Gone(ctx, read)` reads every 250 ms for up to 25 seconds. A read that is
running is not cut off by the limit; the caller gives it a limit of its own.

## Rules

| Rule | Why | Test |
|---|---|---|
| A label has only letters, digits, dots, hyphens and underscores, at least 3 dot parts and at most 200 characters | It goes into an argument list | `TestValidLabel` |
| Only the `path =` line of the service's own block counts | A nested block names other files | `TestParsePrintPath` |
| A read that cannot tell ends the wait | Unknown is not "gone" | `TestWaitUnknownEndsAtOnce` |

## Depends on

The standard library. Used by `helper`, `root`, `serve` and `startup`.

## Test

```sh
go -C core test ./launchd
go -C core test -tags preentest ./launchd
```

The release guard runs only in the plain run.

## Not finished

No open point.
