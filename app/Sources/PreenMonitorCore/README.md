# app/Sources/PreenMonitorCore

The logic of the monitor, apart from macOS security events. It decides whether a program may start and a
held file may open, keeps the verdicts in memory, and talks to the root helper through two small interfaces.
Because it calls no Endpoint Security and no XPC, tests can run all of it with fakes.

## Contents

| Path | What it does |
|---|---|
| `app/Sources/PreenMonitorCore/MonitorEngine.swift` | Answers starts and opens, asks for checks, reports changes of the held list |
| `app/Sources/PreenMonitorCore/ExecDecision.swift` | The rule for one program start: allow, deny or ask |
| `app/Sources/PreenMonitorCore/VerdictTable.swift` | Denied, kept, held and clean files; denied code hashes and teams |
| `app/Sources/PreenMonitorCore/HelperLink.swift` | Greeting, checks, the helper's table, state reports and reconnecting |
| `app/Sources/PreenMonitorCore/MonitorMessages.swift` | Writes and reads the JSON messages to and from the helper |
| `app/Sources/PreenMonitorCore/MonitorSeams.swift` | The interfaces `FileChecker` and `MonitorClock`, and tick conversion |
| `app/Sources/PreenMonitorCore/MonitorStartup.swift` | Which state to report when a client could not be made |
| `app/Sources/PreenMonitorCore/SequenceGap.swift` | Counts events that macOS dropped |
| `app/Sources/PreenMonitorCore/PathBytes.swift` | Whether the bytes of a path name a file, how a name joins its folder, and whether a close may have changed a file |
| `app/Sources/PreenMonitorCore/Unchecked.swift` | The files that started before a verdict came |
| `app/Sources/PreenMonitorCore/FollowFiles.swift` | Which changes a clone, a hard link, an exchange and a close are told as |
| `app/Sources/PreenMonitorCore/FileIdentity.swift` | Names one version of a file: device, inode, size and change time |

## Following agents

| File | What it does |
|---|---|
| `FollowMessages.swift` | The helper's `follow` list, the events of `agent_events`, the limits of paths and arguments |
| `FollowTree.swift` | The followed processes (at most 65,536) and the starts, forks and ends of the last 10 seconds (at most 20,000, and 16 MB of arguments) |
| `FollowQueue.swift` | The events that wait: the same operation of one program on one path in one second is one with a count, unless another came between; 2,000 a second, 10,000 waiting; what does not fit is dropped and counted |
| `Follower.swift` | Joins them, sends batches of at most 500 events and 64 KiB (the helper's limit for one message), the next one only after `ok` |

A process is followed when the helper names it, or when its parent is followed. An empty list ends everything.

- The helper is told of starts, not of forks. So a process that only forked stands for nothing of its own: what it
  starts names the nearest process above that was told, and its file events carry that one's key.
- A list that names an earlier version of a living root means the process as it is now.
- `follow_ready` goes only after the greeting and while `Follower.clientHears(true)` holds; `"on":false` takes it back.
- Each start carries `uid`, the effective user of the program.
- Old facts leave by the clock, with at most one timer and none when nothing is kept.
The arguments of the last 10 seconds are kept in memory only.

## How a program start is decided

The first line that fits wins.

| Case | Answer |
|---|---|
| A platform binary (part of macOS) with no script | Allow |
| Preen itself: valid signature, own team and identifier, no script | Allow |
| The program or script is on the deny list and not kept | Deny |
| Something is not known yet | Ask the helper and wait; with no time to wait, allow |
| All is clean or kept | Allow |

A platform binary that runs a script is judged by the script alone. A refusal says which rule refused:
the file, the team or the code hash. A file the helper released starts also against team and code hash.

## What the helper is told

| Message | When |
|---|---|
| `monitor_changed` | A file was written, moved in or cloned. A moved or cloned file goes without an identity |
| `monitor_changed` with `program` | A program was let start without a verdict |
| `monitor_stopped` | A start or open was refused, with `by` "file", "team" or "cdhash" |
| `monitor_started` | Once for each file that started before its check ended and is then found harmful |

## Use

```swift
let engine = MonitorEngine(decision: decision, checker: link, clock: clock)
link.start(engine: engine)
```

`app/Sources/PreenMonitor/main.swift` does this with the real helper. The tests do it with fakes. The lines
above are a part of that file and do not run alone.

## Dependencies

- Foundation and `os` only.
- `app/Sources/PreenMonitor/` and `app/Tests/PreenMonitorCoreTests/` depend on it.
- The message format must match the monitor requests of the helper in `core/`.

## Rules

- It fails open. No answer in time, no helper or a broken reply means allow, then check later.
- It never waits longer than 2 seconds or half of the time macOS gives.
- Only malware is denied. An unwanted program starts, and is not remembered as clean.
- Each program start is answered exactly once.
- At most 4,096 messages wait for the helper. Room is kept for the 256 waiting checks, so none of them is
  dropped for another message. What does not fit is counted as missed. A check over 256 is not: its program is
  sent as a changed file, which is checked or counted.
- Only one state report is on its way at a time.
- Without a connection the changed paths are kept, each once, up to 1,000, and so are up to 1,000 started
  programs. Both are sent after the next hello. A message not yet answered when the line is lost is kept too.
- A path is taken only when it is whole, absolute, valid UTF-8 and without a zero byte.
- The last 4,096 files that started unchecked are remembered, each by device and inode, so a new mode or
  attribute does not lose one.
- No callback or connection is used while a lock is held, so a slow helper cannot block other events.
- A message is taken whole or not at all.
- A verdict made with other rules is dropped, so an old clean mark does not outlive its rules.
- When the helper goes away, the table stays: held files stay held.
- A push that cannot be read, or a table whose parts do not fit, ends the connection and is counted as missed.
  The helper sends the whole table after the next greeting. A report the helper refuses is counted too.
- A held file has at most 64 paths. A move replaces a path. A new table keeps the paths seen here for files
  that are still held.
- A newer monitor replaces this one, which then does not connect again.

## Test

```sh
swift test --package-path app --filter PreenMonitorCoreTests
```

## Not finished

- It has not been used with real macOS events or a real helper connection.
- Nothing here tells the person about a denied start. It only tells the helper.
- A refusal while there is no connection is not kept. The next one is told.
