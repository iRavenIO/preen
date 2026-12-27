# scripts

Helper scripts for working on the repository.

## Files

| File | What it does |
|---|---|
| `test-wrap.sh` | Runs one test or build command, keeps the full output in a log and shows only what matters |

## How to use it

From the root of the repository:

```sh
scripts/test-wrap.sh sh -c 'cd core && go test -count=1 ./disk/'
```

It shows the path of the log, the failure lines and the last 40 lines. Logs go to `build/test-logs`, or to the
folder named by `TEST_WRAP_LOG_DIR`.

## Rules

- The exit code is that of the command. A failure is never reported as success.
- When a command fails and no failure line matches, the first 40 lines are shown too. A silent failure would
  hide the cause.

## Depends on

`bash`, `grep`, `head`, `tail`, `wc` and, to find the root, `git`.

## Test

Run it with `true` and with `false`, and look at the exit code.

## Not finished

No open point for this script.
