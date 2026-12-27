# core/catalogue/cattest

A help for tests: it builds a small catalogue from a piece of YAML, so that a test of a package that reads the
catalogue does not depend on the built-in rules.

## Files

| File | What it does |
|---|---|
| `cattest.go` | `FS` |

## How to use it

`FS(entries string) fs.FS` returns a file system with the entries as `e.yaml` and a `modules.yaml` that holds
the module `cleanup` and every group the entries use.

```go
files := cattest.FS(yamlText)
```

## Depends on

The standard library. Used by `plan/cmdtest` and by the tests of `catalogue`, `cmd/preen`, `engine`,
`executor`, `helper`, `plan`, `scanner` and `serve`. No program links it.

## Test

It has no test of its own.

```sh
go -C core test ./catalogue/cattest
```

## Not finished

No open point.
