# app/Tests/PreenFilterCoreTests

The tests of `app/Sources/PreenFilterCore/`, the decisions of the network filter. The extension in
`app/Sources/PreenFilter/` uses that code.

## Contents

| Path | What it does |
|---|---|
| `app/Tests/PreenFilterCoreTests/Fakes.swift` | Sample code, flows, rules and messages; a fake helper line and flow control |
| `app/Tests/PreenFilterCoreTests/ExtensionPartsTests.swift` | Endpoints, the table of flow ids, the caches and what counts of a signature |
| `app/Tests/PreenFilterCoreTests/FlowFactsTests.swift` | App paths, addresses and the subject of a flow |
| `app/Tests/PreenFilterCoreTests/FlowDecisionTests.swift` | Rule fit, the order of the decision and refused tables |
| `app/Tests/PreenFilterCoreTests/AskQueueTests.swift` | The limits of the queue, and a random run from a fixed seed |
| `app/Tests/PreenFilterCoreTests/FlowRecordsTests.swift` | The limit of records and the batches |
| `app/Tests/PreenFilterCoreTests/FilterMessagesTests.swift` | Each message, and each way it is refused |
| `app/Tests/PreenFilterCoreTests/FilterEngineTests.swift` | Rule parts, questions, and a helper that is lost and comes back |
| `app/Tests/PreenFilterCoreTests/CutTests.swift` | Cut processes: the order against the rules, the questions to the helper and their time limit, the list and its limits, hostile messages |
| `app/Tests/PreenFilterCoreTests/FilterWireTests.swift` | The lines the helper sends and reads, from the files of `core/helper/testdata/` |

## Use

```sh
swift test --package-path app --filter PreenFilterCoreTests
```

## Dependencies

The library `PreenFilterCore` and the recorded lines in `core/helper/testdata/`. Nothing depends on the tests.

## Rules

- No test opens a connection. Only `FilterWireTests` reads files, and only those of `core/helper/testdata/`.
- The time is passed in, so no test waits.

## Not finished

- No test covers real network flows, and the extension itself has no tests.
