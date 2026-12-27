# core/relguard

A source check for tests. A package that only reads uses it to fail its test when the source writes, removes,
renames, reads the environment, starts a program or imports what is not on its list.

## Files

| File | What it does |
|---|---|
| `relguard.go` | `Problems`, `Rules`, `Tagged` |
| `relguard_test.go` | Test |

## How to use it

```go
problems := relguard.Problems("x.go", src, relguard.Rules{})
```

`src` is the text of a Go file. Each entry of the result says what the file must not do. A file that starts with
`//go:build preentest` is not checked.

## Rules

- The package reads nothing itself, so it cannot be a way around its own check.
- Every banned thing is seen (`TestEachBannedThingIsSeen`).

## Depends on

The standard library. No program imports it; the release guard tests of other packages do.

## Test

```sh
go -C core test ./relguard
```

## Not finished

No open point.
