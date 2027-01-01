# core/speedtest

Reports in a test that something took too long. How long a test takes says as much about the Mac as about the code.

## Files

| File | What it does |
|---|---|
| `speedtest.go` | `Slow`: fails the test, or only logs when `PREEN_SPEED` is `report` |
| `over.go` | `Over`: whether a time is over its limit, on this Mac and as busy as it is now |
| `idle.go`, `idle_race.go` | What the fixed piece of work of `Over` takes on an idle M1 Pro, without and with the race detector |
| `speedtest_test.go` | Test |

## How to use it

```go
if speedtest.Over(d, limit) {
	speedtest.Slow(t, "a scan took %v", d)
}
```

A limit is what the work may take on an idle M1 Pro. When a time is over it, `Over` measures a fixed piece of work at
once, on the same Mac. If that is three times as slow as on the M1 Pro, the limit is three times as long. A limit never
gets shorter. Where the code can do the same work at half the size, compare the two times instead, as
`TestReadersLinear` in `core/agentcheck` does.

Use it only for a measured time. What the code returned is checked with `t.Errorf` as always. A test that something
stops at all (a cancel, a program that hangs) is no speed test and does not use it.

`app/Tools/ci-go-test.sh` sets `PREEN_SPEED=report` for the jobs that a pull request must pass. Its part `speed` runs
the tests that use this package without the variable, in a job that reports and blocks nothing.

Only tests import this package.

## Test

From the repository: `cd core && ../app/Tools/safe-test.sh go test ./speedtest`

## Not finished

Nothing known.
