# Plan: root helper

Date: 2026-11-15
Design: [../design/2026-11-15-root-helper.md](../design/2026-11-15-root-helper.md)
Status: not started

## Outcome

Preen.app in `/Applications` installs a root helper once, with macOS's approval. After that Free up,
the startup daemon switches and the removal of an app's leftovers under `/Library` run from the
window without `sudo`, each through the root engine's typed actions and checks. Scans show system
caches, system logs, root processes and daemon states read by the helper.

Done means:

- Every rule of design sections 6, 7, 9, 10, 11 and 13 has a test.
- `make app` with an ad hoc identity passes `make app-check`; with the Developer ID identity it also
  passes the requirement checks of design 13.3.
- Hand tests T1 to T13 are written down with their steps. Those run by the owner are recorded with
  their result; the rest are "built, not run".

## Ground rules

- All of part 1's rules. No test runs as root, runs `launchctl`, `purge` or `codesign` against the
  installed app, registers a service, or touches the real `/Library` or the real home.
- One step, one commit on `main`, tests included, pushed. Steps on the same package run one after
  another.
- Review: an Opus review before the commit for every step marked "Review: yes". Findings are fixed
  first.
- OWNER marks a step or test that needs Kousha at the keyboard. Installing, approving, re-registering
  or removing the helper on the reference Mac needs his yes each time. Builders write such tests down
  and go on.
- The Developer ID identity name and team id are never written in the repo, a document, a commit or
  a log line. Builds read them from the environment.

## Steps

### R1. Keep AppKit out of the root engine

- Move the Finder recycle bridge out of `core/trash` into `core/trash/recycle` (imported by the
  executor and plan only). Move the quit call's AppKit code out of the package that holds `purge`
  (`core/memory/quit` or a build-tagged file that `core/root` does not pull in).
- A test that `go list -deps ./root` contains neither package and no cgo file that links AppKit.
- Files: `core/trash`, `core/memory`, `core/executor`, `core/plan` (imports only), their tests.
- Proof: `make vet`; `make test`; `go test -race ./trash/... ./memory/... ./root/...`;
  `otool -L build/preen` unchanged for the command line.
- Review: yes (trash and the executor).

### R2. The root engine in helper mode

- `Caller` with a person source: `sudo` (reads `SUDO_UID`, as today) or `helper` (a user id handed in
  by the daemon code; `SUDO_UID` never read). The `admin` group check in helper mode, behind a seam.
- Root's log from root's home in the user database, not `HOME`.
- New action `forget-helper-floor`: only under `sudo`, removes nothing but the floor file's value
  (writes 0), asked and outcome lines.
- Files: `core/root` (`root.go`, `seams_*.go`, new `caller.go`), `core/cmd/preen/root.go` (the new
  subcommand), tests.
- Proof: `make vet`; `make test` both tags; `go test -race ./root/...`; existing `sudo` tests
  unchanged.
- Review: yes.

### R3. The three read actions

- `list-folder` with the fixed keys, `processes`, `daemon-states` (design 9.1), with every bound,
  through handles, no link, one device. `daemon-states` uses the existing read-only `launchctl print`
  form and `validLabel`.
- Files: `core/root/read.go` and tests; the scanner's bounded measure reused, not copied.
- Proof: as R2, plus tests on the fake system root for links, other devices, unreadable entries,
  each bound, the other-person aggregate.
- Review: yes.

### R4. The helper handler (pure Go)

- Package `core/helper`: strict decode (design 10), ops `hello`, `act`, `read`, `exit`, one call at
  a time, error codes, the floor file (design 7.4) on the fake system root, the access probe behind a
  seam, idle tracking with a clock seam. Calls `core/root` only.
- Files: `core/helper/*.go` and tests; a fuzz test for the decoder.
- Proof: `make vet`; `make test` both tags; `go test -race ./helper/...`;
  `go test -fuzz=FuzzDecode -fuzztime=60s ./helper/` (run, not committed output).
- Review: yes.

### R5. The XPC listener and `preen-helper`

- `core/cmd/preen-helper/main.go`: refuses to run unless started by launchd as root (parent pid 1,
  effective user 0), sets umask 077, cleans the environment, reads its own team from its signature,
  builds the requirement (design 13.1), listens on `dev.koushamad.preen.helper`, exits 10 seconds
  after the last connection.
- `core/helper/xpc_darwin.c` and `xpc_darwin.go`: the listener, per-peer requirement, euid of the
  connection, one exported Go function per message. A test-tag file replaces it with an in-process
  pipe.
- The requirement builder as a pure function with goldens.
- Files: `core/cmd/preen-helper`, `core/helper/xpc_*`, tests.
- Proof: `make vet`; `make test`; `go list -deps ./cmd/preen-helper` has no `serve`, `scanner`
  (except the measure it uses), `trash/recycle`; `otool -L` of a local build has no AppKit.
- Review: yes.

### R6. Bundle, Makefile, signing, bundle check

- Makefile: build number (8-digit commit count), helper build for both architectures with the
  embedded Info.plist, plist template `app/Bundle/dev.koushamad.preen.helper.plist`, copy into
  `Contents/MacOS` and `Contents/Library/LaunchDaemons`, `CFBundleVersion` of the app, `SIGN_ID`
  (default ad hoc), inner-first signing with identifiers, runtime and timestamp (design 12.3).
