# app/Sources

The Swift code of Preen on the Mac: the window, the monitor and the network filter. The engine and the root helper are Go code
in `core/`.

## Contents

| Path | What it does |
|---|---|
| [`app/Sources/PreenKit/`](PreenKit/README.md) | State, text and logic of the window; the clients of the engine and the helper |
| [`app/Sources/PreenUI/`](PreenUI/README.md) | The SwiftUI screens and their parts |
| [`app/Sources/PreenAccount/`](PreenAccount/README.md) | Sign-in and newer data; the only part that talks to a server |
| [`app/Sources/Preen/`](Preen/README.md) | The program: app entry, the firewall question panel, sleep and wake observers |
| `app/Sources/PreenMonitorCore/` | The monitor's decisions, tables and messages |
| `app/Sources/PreenMonitor/` | The monitor program: Endpoint Security clients and the line to the helper |
| [`app/Sources/PreenFilterCore/`](PreenFilterCore/README.md) | The network filter's decisions and messages |
| [`app/Sources/PreenFilter/`](PreenFilter/README.md) | The network filter program: the content filter, signatures and the line to the helper |

## How the parts fit

1. `Preen` starts and shows screens from `PreenUI`.
2. `PreenUI` shows the state that `PreenKit` holds.
3. `PreenKit` runs the engine as a program and reads its answers. For system places it talks to the root
   helper over XPC, the message system between Mac processes.
4. `PreenMonitor` is separate from the window. It asks the root helper about files.
5. `PreenFilter` is separate too. It gets rules from the root helper and tells it of ended connections.

## Use

```sh
swift build --package-path app
app/Tools/check-sources.sh app/Sources
```

The build makes the programs `Preen`, `PreenMonitor` and `PreenFilter`. Do not start them to check a change. Use the tests.

## Dependencies

- `PreenUI` depends on `PreenKit`. `PreenAccount` depends on `PreenKit` and odin-swift. `Preen` depends on all three.
- `PreenMonitor` depends on `PreenMonitorCore` and links Apple's `EndpointSecurity` library.
- The monitor and the window share no code.
- `PreenFilter` depends on `PreenFilterCore` and uses Apple's `NetworkExtension`.
- `PreenFilterCore` depends on Foundation only.
- `app/Tests/` depends on the four libraries.

## Rules

- The window never deletes files itself. Removal belongs to the engine, which checks protected paths and
  plans first. The source check enforces this.
- Only `app/Sources/PreenKit/EngineClient.swift` starts a process, and only the engine.
- Only `app/Sources/PreenKit/HelperClient.swift`, `app/Sources/PreenMonitor/HelperConnection.swift` and
  `app/Sources/PreenFilter/HelperLink.swift` use XPC. Each checks who is on the other end before it sends
  anything. `app/Sources/PreenFilter/CodeReader.swift` alone reads other programs' signatures.
- Only `app/Sources/PreenKit/MonitorService.swift` asks macOS about the monitor's system extension.
- Only Swift files and files named exactly `README.md` may lie here.
- Logic that needs a test goes in a library, not in a program.

## Test

```sh
swift test --package-path app
app/Tools/check-sources-test.sh
```

See `app/Tests/`.

## Not finished

- The monitor is not in the app bundle and has never run against real macOS events.
- The network filter is not in the app bundle and has never run.
- Real-time protection has one row on the Protection page. It was never used with a real monitor.
- The card of found files (`app/Sources/PreenUI/MonitorFoundCard.swift`) was tested with fakes only.
