# core/maintain/maintaintest

A help for tests: stand-ins for the maintenance tools, placed below the fake root of a test build, where
`core/owner` looks for them. No test build runs the real tools.

## Files

| File | What it does |
|---|---|
| `fake.go` | `Fake`, `New`, `Set`, `Snapshots`, `Calls` |

## How to use it

In a test with a fake root:

```go
f := maintaintest.New(t)
calls := f.Calls() // tool name and arguments of each run, joined by "|"
```

`New(t *testing.T, dates ...string) *Fake` starts with every task working, Spotlight on and the given local
snapshots.

## Rules

- The stand-ins live only below the fake root, so a test cannot run a real tool.

## Depends on

`paths`. Used by the tests of `helper`, `maintain`, `root` and `serve`.

## Test

It has no test of its own.

```sh
go -C core test -tags preentest ./maintain/maintaintest
```

A plain run does not build, because the code calls seams that only a test build has.

## Not finished

No open point for this package.
