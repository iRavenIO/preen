# Plan: quit to uninstall, and the permissions and settings of an app

Date: 2026-11-15
Design: [../design/2026-11-15-uninstall-and-permissions.md](../design/2026-11-15-uninstall-and-permissions.md)
Status: U1 to U11 built and committed. U12 is open (only if H3 asks for it). U13 is open: hand tests H1 to H10 are built, not run (design, Status). `.claude/rules/project.md` already carries the owner's rules

## Outcome

`preen permissions` shows which app holds which permission, by app and by permission, and says
"unknown" where it cannot read. `preen permissions reset NAME` resets one app's permissions with
`tccutil` and checks the result. `preen clean applications --app NAME --apply --quit` quits a running
app the polite way, stops its launch agents, checks that nothing of it runs, removes it, and resets
its permissions before the bundle goes. The window does the same with "Quit and Uninstall", a
"Permissions and settings" part, and a Permissions filter.

Done means:

- Every test of design section 13 exists and passes.
- A plan and a run without the new fields give the same events as before (goldens unchanged).
- Read only on the reference Mac: `preen permissions` without Full Disk Access says `unknown` with
  the reason and never "none"; every dry run quits, stops and resets nothing.
- No quit, stop, reset or removal on the reference Mac without the owner's yes (hand tests H1 to H9).

## Ground rules

- All of part 1's rules. No test reads a real privacy database, `clients.plist` or `ncprefs.plist`,
  runs `tccutil`, `launchctl`, `systemextensionsctl`, `scutil` or `profiles`, or quits a real app.
  Fixtures are written by hand or built by the test in a temporary folder.
- One step, one commit on `main`, tests included, pushed before the next step on the same files.
- One owner per package at a time. Sonnet builds; Opus reviews every step marked "review", and its
  findings are fixed before the commit.
- The lead reads the full diff of `plan`, `executor`, `records`, `serve`, `engine`, the engine client,
  and every file that runs a command or quits a process, and runs: `gofmt -l .`, `make vet`, `make
  test`, `make test` with the test tag, `go test -race ./...`, `swift build`, `swift test`.
- A brief names the step, the design sections, the files it may and may not touch, the proof
  commands, and what it must not do: touch the real home, run `tccutil`, `launchctl` or `sudo`,
  quit a process, commit, push.

## Work that touches the same packages now

At the time of writing other work owns these, and the working tree has uncommitted changes in them
(the permanent-delete steps P0 and P1 and the scanner steps):

- `core/scanner`, `core/plan`, `core/executor`, `core/records`, `core/fsx`, `core/catalogue`;
- all of `app/`;
- also changed in the tree: `core/cmd/preen/log.go` and tests, `core/serve/gone_test.go`,
  `core/engine/engine_test.go`.

So the steps run in this order:

| Phase | Steps | Packages | Can start |
|---|---|---|---|
| A | U1, U2, U3, U4 | `core/perms` (new), `core/memory`, `core/startup`, `core/procs` | Now; none is owned by other work |
| B | U5 | `core/records` | When the permanent-delete step P0 is committed |
| C | U6, U7 | `core/plan`, `core/executor` | After the permanent-delete steps that touch them (P2 to P5), since design 6.2 builds on their bundle pre-check |
| D | U8 | `core/engine`, `core/serve`, `core/cmd/preen` | After C, and after the open changes in `cmd/preen` and `serve` are committed |
| E | U9, U10, U11 | `app/` | When no other step owns `app/` |
| F | U12, U13 | `core/root` and the reference Mac | U12 only after hand test H3 |

## Steps

### U1. Read the privacy databases (`core/perms`, new)

- The service table of design 5.3: Apple's documented short names, the `kTCCService` key, plain
  name, pane key, and whether Preen may reset it. Engine data with a test.
- The TCC reader of design 5.1 and 5.2 through cgo and the system SQLite library: folder by handle,
  file checked with no follow, read only, `query_only`, fixed statements, `immutable=1` for the
  person's database, the `-wal` check, bounds, identity before and after, the version list (37), the
  column check, the value mapping, `unknown` with a reason for every failure.
- Paths are a seam: test builds point both databases into the fake home and the fake system root.
- Files: `core/perms` (new: `services.go`, `tcc.go`, `tcc_release.go`, `seams_test_tag.go`, tests),
  the root `Makefile` only if a link flag is needed.
