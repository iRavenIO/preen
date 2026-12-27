# core/memory/appkit

The calls into AppKit that `core/memory` needs: what kind of app a process is, the request to quit and the
opening of an app. It is a package of its own so that a root engine can use `core/memory` without AppKit.

## Files

| File | What it does |
|---|---|
| `appkit_release.go` | `Install` and the calls |
| `appkit_test_tag.go` | A test build has no AppKit; `Install` does nothing |

## How to use it

The person's program calls this once, before anything reads or quits:

```go
appkit.Install()
```

A second call panics.

## Rules

- Only the person's program imports it (`cmd/preen`).
- A quit is sent only when the app of the pid is the process that was checked: same bundle, program and start
  time.

## Depends on

`memory` and AppKit. Used by `cmd/preen`. `TestRootPackagesLinkNoAppKit` in `core/linkcheck` keeps it out of
the root engine.

## Test

It has no test of its own.

```sh
go -C core test ./memory/appkit
```

## Not finished

The real calls have no automated test.
