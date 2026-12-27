# app/Tests

The Swift tests of the window, the account, the monitor and the network filter. Each directory tests one library
in `app/Sources/`.

## Contents

| Path | What it does |
|---|---|
| [`app/Tests/PreenKitTests/`](PreenKitTests/README.md) | Tests the state, text and clients of the window |
| [`app/Tests/PreenUITests/`](PreenUITests/README.md) | Tests the screens |
| [`app/Tests/PreenAccountTests/`](PreenAccountTests/README.md) | Tests sign-in and newer data against a made-up server |
| [`app/Tests/PreenMonitorCoreTests/`](PreenMonitorCoreTests/README.md) | Tests the decisions and the helper talk of the monitor |
| [`app/Tests/PreenFilterCoreTests/`](PreenFilterCoreTests/README.md) | Tests the decisions and messages of the network filter |

## Use

```sh
swift test --package-path app --filter PreenMonitorCoreTests
swift test --package-path app
```

The first command runs one library's tests. The second runs all of them.

`make screens` draws the screens into `build/screens/`, which git ignores.

## Dependencies

- The libraries `PreenKit`, `PreenUI`, `PreenAccount`, `PreenMonitorCore` and `PreenFilterCore`.
- Nothing depends on the tests. `make test` and `make app-test` run them.

## Rules

- A test never touches the real home directory. Preen removes files, so a test must not reach real data.
- The three programs, `Preen`, `PreenMonitor` and `PreenFilter`, have no tests. Put logic in a library so that
  it can be tested.
- No test uses the network, except the live tests in `PreenAccountTests`. They run only when their environment
  variables are set.
- A test uses fakes for the engine, the helper and the clock where the real one would act on the Mac.

## Test

The source check has its own test,
`app/Tools/check-sources-test.sh`.

## Not finished

- No test covers real Endpoint Security events, real network flows or a real XPC connection. These need a signed, installed
  program and are hand tests.