- `check-bundle.sh`: design 12.4. A new `app/Tools/check-requirements.sh` for design 13.3, run only
  when the build is not ad hoc.
- Files: `Makefile`, `app/Bundle/*`, `app/Tools/check-bundle.sh`, `app/Tools/check-requirements.sh`.
- Proof: `make app && make app-check` (ad hoc). With the identity in the environment:
  `make app SIGN_ID="$PREEN_SIGN_ID" && make app-check && app/Tools/check-requirements.sh build/Preen.app`.
  OWNER only if the keychain asks for a password to sign.
- Review: yes (what root will run).

### R7. Engine relay

- `serve`: `helper_state`, `root_call`, `root_reply`, `root_read`, `root_read_reply`, capability
  `root-helper` (design 10.1). Plan accepts `needs-admin` items only with `ready` and a yes; executor
  writes the person's asked line, sends `root_call`, waits, checks what it sees, writes the outcome.
  `free` with `via: "helper"`. `startup_change` on daemon rows. Scans send `root_read` for the new
  groups and for sizes of leftovers.
- Catalogue: groups "System caches" and "System logs" in Cleanup, items `needs-admin`, never
  preselected, refused by the plan with the design 9.2 detail.
- Files: `core/serve`, `core/engine`, `core/plan`, `core/executor`, `core/catalogue/entries`,
  `core/records`, goldens.
- Proof: `make vet`; `make test` both tags; `go test -race ./serve/... ./engine/... ./executor/...`;
  goldens for each message, each error, a lost app.
- Review: yes.

### R8. The app side

- `PreenKit/HelperService.swift` (register, unregister with completion, status),
  `PreenKit/HelperClient.swift` (XPC, requirement from own team, timeouts), `PreenKit/HelperState.swift`
  (design 7.1, place rule, version match, re-register order), the relay of `root_call` and
  `root_read` in `AppModel`, the confirmations of design 11.2, Settings section "Administrator
  helper", the two Full Disk Access lines and the Copy of the helper's path.
- The one Full Disk Access link moves from `FirstLaunchView.swift` into a shared view used by both
  places; `check-sources.sh` follows it.
- `check-sources.sh` and `check-sources-test.sh`: design 12.5.
- Files: `app/Sources/PreenKit/*`, `app/Sources/PreenUI/*` (Settings, Memory, Startup, Results),
  `app/Tools/check-sources*.sh`, `app/Tests/*`.
- Proof: `swift build`; `swift test`; `make vet`; `app/Tools/check-sources-test.sh`; screen
  pictures with `make screens`.
- Review: yes.

### R9. Hand tests

All OWNER, in this order, each with its own yes. Run T6 before T3 to T5 (design open point 1).

| Test | Exact steps |
|---|---|
| T1 Install | Build per R6 with the identity in a clean `git archive` export; `ditto` to `/Applications` while Preen is not running; open; Settings, Install Helper; allow in Login Items. Then `sudo launchctl print system/dev.koushamad.preen.helper` |
| T6 Swapped helper | After T1, with the helper registered: take a copy of the signed build in a temp folder, replace its `Contents/MacOS/preen-helper` with an ad hoc signed program whose only act is to create `/tmp/preen-swap-ran`, and `ditto` that copy over `/Applications/Preen.app` while Preen is not running. Open Preen. Pass: the state is `no-answer` or launchd refuses (`sudo launchctl print system/dev.koushamad.preen.helper` shows the error), and `/tmp/preen-swap-ran` does not exist. Then put the real build back and delete the copy |
| T7 Rogue client | Build `app/Tools/rogue-client` (ad hoc, sends `hello` to the Mach service), run it as the owner. Pass: no reply; no line in root's log |
| T2 Access | Settings' two lines against System Settings, Privacy & Security, Full Disk Access |
| T3 Free | Memory, Free up. Pass: before and after shown; `preen log` has asked and outcome; the administrator's log has the root lines |
| T4 Dry runs | Dry run of a startup daemon row and of a leftover. Pass: steps listed, nothing changed |
| T5 Real move | The owner plants a leftover with `sudo`: `/Library/LaunchAgents/dev.koushamad.preentest.leftover.plist`, owned by root, `Label` equal to the name, `Program` naming a path that does not exist, not loaded. Scan Applications, select it, confirm. Pass: the plist is in the owner's Trash, owned by him; four log lines. Then he empties it by hand |
| T8 Update, T9 Downgrade, T10 Moved, T11 Remove, T12 Not an admin, T13 Idle | As in design section 16 |

- Results go into the design's section 16 and the foundation's section 16.
- Review: no (the owner runs them).

### R10. Documents

- Foundation section 2 ("Swift root helper later") and section 4's diagram: the helper is Go.
  Section 17: the rows of design 17. Part 5 section 6: steps 2 and 3 replaced by this design.
- Part 6 memory section 4 and startup 5.5: "until the helper exists" becomes the helper path.
- Files: `docs/design/*.md` only.
- Proof: read through; no em dashes (`grep -n '—' docs/design/*.md` is empty).
- Review: no.

## Order and what can run while waiting

R1 to R5 need nothing from the owner and run one after another (they share `core/root`). R6 can run
beside R4 and R5 (other files). R7 after R5. R8 after R7. R9 waits for the owner; R10 last. While R9
waits, the menu bar plan's steps M1 to M4 go on.
