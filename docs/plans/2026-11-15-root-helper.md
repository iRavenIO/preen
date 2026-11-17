# Plan: root helper

Date: 2026-11-15 (revised the same day for full root reach)
Design: [../design/2026-11-15-root-helper.md](../design/2026-11-15-root-helper.md)
Status: not started

## Outcome

Preen.app in `/Applications` installs a root helper once, with macOS's approval. After that the
Overview and the modules scan and clean system caches, logs and crash reports, root-owned apps and
their leftovers under `/Library`, and launch items for all users, through the root engine, in the same
session, plan and confirmation as the person's items, without a password. Everything root moves goes
to the person's Trash, and Preen can restore it. Free up runs without `sudo`.

Done means:

- Every rule of design sections 5, 6, 9, 10, 11, 13 and 14.2 has a test.
- `make app` (ad hoc) passes `make app-check`; a signed build also passes design 13.3.
- Hand tests T1 to T15 are written down with their steps; those the owner ran are recorded with their
  result, the rest are "built, not run".

## Ground rules

- All of part 1's rules. No test runs as root, runs `launchctl`, `purge`, `tccutil` or `codesign`
  against the installed app, registers a service, or touches the real `/Library`, `/Applications`,
  `/private/var` or the real home. The root engine's tests run as the person on the fake system root
  with the effective user behind a seam, as part 5's do.
- One step, one commit on `main`, tests included, pushed. Steps on the same package run one after
  another.
- Every step marked "Review: yes" gets an independent review before the commit; findings are fixed
  first. Every change to root catalogue entries, the allow-list or the protected list is "Review: yes"
  whatever else it touches.
- OWNER marks what needs Kousha at the keyboard. Installing, approving, re-registering or removing the
  helper, any real clean as root, and any `sudo` need his yes each time. Builders write such tests down
  and go on.
- The Developer ID identity name and team id are never written in the repo, a document, a commit or
  a log line.

## Steps

### R1. Keep AppKit out of root