- Proven by: `make vet`, `make test` (both tags, `-race`); the test databases of design 13 (versions
  36, 37 and 38, missing column, wrong type, unknown values, path clients, Automation targets, row
  bound, link, wrong owner, replaced file, `-wal` present, not a database); a test that a write
  through the reader's handle fails.
- Review: yes (it reads system databases).

### U2. Other sources and the snapshot (`core/perms`)

- Strict readers of design 5.3: `clients.plist` (only `BundleId` and `Authorized`), `ncprefs.plist`
  (only `bundle-id`), `systemextensionsctl list` and `scutil --nc list` through a read-only runner
  in the style of startup's (absolute path, vetted binary, fixed environment, no shell, timeout,
  output cap), `profiles list` for the note only.
- The tie rules of design 5.3 against the app index of `core/apps`; startup rows through
  `core/startup`'s exported list (no copy of its rules).
- The snapshot of design 5.4: kept eight for 15 minutes, rows, sources and their states.
- Files: `core/perms`.
- Proven by: `make vet`, `make test` (both tags, `-race`); fixtures by hand with a broken form each;
  tie tests with nested, shared, path and gone ids, complete and incomplete index.
- Review: yes (it runs system commands).
- After U1.

### U3. The quit for an uninstall (`core/memory`, `core/procs`)

- An exported function that, for one bundle path and its parts, takes a process snapshot, works out
  the running set of design 4.1, applies every never rule (memory's list, `com.apple.`, Preen,
  protected ids passed in by the caller, ancestors, other users, bare processes), and for a clear
  set asks each application to quit through the existing native call, with its identity check,
  waits, and reports per application. Accessory apps are allowed only through this function (open
  point 2). It marks memory's force table on "still running", so memory's `force` works unchanged.
- The re-check of design 4.3 step 7 as its own function, so the executor can call it.
- `procs`: a function that lists the processes of a running set with names, using the existing
  snapshot; no new native code.
- Files: `core/memory` (new `uninstall.go`, tests), `core/procs` (one function, tests).
- Proven by: `make vet`, `make test` (both tags, `-race`); every case of design 13 "Quit phase" that
  lives below the executor.
- Review: yes (it ends programs).
- Can run beside U1 and U2.

### U4. Stopping an app's jobs (`core/startup`)

- Exported: the labels of the person's domain tied to an app by rules 1, 2 and 4, with their loaded
  state, and a stop that runs `launchctl bootout gui/<uid>/<label>` through the existing change
  runner with every lock of startup section 6, returning the argument list run and its status.
- No record writing inside: the caller writes the `startup` record.
- Files: `core/startup`.
- Proven by: `make vet`, `make test` (both tags, `-race`); tests with recorded `launchctl` texts.
- Review: yes (it changes launchd state).
- Can run beside U1 to U3.

### U5. Records (`core/records`, `core/cmd/preen/log.go`)

- Kind `permission`; fields `plan`, `app_key`, `via` on `quit`; `plan` on `startup`; run fields
  `quits` and `settings`. The reader accepts them; old lines still read. `preen log` shows them.
- Files: `core/records`, `core/cmd/preen/log.go` and its tests.
- Proven by: `make vet`, `make test` (both tags); round trips; an old log reads.
- Review: no (no removal), the lead reads the diff.
- Phase B.

### U6. Reset action (`core/perms`)

- The `tccutil` runner of design 6.3 behind a seam, the id and service rules of 6.1, the read back of
  6.4, and the standalone action of 6.8 on a snapshot: asked line, run, outcome line, dry run.
- Files: `core/perms`.
- Proven by: `make vet`, `make test` (both tags, `-race`); the exact argument lists; every refusal
  (`All` without id, `com.apple.`, Preen, protected, unknown service, as root); `gone`,
  `still-there`, `unknown`; nothing runs when the asked line fails.
- Review: yes (it changes privacy settings).
- After U1, U2 and U5.

### U7. Plan and executor (`core/plan`, `core/executor`)

- Plan: `quit_apps` and `settings_apps` in the request and the plan; the `needs_quit` mark of
  design 4.2; `quits` and `settings` in the plan; refusals `quit-refused` and `this-session`.
