# app/Tests/PreenMonitorCoreTests

Tests of `app/Sources/PreenMonitorCore/`, the logic of the monitor. They need no rights, no helper and no
system extension, because fakes stand in for the helper, the file checker and the clock.

## Contents

| Path | What it does |
|---|---|
| `app/Tests/PreenMonitorCoreTests/ExecDecisionTests.swift` | Allow, deny or ask for a program start |
| `app/Tests/PreenMonitorCoreTests/AnswerTimeTests.swift` | The time of the answer about a checked program, with a full table |
| `app/Tests/PreenMonitorCoreTests/VerdictTableTests.swift` | Clean, denied, kept and held files |
| `app/Tests/PreenMonitorCoreTests/MonitorEngineTests.swift` | Waiting, timing out and answering once; opens of held files |
| `app/Tests/PreenMonitorCoreTests/HelperLinkTests.swift` | Greeting, the helper's table, reconnecting, the queue and what is kept, what is told of refusals and started programs, missed events |
| `app/Tests/PreenMonitorCoreTests/PathBytesTests.swift` | Which bytes name a file, joining a name to its folder, and mapped writes |
| `app/Tests/PreenMonitorCoreTests/MonitorMessagesTests.swift` | Writing and reading the messages, and refusing broken ones |
| `app/Tests/PreenMonitorCoreTests/MonitorStartupTests.swift` | The state to report when a client fails |
| `app/Tests/PreenMonitorCoreTests/SequenceGapTests.swift` | Counting dropped events |
| `app/Tests/PreenMonitorCoreTests/FollowTests.swift` | Following the programs an agent starts: the lines of the helper and of the monitor |

## Use

```sh
swift test --package-path app --filter PreenMonitorCoreTests
```

To run one file's tests, filter by its suite name:

```sh
swift test --package-path app --filter VerdictTableTests
```

## Dependencies

- `PreenMonitorCore`, Apple's Swift Testing and the recorded lines in `core/helper/testdata/`.
- Nothing depends on this directory.

## Rules

- A test moves a fake clock by hand. It does not wait for real time to pass, so a slow Mac gives the same
  result. `AnswerTimeTests` is the exception: it measures real time, and fails only above 1 ms.
- A test makes no real connection and reads no real file of the person.
- A change to the decision rules changes its test in the same commit.
- A change to a message changes the helper in `core/` too.

## Test

See Use. The thread sanitizer finds data races:

```sh
swift test --package-path app --sanitize=thread --filter PreenMonitorCoreTests --skip AnswerTimeTests
```

## Not finished

- Nothing here tests `app/Sources/PreenMonitor/`: not the Endpoint Security clients and not the XPC
  connection.
- No test uses events from a real Mac. Those are tests by hand.
