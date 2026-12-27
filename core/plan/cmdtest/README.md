# core/plan/cmdtest

A help for tests of items that a tool removes: a fake home, a folder outside it, two fake tools that log their
arguments, and a small catalogue. No real tool is ever started.

## Files

| File | What it does |
|---|---|
| `cmdtest.go` | `Fixture`, `New`, the rule ids `Walk`, `Owned`, `Val`, `Never`, `Run` |

## How to use it

In a test with the tag `preentest`:

```go
f := cmdtest.New(t, "5s") // the time limit of the tools
f.Mode("fail")            // what "rm" does
calls := f.Removes()
```

## Depends on

`catalogue`, `catalogue/cattest`, `fsx`, `owner`, `paths` and `scanner`. Used by the tests of `executor` and
`plan`.

## Test

It has no test of its own.

```sh
go -C core test -tags preentest ./plan/cmdtest
```

A plain run does not build, because the code calls seams that only a test build has.

## Not finished

No open point.
