# Part 1 plan: core engine and `preen` command line

Date: 2026-11-11
Design: [../design/2026-11-11-foundation.md](../design/2026-11-11-foundation.md)
Status: done (2026-11-13). The first real `--apply` run on the reference Mac removed 173 items,
10.9 GB, with one item skipped because its app was running and none failed

## Outcome

A `preen` binary for macOS (Apple Silicon and Intel) that scans the Cleanup locations, prints what it
found, and removes selected items under every safety rule in the design. It runs alone from a
terminal and offers `preen serve` for the app that part 2 builds.

Done means:

- `preen scan` and `preen clean` (dry run) give correct output on a real Mac.
- Every safety rule in design sections 5 to 7 has a test that fails when the rule is removed.
- `preen serve` passes the protocol tests.
- The first `--apply` run on a real home happens only with the owner's explicit go-ahead.

## Ground rules

- Go 1.27, module `gitlab.com/koushamad/preen/core`, in `core/`.
- cgo is on. The engine needs Apple APIs for the Trash and for process lookup, so it builds on a Mac.
- Few dependencies: `golang.org/x/sys/unix`, a YAML parser, a command line library. Nothing else
  without a reason written in the commit.
- No test reads or writes the real home. Tests build a fake home under a temporary folder and use
  the `preentest` build tag, which is the only way to move the engine's root.
- One step, one commit, tests included. A step is finished when its tests pass and `go vet` is clean.

## Step 0: three short experiments

Throwaway code, kept out of the repo. Each answers a question the design left open, and the answers
are written back into design section 16.

| # | Question | How | Decides |
|---|---|---|---|
| E1 | Does moving a file to the Trash through `NSFileManager` give Finder's "Put Back"? | Small cgo program, trash a test file, look in Finder | Trash bridge design, and whether a second permission is needed |
| E2 | Which is faster for the scanner: plain directory reads or the bulk attribute call? | Time both on `~/Library/Caches` | Scanner internals |
| E3 | Do `openat`, `unlinkat`, `fstatat` with no-follow, and file creation time, all work from Go through `x/sys/unix` on macOS? | Small program on a temporary folder | Removal mechanics |

If E1 says no, stop and bring the choice to the owner before step 9: accept no "Put Back", or ask
Finder to do the move with its extra permission prompt.

## Steps

### 1. Scaffold

- `core/go.mod`, `core/cmd/preen/main.go` printing a version, `Makefile` with `build`, `test`, `vet`.
- `make build` produces a universal binary (arm64 and amd64 joined with `lipo`).
- Test: the binary runs and prints its version.

### 2. `paths`: home, protected paths

- Resolve the home folder. Root override only under the `preentest` build tag.
- The two protected lists from design section 7, as data in one file.
- `Check(path)` returns allowed, or the reason: equals, contains or sits inside a subtree-protected
  path; equals or contains a root-protected path.
- Tests: a table of allowed and refused paths, including paths that reach a protected folder through
  `..` or a symbolic link.
- A test that fails if a release build can change the root by flag, environment variable or request.
- The exact lists are the data in `core/paths/protected.go`. Beyond the design's examples they cover
  browser profiles, cloud and credential folders, shell startup and history files, and any photo
  library bundle. In this part a path outside the home folder is always refused.
- Names are compared the way the Mac file system compares them (letter case, Unicode forms, and
  spellings such as the sharp s), and existing paths are also compared by device and inode.

### 3. `catalogue`: rule entries and load-time checks

- Entry type with the fields from design section 5. Entries are YAML files embedded in the binary.
- Loader checks: only `safe` may delete (Trash group excepted), one rule per path with
  most-specific-wins, no entry breaks the protected-path rules, browser entries declare owners.
- Tests: one bad catalogue per check, each refused with a clear message; the built-in catalogue loads.

### 4. Cleanup entries

- Entries for the eight groups in design section 11.
- Each path is checked on a real Mac first (read-only) and the check is noted in the commit.
- Tests: for each entry a fixture tree that must match and one that must not.

