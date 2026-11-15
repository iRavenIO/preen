# Part 6 plan: Startup items

Date: 2026-11-15
Design: [../design/2026-11-15-part6-startup.md](../design/2026-11-15-part6-startup.md)
Status: S1 to S5 and the Go part of S6 are done. The window's tests were written and run in a
stand-in harness; `swift test` itself waits for the Xcode licence. The hand tests of S6 are open:
built, not run on the reference Mac.

## Outcome

`preen startup` lists login items, launch agents and launch daemons with their app, program and
state. `preen startup disable X`, `enable X` and `remove X` change one item the person names, and
`sudo preen root disable-daemon` and `enable-daemon` do the same for a daemon. The window has a
Startup screen with the same.

Done means:

- Every rule of design sections 3, 5 and 6 has a test.
- A dry run on the reference Mac lists the items of the survey (design section 2), shows the
  token-bearing daemon without its arguments, and changes nothing.
- No launchd state and no file of the reference Mac is changed by this part's work without the
  owner's yes.

## Ground rules

- All of part 1's rules. No test runs `launchctl`, reads the real `~/Library/LaunchAgents`,
  `/Library/LaunchAgents`, `/Library/LaunchDaemons` or `/private/var/db/com.apple.xpc.launchd`,
  asks Launch Services, or moves a real file.
- Recorded `launchctl` texts in `testdata` are written by hand from the shapes in the research
  file. Nothing is pasted from a real Mac.
- One step, one commit, tests included, pushed. One builder per step; steps that share a package
  run one after another.
- Every step that runs `launchctl`, moves a file or talks to the engine gets an independent review
  before the commit, and its findings are fixed first.
- The module is shown in `hello` in every build; the hidden-module seam is gone.

## Steps

### S1. The list (`core/startup`, new)

- Folder reading of design 3.1 through handles, plists parsed in memory. The parser of `core/apps`
  gets one new function that returns the named keys of design 3.2 (Label, Program,
  ProgramArguments' program and script, BundleProgram, Disabled, RunAtLoad, KeepAlive,
  StartInterval, StartCalendarInterval, WatchPaths, AssociatedBundleIdentifiers) and nothing else.
- The read-only `launchctl` runner as an owner command, with the seven forms of design 3.1 only,
  behind a seam. Strict parsers that fail to `unknown`.
- The login helper map of the engine's own user id.
- Rows, app tie (design 3.3), program state, `broken`, `change`, locks and `why_not` (design
  section 6), notes. Snapshots: the last eight for 15 minutes.
- The protected-apps catalogue gets Tailscale's real id, `io.tailscale.ipn.macos`.
- Files: `core/startup`; `core/apps/bundle.go` (the new parse function only);
  `core/catalogue/entries/protected-apps.yaml`. The `programPresent` rule of `core/root` is reused,
  moved to a shared place if needed, not copied.
- Proven by: `make vet`, `make test` (both tags), `go test -race ./startup/...`; the secret-dropping
  test (a token in arguments and environment appears in no row).
- Review: yes (it runs `launchctl` and reads launchd's files).

### S2. Actions as the person (`core/startup`, `core/records`, `core/paths`)

- Disable, enable and remove of design 5.2 to 5.4: the re-checks, the exact argument lists in
  order, the read-back, the results and reasons.
- Remove through the existing Trash mover. The narrow path check for one plist directly in
  `~/Library/LaunchAgents`, beside the existing checks, which are not loosened.
- The `startup` record kind, asked then outcome; nothing runs when the asked line fails.
- Dry run for every action.
- Files: `core/startup`, `core/records`, `core/paths` (the narrow check only).
- Proven by: `make vet`, `make test` (both tags, `-race`); a test that the general path check gives
  the same answers as before for `~/Library/LaunchAgents` (the folder itself is refused, a file
  inside it was already allowed, as the leftovers of apps need).
- Review: yes (it changes launchd state and moves files).
- After S1.

### S3. Root actions (`core/root`, `core/cmd/preen/root.go`)

- `disable-daemon` and `enable-daemon` of design 5.5, with the gate, the plist checks, the app tie
  and the protected lock (from `core/startup`), the read-back and the `root` records.
- `sudo preen root disable-daemon LABEL` and `enable-daemon LABEL`, each with `--dry-run`.
- Files: `core/root`, `core/cmd/preen/root.go`.
- Proven by: `make vet`, `make test` (both tags, `-race`). No test runs as root.
- Review: yes.
- After S1. Can run beside S2: the packages differ.

### S4. Engine, protocol and command line

- Engine methods, the requests `startup` and `startup_change` and their events, the capability in
  `hello` (behind the test-only option until S6), recorded streams and goldens.
- `preen startup`, `disable`, `enable`, `remove`, with `--json`, `--apply`, `--yes` and the name
  rules of design section 7.
- Files: `core/engine`, `core/serve`, `core/cmd/preen` (a new `startup.go`).
- Proven by: `make vet`, `make test`; goldens for each command and each refusal.
- Review: yes (it talks to the engine).
- After S2 and S3.

### S5. Window (`app/`)

- The Startup screen of design section 7: sections, filters, search, sort, switches, Remove,
  locks, the System Settings button, the `sudo` line with Copy, the confirmations.
- `app/Tools/check-sources.sh` allows `SMAppService.openSystemSettingsLoginItems()` in one named
  file and nowhere else, with a test in `check-sources-test.sh`.
- Pictures with `make screens`.
- Files: `app/Sources/PreenKit` (a startup model and texts), `app/Sources/PreenUI` (the view and the
  sidebar row), `app/Tests`, `app/Tools/check-sources.sh`, `app/Tools/check-sources-test.sh`,
  `docs/screens`.
- Proven by: `swift build`, `swift test`, `make vet`, `make test`.
- Review: yes, for the change to the source check.
- After S4.

### S6. Real-machine check

Without the owner (allowed, read-only):

- `preen startup` and `preen startup --json` on the reference Mac, compared with the survey: the 4
  home agents, the one daemon with no arguments shown, the app services, the 4 broken login
  helpers, the notes.
- Every action as a dry run on a real row.
- The module is shown in `hello`. README, foundation section 17 rows, this plan's status.

Needs the owner at the keyboard, each with its own yes:

- Disable, enable and remove of a test agent: the check writes one plist with a harmless program
  into `~/Library/LaunchAgents`, loads it, then runs the three actions and Put Back. This changes
  the real home and launchd state.
- `sudo preen root disable-daemon` and `enable-daemon` on a test daemon the owner agrees to.
- The System Settings button in the built app.

Until these run, the actions are "built, not run on the reference Mac".

## Order

```
S1 -+-> S2 -+-> S4 -> S5 -> S6
    +-> S3 -+
```

S2 and S3 both start after S1 and touch different packages.