- Move the Finder recycle bridge into `core/trash/recycle` (imported by the person's executor only).
  Move the quit call's AppKit code out of the package that holds `purge` and the figures.
- A test that `go list -deps` of the root engine's packages has neither.
- Files: `core/trash`, `core/memory`, `core/executor`, `core/plan` (imports), tests.
- Proof: `make vet`; `make test`; `go test -race ./trash/... ./memory/... ./executor/...`.
- Review: yes.

### R2. Scope, allow-list and protected list

- Catalogue field `scope` (`person` default, `root`), expected owners for root entries, load checks of
  design 6.4. `core/paths`: the root allow-list (6.2) and the root protected list (6.3) with the
  `restricted` flag check behind a seam, as data with tests.
- No root entry yet.
- Files: `core/catalogue`, `core/paths`, tests, `core/catalogue/testdata`.
- Proof: `make vet`; `make test` both tags; `go test -race ./catalogue/... ./paths/...`.
- Review: yes.

### R3. The root mover and Restore

- The executor gets a mover seam: the person's Trash mover (today) and the root mover (part 5's rename
  into the person's Trash by handle, the hand-over, the owner and mode record up to 100,000 entries).
  `delete` unreachable when root: the plan turns nothing into delete, the executor refuses it.
- Root action `restore` by root log line id (design 6.5).
- The root executor's lock file.
- Files: `core/executor`, `core/root` (`handle.go` reused, `restore.go` new), `core/records`, tests.
- Proof: `make vet`; `make test` both tags; `go test -race ./executor/... ./root/...`; the test that
  walks every action with the engine marked root and finds no unlink of an item.
- Review: yes.

### R4. The root engine: person, log, sessions, caps

- `core/root`: the person source (`sudo` or `helper`), the `admin` check behind a seam, root's log
  place from the user database, `forget-helper-floor` under `sudo`.
- An engine mode for root (`core/engine`): scans only `root` entries, plans with the 300 item and
  64 GB caps, makes a dry run at plan time and keeps it with the plan, re-checks at execute against
  it, ids bound to the person.
- Command line: `sudo preen root scan` and `sudo preen root clean` with `preen clean`'s selectors,
  dry run unless `--apply`.
- Files: `core/root`, `core/engine`, `core/plan`, `core/cmd/preen/root.go`, tests.
- Proof: `make vet`; `make test` both tags; `go test -race ./root/... ./engine/... ./plan/...`.
- Review: yes.

### R5. Root catalogue entries

- Cleanup: "System caches", "System logs", "System crash reports". Applications: root-owned bundles in
  `/Applications` and the four folders of part 5 as `scope: root`. Startup: the root snapshot of
  `/Library/LaunchDaemons` and `/Library/LaunchAgents`. Memory: root and system processes. Each with a
  matching and a non-matching tree on the fake system root.
- Files: `core/catalogue/entries/*.yaml`, `core/startup`, `core/memory`, `core/apps`, tests.
- Proof: as R4, and `preen rules` lists the root entries with their scope.
- Without the owner, on the reference Mac: `preen root scan --dry-run` as the person is not possible
  (needs root), so the builder runs the catalogue tests only. OWNER: `sudo preen root scan` read only,
  compared with `du` of the same places.
- Review: yes.

### R6. The helper handler (pure Go)

- `core/helper`: strict decode, the ops of design 10, one scan or run at a time, ids bound to the
  connection's person, the floor file, the access probe behind a seam, idle tracking with a clock seam,
  `exit`. Calls the root engine only.
- Files: `core/helper/*.go`, tests, a fuzz test for the decoder.
- Proof: `make vet`; `make test` both tags; `go test -race ./helper/...`;
  `go test -fuzz=FuzzDecode -fuzztime=60s ./helper/`.
- Review: yes.

### R7. The XPC listener and `preen-helper`

- `core/cmd/preen-helper`: started by launchd as root or exits; umask, environment; own team from its
  signature; the requirement of design 13.1; the listener; idle exit.
- `core/helper/xpc_darwin.c`, `xpc_darwin.go`; a test-tag in-process pipe in their place.
- Requirement builder as a pure function with goldens.
- Files: `core/cmd/preen-helper`, `core/helper/xpc_*`, tests.
- Proof: `make vet`; `make test`; `go list -deps ./cmd/preen-helper` has no `serve`, `cmd/preen`,
  recycle bridge; `otool -L` of a local build has no AppKit.
- Review: yes.

### R8. Bundle, Makefile, signing, checks

- Makefile: build number, helper build with the embedded Info.plist, plist template
  `app/Bundle/dev.koushamad.preen.helper.plist`, layout of design 12.1, `SIGN_ID`, inner-first signing.
- `check-bundle.sh` (design 12.4) and a new `app/Tools/check-requirements.sh` (13.3).
- Files: `Makefile`, `app/Bundle/*`, `app/Tools/check-bundle.sh`, `app/Tools/check-requirements.sh`.
- Proof: `make app && make app-check` (ad hoc). With the identity in the environment:
  `make app SIGN_ID="$PREEN_SIGN_ID" && make app-check && app/Tools/check-requirements.sh build/Preen.app`.
  OWNER only if the keychain asks for a password to sign.
- Review: yes.

### R9. Two engines in one session

- `serve`: `helper_state`, `root_call`, `root_event`, `root_reply`; capability `root-helper`.
- The person's engine: the session map (design 5.2), `scan_done` waiting for `R`, root failure as a
  note, cancel relay; the plan split and one `plan_ready` holding `Q` and its dry run (5.3); the run
  order and the merged results (5.4); expiry and run once across both (5.5); the records of 5.6. Free
  up, startup root rows, Restore and the privacy reads by the same relay.
- Files: `core/serve`, `core/engine`, `core/plan`, `core/executor`, `core/records`, goldens.
- Proof: `make vet`; `make test` both tags; `go test -race ./serve/... ./engine/... ./executor/...`;
  goldens for every message and failure, with a fake root engine.
- Review: yes.

### R10. The app side

- `PreenKit/HelperService.swift`, `HelperClient.swift`, `HelperState.swift`; the relay in `AppModel`;
  the root part of the one confirmation with the dry run's lines; `needs-helper` groups with Set Up;
  Settings "Administrator helper" with the two access lines and the Copy of the helper's path; Restore
  on the Done screen.
- The one Full Disk Access link moves into a shared view; `check-sources.sh` and its tests follow
  design 12.5.
- Files: `app/Sources/PreenKit/*`, `app/Sources/PreenUI/*`, `app/Tools/check-sources*.sh`,
  `app/Tests/*`.
- Proof: `swift build`; `swift test`; `make vet`; `app/Tools/check-sources-test.sh`; `make screens`.
- Review: yes.

### R11. Privacy database reader

- The read of design 9.2 for the system database, in the root engine, with the uninstall design's
  schema checks; `tccutil` as root only if that design's H3 says so (design open point 6).
- Files: `core/tcc` (or the uninstall design's package, whichever owns the reader), `core/root`, tests
  with a hand-written database in `testdata`.
- Proof: `make vet`; `make test` both tags; `go test -race` on the package.
- Review: yes.

### R12. Hand tests

All OWNER, each with its own yes, in this order. T6 before any test that cleans.

| Test | Exact steps |
|---|---|
| T1 Install | Build per R8 with the identity from a clean `git archive` export in a temp folder; `ditto` to `/Applications` while Preen is not running; open; Settings, Install Helper; allow in Login Items. Then `sudo launchctl print system/dev.koushamad.preen.helper` |
| T2 Access | Settings' two lines against System Settings, Privacy & Security, Full Disk Access |
| T6 Swapped helper | On a copy of the signed build in a temp folder, replace `Contents/MacOS/preen-helper` with an ad hoc signed program that only creates `/tmp/preen-swap-ran`; `ditto` it over `/Applications/Preen.app` while Preen is not running; open. Pass: `no-answer` or a launchd refusal in `sudo launchctl print system/dev.koushamad.preen.helper`, and no `/tmp/preen-swap-ran`. Put the real build back; delete the copy |
| T7 Rogue client | Build `app/Tools/rogue-client` (ad hoc, sends `hello` to the Mach service) and run it. Pass: no reply; nothing in root's log |
| T3 Scan | Overview with the helper `ready`. Pass: system groups with sizes close to `sudo du -sh /Library/Caches /Library/Logs /private/var/log`; nothing changed |
| T4 Free up | Memory, Free up. Pass: before and after; asked and outcome in `preen log` and in root's log |
| T5 One system cache | The owner ticks one entry of "System caches" he picks, confirms, then presses Restore on the Done screen. Pass: in his Trash and owned by him; back in place with root as owner after Restore; every log line |
| T8 Leftover | The owner plants with `sudo` a plist `/Library/LaunchAgents/dev.koushamad.preentest.leftover.plist`, owned by root, `Label` equal to its name, `Program` a path that does not exist, not loaded; scan Applications, select, confirm. Pass: in his Trash; log lines |
| T9 Root-owned app | The owner installs a small free app that installs root-owned into `/Applications`, then uninstalls it in Preen. Pass: in his Trash, or refused naming App Management; Restore works |
| T10 Update and downgrade | Install N+1 over N, then N-1 over N+1. Pass: `updating` then `ready`; then `older-than-before` and nothing runs |
| T11 Moved | Move Preen to the Desktop, open. Pass: `wrong-place` |
| T12 Remove | Remove Helper. Pass: `not-installed`; gone from `launchctl print system` |
| T13 Not an admin | A standard test account opens Preen. Pass: `not-admin` |
| T14 Idle | Close the window, wait 20 seconds. Pass: no `preen-helper` process (`pgrep -x preen-helper` empty) |
| T15 Cap | Select more than 300 system items (or plant enough empty test entries with `sudo`). Pass: `too-large`; nothing moved |

- Results go into the design's section 16 and the foundation's section 16.
- Review: no.

### R13. Documents

- Foundation sections 2 and 4 (the helper is Go, the root engine), 7 (root's protected list), 17 (the
  rows of design 17). Part 5: section 3's "a bundle is never moved by root" changed by design 6.5,
  section 6 replaced. Part 6 memory section 4, startup 5.5, permanent delete's root rows: point to the
  helper.
- Files: `docs/design/*.md` only.
- Proof: read through; a search of `docs/design/*.md` for the long dash (U+2014) finds nothing.
- Review: no.

## Order and what can run while waiting

R1 to R4 run one after another (they share `core/root`, `core/executor`, `core/plan`). R5 after R4.
R6 and R7 after R4; R8 beside R6 and R7 (other files). R9 after R5 and R7. R10 after R9. R11 after the
uninstall design's reader exists. R12 waits for the owner; R13 last. The later section 18 (watching and
protecting) is not in this plan: it starts with the owner filing Apple's entitlement request.