- Executor: the restated fields and the two mismatch errors; the quit phase of 4.3 before any item;
  the wait for a decision of 4.4 through a decision channel the engine feeds; the order of 6.2 with
  the bundle pre-check, the stops and the resets; the launch-agent stop before its move (6.6) for
  every uninstall; the dry run of 4.6.
- Files: `core/plan`, `core/executor`.
- Proven by: `make vet`, `make test` (both tags, `-race`); a golden that a plan without the new
  fields is unchanged; every executor case of design 13.
- Review: yes (removal, quitting, settings).
- Phase C. Two builders one after another: plan first, then executor.

### U8. Engine, protocol, command line (`core/engine`, `core/serve`, `core/cmd/preen`)

- Capabilities, the request and event fields of design section 7, `quit_decision`, `permissions`,
  `permissions_reset`; goldens and recorded streams.
- `preen permissions` with `--by-service`, `--app`, `--service`, `--json`; `preen permissions reset`
  with `--apply` and `--yes`; `--quit` and `--keep-settings` on `preen clean`; the terminal prompt
  for Force Quit, Try Again and Skip; Skip without a terminal.
- Files: `core/engine`, `core/serve`, `core/cmd/preen` (new `permissions.go`, changes in `clean.go`).
- Proven by: `make vet`, `make test` (both tags, `-race`); goldens for each command, each refusal and
  each new event; an old request gives today's events.
- Review: yes (it talks to the engine).
- Phase D.

### U9. Window: permissions (`app/`)

- The models for the `permissions` snapshot; the "Permissions and settings" section in the opened
  app row; the Permissions filter sorted by permission, with the sections for gone apps and untied
  rows; the Full Disk Access banner; Reset Permissions… with its confirmation.
- `PreenUI/PrivacySettings.swift` with the fixed table of design 9.3, and `check-sources.sh` with a
  passing and a failing case.
- Files: `app/Sources/PreenKit` (new `PermissionsModel.swift`, `PermissionsText.swift`),
  `app/Sources/PreenUI` (new `PermissionsView.swift`, `PrivacySettings.swift`, the app row),
  `app/Tests`, `app/Tools/check-sources.sh`, `app/Tools/check-sources-test.sh`, `docs/screens`.
- Proven by: `swift build`, `swift test`, `make vet`, `make test`; pictures with `make screens`.
- Review: yes, for the source check change.

### U10. Window: quit and uninstall (`app/`)

- The uninstall tick of a running app with the capability; the "Permissions and settings" tick;
  the confirmation texts of design 9.2; the `quit_pending` card with Try Again, Force Quit… and
  Skip; the Force Quit confirmation with Cancel as default and the arming delay; the done lines.
- `plan` and `execute` carry the same `quit_apps` and `settings_apps`.
- Files: `app/Sources/PreenKit/ModuleModel+Apps.swift`, `AppPlan.swift`, `AppText.swift`,
  `EngineClient.swift`, `app/Sources/PreenUI/AppPlanView.swift`, `AppsReviewView.swift`,
  `DoneView.swift`, `app/Tests`.
- Proven by: `swift build`, `swift test`; tests that the fields match between plan and execute, that
  Force Quit is never the default button, and that nothing is sent without the capability.
- Review: yes (it talks to the engine).
- After U9.

### U11. Pictures and documents

- `make screens` for the Permissions filter, an opened app row, the confirmation of a running app,
  the still-running card and the done screen.
- README, foundation section 17 rows from design section 11, this plan's status.
- Review: no.

### U12. Root reset (`core/root`, `core/cmd/preen/root.go`), only if H3 asks for it

- The typed action `reset-permission` of design 6.5 with every check from scratch, `--dry-run`, and
  the `root` record; the helper's field set when the helper exists.
- Proven by: `make vet`, `make test` (both tags, `-race`). No test runs as root.
- Review: yes.

### U13. Real-machine check

Without the owner (read only, allowed):

- `preen permissions` and `--json` from a terminal without Full Disk Access: every TCC source
  `unknown` with the reason; Location, Notifications, system extensions and VPN rows as the survey
  of design section 3.
- `preen clean applications --app <a running app>` as a dry run: "would first ask … to quit", what
  would be stopped, what would be reset; nothing changes.

Needs the owner at the keyboard, each with its own yes. Until run: "built, not run".

- H1 to H9 of design section 14, with the commands written there. H1 and H8 change nothing but need
  Preen with Full Disk Access and the owner watching System Settings.
