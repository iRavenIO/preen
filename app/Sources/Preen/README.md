# app/Sources/Preen

The program itself. It starts the app, builds the models once and connects them to each other and to macOS. It
holds little logic: that is in `app/Sources/PreenKit/`, and the screens are in `app/Sources/PreenUI/`.

## Files

### Program

| File | What it does |
|---|---|
| `PreenApp.swift` | The entry point: `Shared` builds the client and models, `AppDelegate` starts the engine with the app, asks before quitting while a session is paused or a real run goes on (never at logout or restart, when the current item is finished and Preen quits; a quit with Continue is cancelled when a session is still paused after 5 seconds) and stops the engine, `PreenApp` declares the windows and the menu bar item. It hands the setup the server and the notification question; macOS is asked about notifications at launch only once the setup is finished. A closed main window opens on the Overview again |
| `AskPanelController.swift` | The one panel under the menu bar icon, or in the top right corner without it: Deny or Allow for a blocked site (at most three wait), Block or Allow for a question of strict mode, and the message about a dangerous action of an agent. A question comes first, then the message, then the sites. A question takes the place of a site's card unless its owner check runs, and of the message in every phase but while it pauses or stops. It also tells the message whether it can be drawn: not on a locked or sleeping Mac or without a screen. The message comes back after the question, with the time it had left. A message that only says an agent is paused steps aside for a question or a card and comes back after |
| `AppEndWatcher.swift` | Tells when an app has ended, so that its waiting update can be installed |
| `SystemStateWatcher.swift` | Watches sleep, screens off and the lock screen; readings wait while the Mac is away. The lock state is read from the login session, because any program can post the lock notifications |

## How the parts are wired

`Shared` makes one of each: the `EngineClient` for the engine at `Contents/Helpers/preen`, the `AppModel`, the
owner check with its one minute, the `XPCHelperClient` with `HelperModel` and `RootRelay`, the alert watcher and
the scan scheduler and the `AgentFileWatch` that asks the scheduler for a check when an agent file changed. Screens and the menu bar share them, so there is one engine and one helper connection.

## Use

Build from the repository root:

```sh
swift build --package-path app --product Preen
```

`make app` builds `build/Preen.app` with the engine and the helper inside. The program needs that bundle: run
alone, it finds no engine. Do not start it to check a change; use the tests.

## Dependencies

- Depends on `PreenKit`, `PreenUI` and `PreenAccount`, and on AppKit and SwiftUI. `Shared.server` owns the account and update models of the server in use.
- Nothing depends on it. The `Makefile` copies the built program into the app bundle.

## Rules

- Logic that needs a test goes in a library, because a program has no test target.
- `SystemStateWatcher.swift` only listens. `app/Tools/check-sources.sh` allows it the workspace's notification
  centre and four sleep and wake observers, and nothing else of `NSWorkspace`. `AppEndWatcher.swift` only listens
  too: the same script allows it the notification of an app that ended.
- No setting or panel allows a site by itself: Allow on the ask panel still asks the owner check.

## Test

There are no tests for this target. The models it wires are tested in `app/Tests/PreenKitTests/`.

## Not finished

- The ask panel's window behaviour and the sleep and lock notifications have no automatic test.
