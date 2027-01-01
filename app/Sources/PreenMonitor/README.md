# app/Sources/PreenMonitor

The monitor of real-time protection. It is meant to run as a macOS system extension. It uses Endpoint
Security, Apple's interface that reports program starts and file events and lets a program refuse some.

The monitor stops known harmful software from starting. It holds no rules and reads no files. The root helper
in `core/` checks files. The monitor answers from a table in memory and asks the helper about the rest.

**State: it builds, also as a system extension. It has never run against real macOS events.**

## Contents

| Path | What it does |
|---|---|
| `app/Sources/PreenMonitor/main.swift` | Starts the helper link, makes the three clients and tries a failed client again every 30 seconds |
| `app/Sources/PreenMonitor/ESClientA.swift` | First client: program starts, and files closed after a write or a writable mapping, moved, cloned, hard linked or removed |
| `app/Sources/PreenMonitor/ESClientB.swift` | Second client: opens of held files, and of no other file |
| `app/Sources/PreenMonitor/ESFollow.swift` | Third client, only listens: what followed programs start and do to files |
| `app/Sources/PreenMonitor/ESArguments.swift` | The one place that reads the arguments of a program |
| `app/Sources/PreenMonitor/ESFacts.swift` | Copies what is needed out of a macOS message |
| `app/Sources/PreenMonitor/HelperConnection.swift` | The XPC connection to the helper's monitor service |

A held file is one the helper found to be malware and the person has not chosen to keep.

## Following agents

The helper names the processes of the person's AI agents and `ESFollow.swift` tells what they start and which files
they change: paths only, never contents, no file is opened. The logic is `Follower` in `../PreenMonitorCore/`.

Cost, by what is heard:

- Starts, forks and ends stay subscribed once the third client exists. With a helper that cannot follow (it does
  not know `follow_ready`), or none, their messages are not read.
- With a helper that can: every program start of the Mac has its arguments read and is kept for 10 seconds, at
  most 16 MB of arguments in all.
- While something is followed: also every file that is created, closed after a change, renamed or removed on the
  whole Mac. Each one is looked up by its process. This is the expensive part, and it ends with the last agent.

None of this answers anything, so it cannot delay a program start. No authorisation event was added.

The helper is told `follow_ready` only while this client exists and is subscribed, and `"on":false` when that is
lost. A client that cannot be made or subscribed is tried again every 30 seconds, like the other two. It changes
nothing of the state the monitor reports.

## What it needs to run

- A provisioning profile with Apple's Endpoint Security entitlement.
- Full Disk Access, which the person gives in System Settings.
- The approval of the person for the system extension, and root rights, which macOS gives an extension.
- A release signature. Without one it does not connect to the helper.
- The root helper of the same developer team.

## Use

```sh
swift build --package-path app
make monitor
```

`make monitor` puts the program into `build/dev.koushamad.preen.monitor.systemextension`, unsigned.
`make app` puts it into the app only with a real `SIGN_ID`, `MONITOR_PROFILE` and `APP_PROFILE`.

There is no safe way to try the program by hand yet. A test by hand needs the signed and approved extension.

## Dependencies

- `app/Sources/PreenMonitorCore/` for every decision.
- Apple's `EndpointSecurity`, `XPC` and `Security` libraries.
- The service `dev.koushamad.preen.helper.monitor` of the root helper.
- The `Makefile` builds the extension from this program. No other code depends on this directory.

## Rules

- It fails open: a program it cannot judge in time is allowed. It waits at most 2 seconds, and never more
  than half of the time macOS gives. A fault in Preen must not stop the Mac from working.
- A path that is cut short or is no valid name is not used. The table still judges the program by its
  identity and signature, and a check that cannot be sent is counted as a missed event.
- Every message that asks for an answer gets one.
- A failure of the second client leaves the monitor running, without holds.
- A hold is on paths. A new hard link, a move of the file and a move of a folder above it add the new path. At
  most 64 paths are held for one file. A path that is not held is counted as a missed event. A name made while
  the monitor was not running is not known.
- The requirement for the helper is set before the connection starts. No other program gets a message.
- No file parser, rule reader or network code belongs here. A bad file must not crash the part that macOS
  waits for.
- Only `HelperConnection.swift` uses XPC. `app/Tools/check-sources.sh` enforces this, and fixes the text
  of the requirement.
- `ESClientA.swift` and `ESFollow.swift` read Apple fields whose names hold banned words. The check allows
  those reads only.
- Only `ESArguments.swift` reads the arguments of a program, and nothing reads its environment. The check of the
  sources enforces both.

## Test

This target has no tests. The logic is in `app/Sources/PreenMonitorCore/`, which is tested:

```sh
swift test --package-path app --filter PreenMonitorCoreTests
```

## Not finished

- macOS loads and runs the monitor of the released 0.16.7 (seen on one Mac on 2027-01-01). Both clients were refused
  there with "not permitted", so it received no event. It has never been seen at work on real events.
- The row on the Protection page that turns it on and off was tested with fakes only.
- No full test by hand with a signed build has run.
- Uninstalling Preen does not yet turn the extension off.
