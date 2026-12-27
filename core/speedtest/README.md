# core/speedtest

Reports in a test that something took too long. How long a test takes says as much about the Mac as about the code.

## Files

| File | What it does |
|---|---|
| `speedtest.go` | `Slow`: fails the test, or only logs when `PREEN_SPEED` is `report` |
| `speedtest_test.go` | Test |

## How to use it

```go
if d > limit {
	speedtest.Slow(t, "a scan took %v", d)
}
```

Use it only for a measured time. What the code returned is checked with `t.Errorf` as always. A test that something
stops at all (a cancel, a program that hangs) is no speed test and does not use it.

`app/Tools/ci-go-test.sh` sets `PREEN_SPEED=report` for the jobs that a pull request must pass. Its part `speed` runs
the tests that use this package without the variable, in a job that reports and blocks nothing.

Only tests import this package.

## Test

From the repository: `cd core && ../app/Tools/safe-test.sh go test ./speedtest`

## Not finished

Nothing known.
