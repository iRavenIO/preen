# Phase 1: Trust (Touch ID, the background-items reset, the helper backlog)

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 1. Where this paper differs from
an earlier design, this paper wins.

## 1. Touch ID before every root action

**Rule.** The window asks the person to prove they are the Mac's owner before it sends any request that
the root helper acts on. Touch ID is offered; the Mac's password is the fallback (LocalAuthentication,
policy "device owner authentication"). One check covers one request.

**Which requests.** Every request that changes the Mac through the helper:

| Request | When it needs the check |
|---|---|
| `execute`, not a dry run | The plan has a root part (items the helper moves) |
| `startup_change`, not a dry run | The row is acted on by the helper |
| `restore`, `finish` | Always (they are root moves) |
| `free` | When the helper does it |
| `startup_reset` (section 2) | Always |

A dry run, a scan, a read and a plan need no check. A request with no root part needs no check: the
person's own files go to their own Trash as before.

**Order.** Confirmation first, then the check, then the request. The check's reason line names the
action in plain words, for example "remove 3 items as administrator" or "reset the background items
list". The check comes after the confirmation so the person knows what they approve.

**Refused or cancelled.** Nothing is sent. The screen goes back to the state before the button, with a
quiet line: "Not approved. Nothing changed." No warning look (the calm rule).

**No Touch ID and no password set.** The check uses whatever the Mac offers. If LocalAuthentication says
no method exists, the request is not sent and the line says "This Mac has no login password, so Preen
cannot confirm it is you." 

**Tests.** The check sits behind a small protocol so tests use a fake: approved, refused, cancelled,
unavailable. Every request in the table has a test that it waits for the check and is not sent on a
refusal; every request outside it has a test that it is sent with no check.

**What it does not change.** The helper's own checks (caller signature, administrator group, plans,
records) stay. The window check is an extra gate for the person at the keyboard, not a replacement.

## 2. Reset the background-items list (owner's decision, 2026-12-03)

This replaces the "never `sfltool resetbtm`" lines in the part 8 design (section 3.3 and 5.5) and in the
0.2.1 fixes (section 7) for this one verb. `clear`, `resetlist`, `archive` stay forbidden, and nothing else
writes the store.

**When it is offered.** On the Startup screen, when at least one item is broken (its program is gone) and
macOS offers no supported way to remove it one by one. It shows as a quiet line under the broken items:
"macOS keeps these in its background items list. Preen can reset that list." with a button "Reset list".
It is never in the Overview's plan and never ticked by default.

**Confirmation.** It states every fact plainly:
- "This resets the background items list for every app on this Mac, not only the broken ones."
- "Apps that start at login or run in the background will ask again, or show again in Login Items, the
  next time they open."
- "Restart the Mac after the reset to finish it."
- The buttons: "Reset list" and "Cancel". Cancel is the default.

Then the Touch ID check (section 1), then the request.

**Engine request.** `startup_reset` with `dry_run`. A dry run answers what would run and changes nothing.
The engine relays it to the helper; the engine never runs it itself.

**Helper op.** `btm_reset`, no arguments from the client. The helper runs `/usr/bin/sfltool resetbtm`:
absolute path, the binary vetted as for `dumpbtm` (regular file, owned by root, not writable by group or
others, on the sealed system volume, `restricted` flag), argument list exactly `["resetbtm"]`, empty
environment, no shell, 30 seconds, output capped at 64 KiB. It is the only new program; the helper never
takes a command or a path from a client. It writes an `asked` record before and an outcome record after in
root's log, like every root action, and the person's log gets the outcome line.

**Result.** Success: "The background items list was reset. Restart the Mac to finish." When sfltool
never started (the binary failed its check, or it could not be started), nothing changed: a quiet line
with the reason. Once sfltool has started, any other ending (a non-zero status, a timeout, a signal, a lost
connection to the helper) is "unknown", because the tool gives no sign of how far it got: "The reset may be
partly done. Restart the Mac and look at Login Items." in the warning look, with the exit status and the
first line of its error output. The reset runs to its end even if the window closes or the request is
cancelled; only its 30 second limit stops it.

**Not undoable.** The confirmation does not offer Restore; the result says nothing can be put back.

**Hand test H-P1-2** (built, not run): on the real Mac, Startup, a broken item, Reset list, Touch ID,
restart, open Login Items Settings. Needs Kousha's yes (a root action).

## 3. The helper backlog (from `docs/plans/todo.md`)

### 3.1 Prune sessions and plans (review of R4, finding 10)

The helper's session registry, the planner's plans and the per-person maps are pruned: a session or plan
older than its expiry (plans expire as they do now) and not in use is dropped on each new request and
every 10 minutes while the helper runs. A dropped plan answers `expired`, as an expired plan does now.

### 3.2 A cap per user (review of R5, finding on the shared table)

The table of 256 sessions and plans is capped per user id: at most 32 entries per user id. A request over
the cap prunes that user's oldest expired entries first; if none, it answers `busy` with "Too many open
scans. Close one and try again." Other users are not affected.

### 3.3 Restore marker (review of R4, finding 8)

Before the rename back, Restore writes a marker file in root's restore folder named for the record id. It
clears the marker after the `moved` line is written. If a marker exists when Restore starts for that id,
Restore refuses with `may-have-been-put-back` and the line "This may have been put back already. Look at
its place." If the `asked` line cannot be written, Restore stops before anything with `log-failed`. Each
has a test.

### 3.4 Reuse the `post` record (review of R4, finding 9)

When `finish` finds the `post` record already written, it checks it against the `pre` record (same id,
same identity, same size) and reuses it, instead of refusing with EEXIST. A `post` record that does not
match is refused as now. Each case has a test.

## 4. Tests and checks

- Go: `make test` with and without the `preen_test` tag, and with `-race`. New tests for every rule above.
- Swift: `make vet`, `swift build`; the Runner harness for the new screens (light and dark).
- Not run here: the real Touch ID prompt, the real `sfltool resetbtm`. Both are hand tests (H-P1-1: one
  root removal with Touch ID; H-P1-2 above).
