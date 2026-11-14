# Part 2 plan: app window and the Cleanup module

Date: 2026-11-13
Design: [../design/2026-11-11-foundation.md](../design/2026-11-11-foundation.md), sections 9, 10, 12
Status: built (2026-11-14), steps 1 to 7 committed; the real-machine check is partly done

Real-machine check so far (reference Mac, ad hoc build): the app starts its bundled engine, the
version check passes, the Start and Scanning screens work against the real engine. The scan then
waited on the macOS prompt for Downloads (design section 16), which is the owner's to answer.
Results, Review, a dry run and Done in the real window are still to be looked at; they are
covered by the rendered pictures and the model tests only. No real run from the app has been
made.

## Outcome

`Preen.app`, a native window for the Cleanup module. It starts the bundled `preen serve`, talks JSON
lines to it, and gives the same flow as the command line with real checkboxes: Start, Results,
Review, Done. It holds no rules and removes nothing itself.

Done means:

- `make app` builds `build/Preen.app`, universal, with the engine inside, signed ad hoc so it runs
  on this Mac. Developer ID signing is part 8.
- On a real Mac the app scans, shows every group as a tile with its size, lets the person tick and
  untick items and whole groups, runs a dry run or a real run, and shows what was removed, what
  was refused and why, and the space that came back.
- Without Full Disk Access the app says so on a first-launch screen and in every group it cannot
  read, and opens the right page of System Settings.
- The engine dying, a protocol mismatch, an expired scan and a cancelled scan each have a screen
  state, and none of them leaves the window stuck.
- A check in `make vet` fails if the app's source uses any call that removes, moves or renames a
  file.
- Every screen has a rendered picture from recorded data, and the real app was opened on this Mac
  and looked at.

## Ground rules

- Swift 6, SwiftUI, macOS 14 or later (the Observation framework). No third-party packages.
- Built with Swift Package Manager from `app/`, not an Xcode project, so the build is a plain
  command and the files diff cleanly. The Makefile assembles the bundle.
- Two targets: `PreenKit`, a library with the engine client, the models and the screen logic, and
  `Preen`, the executable with the views. Everything that decides something is in `PreenKit` and
  has unit tests.
- The app never touches the files it shows. It reads nothing from the scanned folders: sizes,
  dates, groups, preselection and reasons all come from engine events.
- Wording, artwork and icons are our own. Small control glyphs (chevrons, checkmarks) may come
  from the system's symbol set. Module illustrations and the app icon are drawn in code.
- Tests never start the real engine against the real home. App tests use recorded event streams
  or a test build of the engine on a fake home.
- One step, one commit, tests included, pushed.

## Steps

### 1. Engine: what the window needs to ask

- `hello` answers with the modules the engine offers, each with its id, title, one line of
  explanation and its groups (id and title). Group titles move from the command line into the
  catalogue data, so the command line and the app show the same names from one source.
- `scan_done` groups carry their title.
- New request `status`: engine version, Full Disk Access (`granted`, `denied`, `unknown`) and the
  state of each location that needs it, the same answers as `preen doctor`.
- All additive; the protocol version stays 1. Recorded streams and tests updated.

### 2. App scaffold and bundle

- `app/Package.swift`, `PreenKit`, `Preen`, a test target.
- `make app`: builds the app for arm64 and x86_64, joins them, builds the engine, assembles
  `build/Preen.app` (`Contents/MacOS/Preen`, engine at `Contents/Helpers/preen`, `Info.plist`,
  icon), signs it ad hoc.
- The app icon is rendered by a small Swift script into an `.icns` at build time.
- Test: the bundle has the expected layout, both binaries are universal, `codesign --verify` passes.

### 3. Engine client (`PreenKit`)

- Starts the bundled engine with a fixed minimal environment, finds it only inside its own bundle.
- One reader for stdout (events), one writer for stdin (requests), stderr captured to the app log.
- Request ids, a typed event stream per request, `hello` version check before anything else.
- Detects the engine exiting and reports it once, with the exit status.
- Tests: decode every recorded stream in `core/serve/testdata`; a fake engine (a small script that
  replays a stream) for start, mismatch, early exit and slow output.

### 4. Screen logic (`PreenKit`)

- One model per module with the states Start, Scanning, Results, Review, Running, Done, plus
  Failed and Interrupted.
- Selection: starts from the preselected items; ticking a group ticks every item in it; partial
  and blocked items show their reason and cannot be ticked; `review` items can be ticked;
  `never-auto` items ask for confirmation one at a time when the run starts and send
  `confirmed: true` only for those confirmed.
- The dry-run switch is on by default in the first release.
- If the scan is older than the plan limit when the person presses Clean, the model asks for a new
  scan instead of sending a plan the engine would refuse.
- Totals on the main button come from the selected items' sizes in the scan.
- Tests: every state change, selection rules, confirmation, expiry, engine exit at each state.

### 5. Screens

- Window: translucent sidebar (Cleanup only in released builds; modules of later parts hidden),
  dark content area with the purple to pink gradient.
- Start: title, one line, illustration, round Scan button.
- Results: a tile per group (title, size, state, Review button); one pill button with the selected
  total; Start Over; the dry-run switch. Groups that cannot be read say so on their tile.
- Review: groups on the left, items on the right with checkboxes, size, last used, reason for
  blocked or partial items; search; sort by size, name or date; "add to ignore list" through the
  engine's `ignore` request.
- Done: deleted, moved to the Trash, skipped and failed with reasons, space freed, free space
  before and after, a button that shows the operations log in Finder.
- A picture of each screen, in each main state, is rendered from recorded data to PNG files by a
  test, so a change of look is visible in review.

### 6. First launch and Full Disk Access

- Asks the engine for `status` at start. When access is denied: a short screen that explains
  what Full Disk Access is for, a button that opens the Full Disk Access page in System Settings,
  and "Continue without it".
- Rechecks when the app comes back to the front.
- Confirms on a real Mac the open point of design section 16: the engine started by the app uses
  the app's grant, not the terminal's. The grant itself is switched on by the owner.

### 7. Safety review and real-machine check

- A script run by `make vet` lists the Swift sources and fails on file-removing or moving calls
  (`removeItem`, `trashItem`, `moveItem`, `replaceItem`, `unlink`, `rmdir`, `rename`, `recycle`,
  and shell commands). The one call allowed to start a process is the engine start in `PreenKit`.
- An independent review of the engine client and the screen logic: nothing the app sends can make
  the engine do more than the command line would allow, confirmation is per item, the dry-run
  switch maps to `dry_run`.
- Open the real app on this Mac, scan, dry run, look at every screen, compare with `preen scan`.
  A real run from the app waits for the owner's yes.

## Order

```
1 -> 2 -> 3 -> 4 -> 5 -> 6 -> 7
```

Step 1 is engine work and can run while step 2 is set up.

## Not in this part

- Modules of parts 3 to 7, Overview (it arrives with the second module), the menu bar app.
- Developer ID signing, notarization, updates (part 8).
