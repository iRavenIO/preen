# core/wifi/wifitest

A help for tests: stand-ins for `networksetup` and `ipconfig`, placed below the fake root of a test build, where
`core/owner` looks for them. No test build runs the real tools.

## Files

| File | What it does |
|---|---|
| `fake.go` | `Fake`, `New`, `Tool`, `Set`, `Networks`, `Current`, `Removals`; the texts `Ports` and `Redacted` |

## How to use it

In a test with a fake root:

```go
f := wifitest.New(t, "Home", "Cafe")
f.Current("Home")
removed := f.Removals()
```

## Rules

- The stand-ins live only below the fake root, so a test cannot forget a real network.

## Depends on

`paths`. Used by the tests of `cmd/preen`, `helper`, `root`, `serve` and `wifi`.

## Test

It has no test of its own.

```sh
go -C core test -tags preentest ./wifi/wifitest
```

A plain run does not build, because the code calls seams that only a test build has.

## Not finished

No open point for this package.