### 5. `scanner`

- Walks each rule's folder through a directory handle, never following links.
- Per item: size on disk, nominal size, hard-link handling, device check, `partial` flag, last-used.
- Streams items through a channel; stops at once on cancel.
- Rejects a rule folder that is itself a symbolic link.
- Keeps each scan session in memory: its items by id, and the identity recorded for each (device,
  inode, type, creation time).
- Tests: sparse file size, hard links inside and outside an item, unreadable subfolder gives
  `partial`, link as rule folder is refused, cancel stops the walk.

### 6. `procs`: running owners

- List the current user's processes with their executable paths (libproc through cgo).
- Map an executable inside an app bundle to its bundle id.
- `Running(owners)` answers whether any owner runs.
- Tests: against a helper process started by the test from a fake app bundle.

### 7. `records`: ignore lists and operations log

- Ignore lists per module, stored as JSON under `~/Library/Application Support/preen/`.
- Operations log, one JSON line per action, in the same folder. Appended, never rewritten.
- Tests: add, remove, list; a log line for each result state; a damaged file gives a clear error and
  is never silently replaced.

### 8. `plan`

- Input: a session id, item ids, per-item confirmation.
- Checks each item: known id from this session, not partial, protected-path rules, ignore lists
  (equal, inside, contains), owner not running, confirmation present for `never-auto`.
- Output: plan id, accepted items, rejected items with reason codes.
- Lifecycle: only from a finished scan, expires 15 minutes after the scan ended, runs once.
- Tests: one per rejection reason, expiry with a fake clock, second run refused, foreign id refused.

### 9. `executor`

- Runs one plan at a time. Per item: re-check identity and owners, then delete or move to the Trash.
- Delete walks through directory handles with no-follow calls only.
- Trash goes through the bridge chosen in E1. A failed Trash move is `failed`, never a delete.
- Dry run performs every check and reports, removing nothing.
- Results: `deleted`, `trashed`, `skipped`, `failed`, each with a reason code, each written to the log.
- Tests:
  - a folder swapped for a link between check and removal does not redirect the delete;
  - an item replaced by a different file after the scan is refused;
  - a link inside an item is removed as a link and its target survives;
  - one failing item does not stop the rest;
  - dry run changes nothing on disk;
  - a fake home compared before and after: nothing outside the plan's items changed.

### 10. Command line

- `scan`, `clean`, `rules`, `ignore`, `log`, `doctor`, as in design section 8.
- `clean` is a dry run without `--apply`; `--apply` alone takes only `safe` items; `review` items by
  id or exact path; `never-auto` items ask per item.
- `--json` on `scan` and `clean`.
- `doctor` reports Full Disk Access by a quiet test read, plus versions.
- Tests: command output against recorded files, run on the fake home.

### 11. `serve`

- JSON lines on stdin and stdout, messages and fields as in design section 9.
- On end of input during a run: finish the current item, write the log, exit.
- Tests: recorded request streams with expected event streams, version mismatch, unknown request,
  input closed mid-run.

### 12. Safety review and real-machine dry run

- An independent review of `paths`, `plan` and `executor` against design sections 5 to 7.
- `preen scan` and `preen clean` (dry run) on the reference Mac; compare the totals with `du`.
- Report to the owner. The first `--apply` on a real home waits for an explicit yes.

## Order and size

Steps 2, 3, 6 and 7 do not depend on each other and can be built side by side after step 1.
Steps 5, 8 and 9 are the core and go in that order. Steps 10 and 11 need 9.

```
0 -> 1 -> 2, 3, 6, 7 -> 4 -> 5 -> 8 -> 9 -> 10, 11 -> 12
```

## Not in this part

- The app window and first-launch screen (part 2).
- Owner commands, Developer, Virtual Machines and AI Models entries (part 3).
- Anything needing an admin password (part 5).
- Public release, signing and packaging (part 8). Until then the binary is built locally with `make`.
