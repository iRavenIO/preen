# Preen: foundation design

Date: 2026-11-11
Status: part 1 built. Sections 5 to 9 and 11 were widened on 2026-11-13 (section 17)
Covers: part 1 (core engine and command line) and part 2 (app window and Cleanup module)

## 1. Goal

A Mac cleaner with the structure of CleanMyMac, built for a developer's machine. It keeps the familiar
flow (a sidebar of modules, each one scan, results, review, clean) and adds what generic cleaners
handle poorly: developer caches, virtual machines and containers, and local AI models.

The purpose is to free storage, and later memory. Each module is meant to reach as far as the
matching CleanMyMac module on the same Mac. A rule that makes Preen find or offer clearly less is a
gap to close. Reach is widened by offering more items, never by weakening a check on an item.

On the reference machine (16 GB RAM, data volume 92% full) only about 6 GB is ordinary regenerable
cache. The large items are a 64 GB VM disk, about 26 GB of simulator runtimes, 11 GB of VM bundles
inside another app, and 7.3 GB of Ollama models. The design is shaped by that: the valuable modules
are the ones that show and manage user-owned bulk data safely.

## 2. Decisions

| Topic | Decision |
|---|---|
| Form | Native Mac window app plus a `preen` command line |
| Audience | Public release: signed with Developer ID, notarized, safe on unknown machines |
| Look | Close to CleanMyMac in layout, colour feel and flow. Name, logo, icons and artwork are our own |
| Stack | Go core and command line, Swift (SwiftUI) app, Swift root helper later |
| Distribution | Direct download, not the Mac App Store (the App Sandbox rules out a full cleaner) |
| Name | The project is Preen. The command is `preen` |

Left out of version one: malware scanning, cloud storage cleanup, email cleanup, app updater.

Left out for good:

- Maintenance scripts: `periodic` was removed from macOS.
- Stripping language files and universal binaries: it breaks code signatures for a small gain.
- Silent removal of other vendors' system extensions: macOS does not allow it. Detect and guide instead.
- Similar-image finder, shredder, browser extension.

## 3. Parts and build order

Each part gets its own design, plan and build. Each is usable when it lands.

| # | Part | Notes |
|---|---|---|
| 1 | Core engine and `preen` command line | usable alone |
| 2 | App window and Cleanup module | first app release |
| 3 | Developer, Virtual Machines, AI Models | no root needed, biggest gains |
| 4 | Applications: uninstaller, leftovers, orphans, reset | highest false-positive risk |
| 5 | Root helper: system caches and logs, launch daemons, maintenance | needs admin password |
| 6 | Memory, performance, menu bar app | background process |
| 7 | Files: disk map, large and old files, duplicates | heaviest UI work |
| 8 | Signing, notarization, updates | before going public |

This document designs parts 1 and 2. The feature list for the later parts is in the appendix so the
foundation is built with them in mind.

## 4. Architecture

```
Preen.app (Swift)                     preen (Go command line)
  sidebar, scan/review/clean screens    scan, clean, rules, ignore, log, doctor
  Full Disk Access setup                released alone, also bundled in the app
        |                                        |
        |  preen serve: JSON lines over stdio    |  direct calls
        v                                        v
  +--------------------------- core engine (Go) ---------------------------+
  | catalogue | scanner | plan | executor | records                        |
  +------------------------------------------------------------------------+
        ^                                        ^
  root helper (Swift, part 5)           menu bar app (Swift, part 6)
```

Rules:

- Every rule about what may be removed, and all removal code, lives in the Go core. There is one copy.
- The Swift app displays results and sends requests. It holds no rules and removes nothing itself.
- The app starts the bundled `preen` binary as a child process (`preen serve`).
- The same `preen` binary is released on its own.

Engine units:

| Unit | Does | Depends on |
|---|---|---|
| Catalogue | Loads rule entries from data files built into the binary | nothing |
| Scanner | Walks rule locations, measures items, streams them | catalogue |
| Plan | Turns a selection into a checked, numbered plan | catalogue, records |
| Executor | Runs a plan: Trash or delete | plan |
| Records | Ignore lists and the operations log | nothing |

## 5. Catalogue

Every known location is one entry in a data file. Supporting a new tool means adding an entry.

```yaml
id: browser.chrome-cache
module: cleanup
group: browser-caches
title: Chrome cache
paths: ["~/Library/Caches/Google/Chrome"]
risk: safe
remove: delete
owners: ["com.google.Chrome"]
```

Fields:

- `id`, `module`, `group` (the results tile it appears under), `title`.
- `paths`, with `~` and limited globs.
- `risk`: `safe`, `review` or `never-auto`.
- `remove`: `delete` or `trash`.
- `owners`: bundle ids or absolute executable paths. While any of them runs the item stays listed,
  is marked "quit <app> to clean" and is refused by the plan. Declaring owners never removes an
  item from the list.
- Optional detectors, such as a marker file that must exist next to a folder before it is accepted.

Risk levels:

| Level | Examples | Preselected | Removal |
|---|---|---|---|
| `safe` | caches, logs, build caches | yes | direct delete |
| `review` | app leftovers, old installers, Trash contents | no | moved to Trash (Trash contents are deleted, section 11) |
| `never-auto` | VMs, AI models, device backups | no | per-item confirmation, then Trash |

Load-time checks. The engine refuses to start with a catalogue that breaks any of these, and a test
runs the same checks on the built-in catalogue:

- Only `safe` entries may use `remove: delete`. The one exception is the Trash group (section 11).
- Every path belongs to exactly one rule. The most specific rule wins, and a generic glob excludes
  paths claimed by another rule. An overlap that cannot be resolved this way is an error.
- No entry path may break the protected-path rules of section 7.
- Browser entries must declare `owners`.

Owner commands (removing through a tool's own command, such as `go clean -cache` or `ollama rm`)
are not part of parts 1 and 2. No Cleanup group needs them. They arrive in part 3 and must meet
these conditions there: the binary is found from a list of absolute paths and never through PATH,
it runs with a fixed minimal environment, the engine first asks the tool where its data lives and
runs the command only if that matches the scanned item, and a command that ran and failed is never
followed by a fallback delete.

## 6. Scan, plan, execute

1. Scan. The engine streams found items. Each item has an id, path, rule id, group, risk,
   whether it is preselected, size on disk, nominal size, last-used date, a `partial` flag and a
   `blocked` reason with the name of what blocks it.
2. Suggest. Every finding is listed with its size under its group. Nothing found is hidden. An item
   is preselected only when it is `safe`, fully read and not blocked.
3. Select. The person ticks and unticks items or whole groups. The window does it with checkboxes,
   the command line with selectors (section 8). Both end as a list of item ids.
4. Plan. The front end sends the selected item ids. The engine checks each item and returns a plan
   with an id, the accepted items and the rejected items with reasons.
5. Execute. The front end sends "run plan X". There is no request that takes a path to remove.
6. Report. What was removed, how much space came back, what was refused and why. Every action and
   its result is also appended to the operations log.

Lifecycle:

- A scan session is one `scan` request, which may name several modules. Overview is one session
  that names them all.
- Item ids and plan ids are generated by the engine, opaque, and valid only inside the scan session
  that produced them. A plan draws its items from exactly one session. An unknown id, or one from
  another session, is rejected.
- A plan can be made only from a finished scan, and only within 15 minutes of that scan ending.
- A plan runs once. A second `execute` for the same plan is rejected.
- Runs are serialised: one plan executes at a time, and no scan of the same module runs meanwhile.
- If the front end goes away during a run (stdin closes), the engine finishes the current item,
  writes the log and exits.
- `preen serve` allows nothing that the command line's own checks would refuse.

Partial items. An item is `partial` if its rule's folder, or any entry inside the item, could not
be read. Partial items are shown with their known size and are rejected at plan time.

Blocked items. At the start of a scan the engine takes one list of the user's running processes.
An item whose owner is in it is listed with `blocked: owner-running` and the app's name, so the
front end can show "quit <app> to clean". If the process list could not be read in full and no
owner was seen running, the item is `blocked: owner-unknown`. The mark is only for display: the
plan and the executor ask again and decide (section 7).

Groups. A scan also reports every group of the scanned modules, including those with nothing in
them: item count, total size, preselected size, and a state. The state is `ok`, `empty`, or
`no-access` when the group's folder could not be opened for lack of permission. A group that
cannot be read is shown as such, with the way to grant access. It never just shows nothing.

Sizes. Sizes are allocated size on disk, not logical size, so a sparse VM disk shows what it really
occupies. They are estimates of what removal frees: files that share blocks with a copy elsewhere
are counted in full, and a file with other hard links outside the item is counted as not
reclaimable. A hard-linked file inside one item is counted once. The scanner does not cross onto
other volumes.

Last used. For a file: the system's recorded last-used date when it has one, else the modification
time. For a folder: the newest modification time among its entries, found by a bounded walk. When
neither exists the item shows "unknown".

Free space is reported two ways: raw, and including purgeable space. Purgeable space is never
counted as reclaimed.

## 7. Safety

All checks are in the engine and apply to the app and the command line alike.

Protected paths. Two fixed lists, built into the engine, that no catalogue entry, ignore list or
request can override. The exact paths are fixed in the implementation plan and covered by tests.

- Subtree protected: no item may equal, contain or sit inside these. Keychains, `~/Library/Mail`,
  Messages, Photos libraries, Calendars, Contacts, and the home folders of command line tools
  (for example `~/.ssh`, `~/.gnupg`, `~/.claude`).
- Root protected: no item may equal or contain these, but items inside them are allowed.
  `~`, `~/Library`, `~/Library/Caches`, `~/Library/Logs`, `~/Library/Application Support`,
  `~/Library/Containers`, `~/.config`, `~/.cache`, `~/.local/share`.

Mail downloads (section 11) live in Mail's sandbox container, outside `~/Library/Mail`.

Ignore lists. The plan rejects any item that equals, sits inside or contains an ignored path.

Running owners. An item is not removed while one of its owners runs. It stays in the results, marked
"quit <app> to clean" (section 6), and the plan refuses it with that reason until the app is
closed. Preen never quits an app itself. Owners are matched by bundle id or absolute executable
path, never by process name, against all processes of the current user. For a generic item named
after a bundle id (such as `~/Library/Caches/<bundle id>`), that bundle id is the owner. An item
with no known owner is offered like any other; a missing owner is no reason to hide or refuse it.
The check runs at plan time and again immediately before each item.

Removal mechanics:

- A rule's folder that is itself a symbolic link is rejected: nothing under it is offered or removed.
- Otherwise the rule's folder is resolved once and opened as a directory handle. The resolved path
  must still pass the protected-path rules. All walking and removal happens relative to that
  handle, without following links.
- A symbolic link is never followed, at the top level or below it. If an item is itself a link, or
  contains links, only the links are removed.
- Every entry's device is compared with the rule folder's device. Anything on another device is
  skipped.
- Immediately before removal each item is checked against what the scan saw: device, inode, file
  type and creation time. A mismatch rejects the item.
- A failed move to the Trash ends the item as failed. It never falls back to delete. A failed delete
  in a permanent run (below) ends the item as failed too. It never falls back to the Trash and is
  never tried twice.

Windows that remain. macOS has no call that removes an open file by its handle, so three narrow
races cannot be closed and are accepted:

- A file or link item that is replaced by a rename after its identity check is removed under that
  name.
- A subfolder renamed out of an item while the item is being emptied is still emptied.
- The last step removes whatever empty folder then has the item's name.

The move to the Trash works by path. Right before it the parent folder is opened again with no
link allowed in any component and the item is checked again; after it the moved object is compared
with what the scan saw. A wrong object can still reach the Trash inside that window. It is then
reported as failed with its place in the Trash, and can be put back.

Confirmation:

- The command line is a dry run unless `--apply` is passed. `--apply` alone removes only the
  preselected items, which are all `safe`.
- A `review` item is removed only when the person selected it: a ticked checkbox in the window, or
  on the command line its item id, an exact path that matches one scanned item, its rule id, its
  group, or `--all`. A path that is an ancestor of scanned items names nothing. A selector that
  names no rule or group of the catalogue stops the command before anything runs.
- Selecting never weakens a check. A selected item that is partial, blocked, ignored or protected
  is refused by the plan and shown with the reason.
- A `never-auto` item additionally needs confirmation for that single item: an interactive yes on
  the command line, or `confirmed: true` for that item in the plan request. The engine rejects a
  `never-auto` item without it. No selector, `--all` included, confirms anything.
- `review` and `never-auto` items go to the Trash so they can be restored. Only `safe` items are
  deleted directly, with two exceptions: the Trash group (section 11), and the kinds that a run
  chosen as "delete permanently" deletes (below).

Delete permanently (design [2026-11-15-permanent-delete.md](2026-11-15-permanent-delete.md)). The
Trash is the default. For one run the person may choose "Delete permanently": in the window next to
the Dry run switch, on the command line with `--delete-permanently`. The choice is never stored and
never remembered.

- Only the kinds that one function, `plan.PermanentAllowed`, names are deleted: `review` items
  whose catalogue entry carries `can_delete_permanently` (the Xcode module and documentation
  caches, Maven, pnpm, CocoaPods, Playwright, old installers and disk images in Downloads), and in
  the Applications module an app's bundle, its exact-matched parts and its leftovers. Every other
  selected item of the same run still goes to the Trash, to its tool's command or to the Finder, as
  before. Never deleted this way: `never-auto` items, items that hold documents, shared and
  name-matched app parts, bundles that need the Finder or an administrator, system files, startup
  plists, Xcode archives, Mail downloads and everything in the Files module.
- Every check above holds, in the same order, and permanent delete adds checks. The delete goes
  through the parent's handle, the same call the safe deletes use. A bundle is first walked read-only
  to prove the person can remove every entry; a bundle that fails the walk is not deleted.
- The plan fixes the choice and the way of each item. The `execute` request must state the same
  choice, and for a real run the number of items to be deleted permanently, which the engine
  compares with the plan. A mismatch refuses the run and spends the plan.
- The yes names the apps, the count and the size, and says it cannot be undone and that the Trash
  keeps no copy. On the command line the count is typed at a terminal and no flag stands for it.
- Never as root. Before each real delete of this kind an `asked` line is written to the operations
  log; a line with no outcome after it means the run stopped during that delete.

Test root. The setting that points the engine at a fake home exists only in test builds. Release
builds have no setting, environment variable or request that changes where paths resolve.

## 8. Command line

| Command | What it does |
|---|---|
| `preen scan [module]` | Scan and print every group and finding; `--json` for scripts |
| `preen clean [module]` | Scan, select, plan, run. Dry run by default; `--apply` removes |
| `preen rules` | List catalogue entries |
| `preen ignore add/remove/list` | Manage ignore lists |
| `preen log` | Show the operations log |
| `preen doctor` | Report versions, Full Disk Access, and whether each location that needs it can be read |
| `preen serve` | Engine mode for the app |

Selecting on the command line. `preen clean` starts from the preselected items, the way the window
opens, then adds and removes:

| Flag | Effect |
|---|---|
| (none) | everything safe: the preselected items |
| `--all` | everything listed |
| `--group <id>` | every item of that group |
| `--rule <id>` | every item of that rule |
| `--item <id or exact path>` | that one item |
| `--none` | start from nothing instead of the preselected items |
| `--except-group`, `--except-rule`, `--except-item` | untick; applied after all additions |

All but `--all` and `--none` can be repeated. `preen scan` prints the id of each group and the rule
ids in it, so they can be named. The result of `clean` lists what was removed, what was refused and
why, the space freed, and with `--apply` the free space measured before and after.

## 9. App and engine protocol

One JSON object per line on the child process's stdin and stdout.

- Requests: `hello`, `status`, `scan`, `cancel`, `plan`, `execute`, `ignore`. Every request has a
  `request_id`, and every event caused by it carries the same id.
- Events: `progress`, `item`, `scan_done`, `plan_ready`, `result`, `run_done`, `error`.
- `hello` carries a protocol version from both sides. On a mismatch the app refuses to continue and
  says so, since the bundled engine should always match. The engine's answer also lists the
  modules it offers, each with id, title, one line of explanation and its groups with titles. All
  display names come from the catalogue data, so the app and the command line show the same ones.
- `status` answers with the engine version, Full Disk Access and the state of each location that
  needs it, as `preen doctor` does. The engine runs as the app's child, so its answer is the app's
  own access.
- `scan` names one or more modules and starts one scan session. The engine may scan the named
  modules at the same time.
- `item` carries the fields listed in section 6. The app shows preselection, blocking and grouping
  from these fields and does not compute them.
- `scan_done` carries the notes and the group list of section 6.
- `plan` carries item ids, and `confirmed: true` per `never-auto` item.
- `execute` carries a plan id and `dry_run`. A dry run performs every check and reports what would
  happen without removing anything. `dry_run` is required: an `execute` without it is refused, so a
  missing field never means a real run.
- Delete permanently adds fields and no new version (all additive; an old app sends none of them
  and gets today's events): `hello` lists the capability `delete-permanently`; `item` may carry
  `can_delete_permanently`; `plan` and `execute` carry `removal` (`trash` when absent, or
  `delete-permanently`); `execute` also carries `confirmed_permanent`; `plan_ready` carries the
  removal, totals per action and totals per app; `result` carries the item's `action`; `run_done`
  carries `deleted_permanently` and its bytes, a part of the deleted totals. New error codes:
  `removal-mismatch`, `confirm-mismatch`, `permanent-as-root`. New skip reason: `not-removable`.
  A permanent delete is reported as `deleted` with the action `delete-permanently`.
- An `execute` ends with exactly one event: `error` when nothing was run (unknown, used or expired
  plan, engine busy, a failure before the first item), or `run_done` once any item was reported.
  A run that fails after items were reported ends with `run_done` carrying the totals so far and an
  `error` object (code and message), so the app shows what was already removed next to the error.
  A real run's `run_done` carries `free_before` and `free_after`: the same two measurements the
  engine writes to the run line of the operations log, so the window and the log agree. If the
  engine process itself ends during a run, no event follows; the app treats that as an
  interrupted run.
- `result` is sent per item with one state and a reason code:
  `deleted`, `trashed`, `skipped` or `failed`. Only `deleted` counts as space freed. `trashed` is
  reported as space that is freed when the Trash is emptied.
- `cancel` stops a scan at once. For a run it stops after the current item.
- stderr is for diagnostics only and is captured into the app's log.

## 10. App window

Structure:

- Sidebar: Overview; a Clean group (Cleanup, Developer, Virtual Machines, AI Models); a Manage group
  (Applications, Performance, Files). Entries for parts not yet built are hidden, not dimmed, in
  released builds.
- Every module has the same four screens:
  1. Start: title, one line of explanation, illustration, round Scan button.
  2. Results: one tile per group with size and a Review button, one main action button with the
     selected total, Start Over, and a dry-run switch.
  3. Review: groups on the left, items on the right with checkboxes, size and last-used label,
     plus search, sort and "add to ignore list".
  4. Done: what was deleted, moved to the Trash, skipped and failed, with reasons, the space
     actually freed, and a link to the log.
- Overview runs every module's scan and shows one tile per module.
- Modules made only of `never-auto` items (Virtual Machines, AI Models) state on screen that nothing
  is preselected.

Look: dark window, purple to pink gradient, translucent sidebar, large rounded tiles, one prominent
round or pill action button. All artwork and icons are drawn for this app.

Build. SwiftUI on macOS 14 or later, built with Swift Package Manager from `app/`: a `PreenKit`
library (engine client, models, screen logic, all unit tested) and the `Preen` executable (views).
The Makefile assembles `Preen.app` with the engine at `Contents/Helpers/preen`; the app starts it
only from there, with a fixed minimal environment. Until part 8 the bundle is signed ad hoc.

The app never removes, moves or renames a file. `make vet` scans its sources for such calls and
fails if it finds one.

## 11. Cleanup module, first version

User-level only. No admin password.

| Group | Risk |
|---|---|
| User caches | `safe` |
| User logs | `safe` |
| Crash and diagnostic reports | `safe` |
| Browser caches | `safe` |
| Trash | `review` |
| Old installers and disk images in Downloads | `review` |
| Mail downloads | `review` |
| iOS device backups | `never-auto` |

Every group is listed in the results, also when it is empty or cannot be read. Only the `safe`
groups are preselected. Nothing found is hidden.

User caches. Every entry directly inside `~/Library/Caches` is an item, whether or not anything is
known about its owner. Entries with a known owner are offered too. While the owner runs the item
is shown as "quit <app> to clean" and refused (section 7). Browser caches are the same folders
under their own group with declared owners.

Trash. Each entry of `~/.Trash` is an item with its real size. The group is `review`, never
preselected, and is not touched by a plain `preen clean --apply`. Otherwise the next cleanup would
permanently delete items this tool moved there to keep them restorable. Selecting the group, or
`--all`, empties it. Emptying is the one case where a `review` entry deletes directly, since the
Trash cannot be moved to the Trash. Only items seen by the scan are removed, so something moved
to the Trash during the same run stays there.

Reading the Trash needs Full Disk Access. Without it the group shows `no-access`, and the scan and
`preen doctor` say in plain words that the Trash could not be read and how to grant access:
System Settings, Privacy & Security, Full Disk Access, switch on the app that runs Preen (the
terminal for the command line), then start that app again.

Trash folders on other mounted volumes (`/Volumes/<name>/.Trashes/<uid>`) are not covered in this
version. The engine works only inside the home folder, on the home folder's volume: patterns start
at `~`, the protected-path lists are written for the home, and the scanner does not cross volumes.
Opening that up is a change to the safety packages and gets its own step. Until then a scan that
includes the Trash group adds a note naming each other mounted volume whose Trash was not looked at.

User logs, crash and diagnostic reports, old installers, Mail downloads and iOS backups follow the
same principle: all of it is listed, only the `safe` part is preselected. The installers group
holds disk images and packages in Downloads that are older than 30 days. A newer one is not a
finding of this group.

Reading `~/Downloads` makes macOS show its own consent prompt for that folder when the app lacks
Full Disk Access. The installers group is therefore scanned only after the user starts a scan, never
in the background.

System caches and logs arrive with the root helper in part 5.

## 12. First launch

- A short screen explains Full Disk Access and opens the matching page in System Settings. The app
  learns the state from the engine's `status` answer and asks again when it comes back to the front.
- macOS offers no way for an app to trigger that prompt, and no API to query it. The app detects the
  grant by trying to open a protected location that fails quietly without it (a path inside
  `~/Library`, not Desktop, Documents or Downloads, which raise their own prompts).
- Without the grant the app still runs. Items it could not fully read are partial (section 6), and
  nothing is removed from them.
- Restoring from the Trash needs no second permission (section 16).

## 13. Errors

- One failed item does not stop the rest of a plan.
- Every item ends as deleted, trashed, skipped (with reason) or failed (with reason).
- If the engine process dies, the app shows that the run was interrupted and points at the log.
  A plan is not resumed automatically.
- A scan can be cancelled at any time. A plan cannot be made from a cancelled scan.

## 14. Testing

- Test builds of the engine accept a root folder. Every test builds a fake home in a temporary folder.
  No test touches the real home.
- Each catalogue entry has a fixture test: a tree that should match and one that should not.
- One test asserts that the executor never touches anything outside a rule's folders, including
  through links.
- Protocol tests drive `preen serve` with recorded requests.
- The app's screens are tested against a fake engine that replays recorded event streams.

## 15. Repo layout

```
preen/
  core/    Go: catalogue, scanner, plan, executor, records, cmd/preen
  app/     Swift: the Xcode project for the window
  docs/    design documents
```

## 16. Verified, and still to verify

Answered by the step 0 experiments of part 1 (2026-11-13, macOS 26.5.2, Apple Silicon, Go 1.27.1,
`golang.org/x/sys` v0.50.0):

- Trash. `NSFileManager trashItemAtURL:resultingItemURL:error:`, called from Go through a small cgo
  bridge, moves the item to the Trash and Finder offers "Put Back" for it. Put Back was tried by
  hand and returned the file to its original place. The engine uses this call. Finder is not asked
  to do the move, so no Automation permission is needed and the first-launch screen explains only
  Full Disk Access. The bridge means the binary is built on a Mac and cannot be cross-compiled
  from Linux.
- Scanner. On `~/Library/Caches` (118,838 entries, 12.8 GB allocated) the bulk attribute call
  `getattrlistbulk` took a median of 354 ms against 856 ms for `openat`, directory reads and
  `fstatat` per entry, about 2.4 times faster, and 1.2 s against 4.5 s on the first run. Both gave
  the same entry count, allocated bytes, logical bytes and inodes. The scanner measures with the
  bulk call, reached without cgo. Its limits: it returns no allocated size for a directory itself,
  and its directory link count is not `st_nlink`, so neither is used. The identity of an item
  (device, inode, type, creation time) is always taken with `fstatat`, not from the bulk call.
- Removal calls. All of these work from Go through `x/sys/unix` without cgo, on arm64 (run) and
  amd64 (built only):
  - `openat` with `O_NOFOLLOW|O_DIRECTORY` opens a real folder and refuses a link to a folder. The
    error is `ENOTDIR`, not `ELOOP`, so code must not test for `ELOOP` alone.
  - `fstatat` with `AT_SYMLINK_NOFOLLOW` describes the link, not its target.
  - Creation time is `Stat_t.Btim`. It is unchanged by a later write and by a rename.
  - `unlinkat` removes a file or a link and leaves the link's target alone. With `AT_REMOVEDIR` it
    removes an empty folder and refuses a non-empty one and a link to a folder.
  - A folder opened as a handle, then renamed away and replaced by a link to another folder:
    removal through the handle touches only the original folder. The other folder is untouched.
  - `O_NOFOLLOW_ANY` refuses a path with a link in any component (`ELOOP`). It is used when a rule's
    folder is resolved and opened.

- Trash without access. With no Full Disk Access, opening `~/.Trash` fails with `EPERM`
  ("Operation not permitted"), and so do the Mail downloads and iOS backup folders (seen on the
  reference Mac, 2026-11-13). The scanner reports that as `no-access`, apart from other read errors.

- Privacy prompts from the app's engine (2026-11-14, reference Mac, ad hoc signed build). When the
  engine started by the app opened `~/Downloads`, macOS showed "Preen.app would like to access
  files in your Downloads folder", and the engine's `open` waited until the prompt was answered.
  So macOS attributes the engine's access to the app, not to the terminal that built it. Two
  consequences: without Full Disk Access a scan can wait on a system prompt, so the Scanning screen
  says so when no progress has arrived for a few seconds; and an ad hoc signature changes with
  every build, so grants may be asked again after each rebuild until the app is signed with a
  Developer ID (part 8).

Still to verify:

- That a Full Disk Access grant to Preen.app covers its engine child as the prompt above suggests,
  and that the standalone command line uses the terminal's grant. Checked in part 2, step 7.
- The exact paths in every catalogue entry. Each is checked on a real machine before it ships
  (part 1, step 4).
- Creation time through the bulk attribute call was not tested. The scanner does not rely on it.

## 17. Decisions taken from CleanMyMac's behaviour

Where the design was open, the question was settled by what CleanMyMac does, unless that would
break a rule of section 7. Behaviour and structure only; no name, wording, artwork or code.

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| A cache belongs to an app that is running | Asks to quit the app (browsers, Electron and JetBrains apps), cleans, then reopens it. What it shows when the person declines is not documented | Never quits an app. The item stays listed, marked "quit <app> to clean", and the plan refuses it until the app is closed. Owner's decision, and the safer of the two | https://macpaw.com/support/cleanmymac/knowledgebase/safety-database |
| A cache folder with no known owner | Offers user caches broadly as data that apps rebuild; all selected except Gradle | Every entry of `~/Library/Caches` is offered, `safe` and preselected, owner known or not | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| A cache of a background agent that cannot be quit (such as `com.apple.Spotlight`) | Not documented | Treated like any running owner: listed, marked, refused. About 50 MB on the reference Mac. The running-owner rule wins over reach | none found |
| How the Trash is listed | Individual files (version 5); one entry per bin in the older version | One item per entry of `~/.Trash` | https://macpaw.com/support/cleanmymac/knowledgebase/trash-bins |
| Trash on external and other volumes | Included | Not covered in this version (section 11); the scan says so in a note per volume | https://macpaw.com/support/cleanmymac-x/knowledgebase/trash-bins |
| Is the Trash selected by default | Yes | No. `review`, never preselected, because Preen moves `review` items there to keep them restorable. Selected with `--group trash` or `--all` | https://macpaw.com/support/cleanmymac/knowledgebase/trash-bins |
| The Trash cannot be read without Full Disk Access | Sends the person to System Settings; no message inside the results is documented | The group shows `no-access`; scan and doctor say so and say how to grant it | https://macpaw.com/support/cleanmymac/knowledgebase/full-disk-access |
| How selecting works | A whole group or single items, Select All, Deselect All, and a default selection. Cleaning from the summary takes the default selection | The same: `--group`, `--rule`, `--item`, `--all`, `--none`, the `--except` flags, and the preselected items by default | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk |
| Items that are partial or blocked | Not documented | Listed, not preselected, refused by the plan with the reason | none found |
| Disk images and installers in Downloads | "Unused Disk Images" in the older version, never selected by default, no documented age rule. Version 5 moved Downloads to a separate tool that selects nothing | `review`, never preselected, only those older than 30 days | https://macpaw.com/support/cleanmymac-x/knowledgebase/system-junk |
| iOS device backups | All selected except the most recent | `never-auto`: listed, never preselected, each one confirmed on its own. The confirmation rule wins | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| What the report shows | A log with amounts per kind and a way to review what remains | What was removed, what was refused and why, space freed, and free space before and after | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk |

Part 3 (design [2026-11-14-part3-developer-vms-models.md](2026-11-14-part3-developer-vms-models.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Which Xcode data is offered, and what is selected | Derived data, module caches, device support, device logs, archives, simulators; all selected except module caches and archives (X also leaves out device support and the documentation cache) | The same kinds plus previews and simulator runtimes; the same selection, except device support keeps the newest per platform unselected and the documentation cache is not selected | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| Developer tool caches | Its 2026 command line cleans Homebrew, npm, Yarn, pnpm, pip, Cargo, Go, CocoaPods, VS Code, JetBrains, Maven, Gradle, uv, Bun and others; the app offers them among user caches, Gradle not selected | The same tools. Those under `~/Library/Caches` stay in Cleanup; the others are in Developer. Gradle is not selected | https://macpaw.com/news/cleanmymac-cli |
| Project build folders | Found by project, those older than 7 days preselected | The same 7-day rule, with a marker file required, and only in folders the person names | https://macpaw.com/how-to/mac-disk-space-developer-cleanup-guide |
| Delete files or run the tool's command | Not documented | The tool's command where a delete would break its index or is not the user's to do (Ollama, simulators, Go module cache); never a delete after a failed command | none found |
| Virtual machines | No view of their own; a VM disk shows as a large file, nothing selected | A module of its own, every VM `never-auto`, moved to the Trash as one bundle | https://macpaw.com/support/cleanmymac/knowledgebase/large-and-old |
| Local AI models | Ollama and LM Studio models in "AI clutter", reached through review; defaults not documented | Ollama, LM Studio, Hugging Face and other model apps; every model `never-auto`; Ollama through `ollama rm` | https://macpaw.com/support/cleanmymac/knowledgebase/ai-clutter |
| Caches and logs of AI apps | "AI junk files" | Already offered by Cleanup's user caches and logs; the tools' own settings folders are never offered | https://macpaw.com/support/cleanmymac/knowledgebase/ai-clutter |

Reach compared with CleanMyMac's own list for this module (system-junk-cleanup-list, same site).
Covered now: user cache files, user log files, iOS device backups, Trash. Arrive with the root
helper in part 5: system cache files, system log files, document versions, deleted users. Arrive
with part 3: Xcode junk. Left out for good by section 2: language files, universal binaries. Open
gap: broken preferences and broken login items. Both are a few kilobytes, finding them means
reading file contents, which the scanner does not do, and login items belong to part 6.

Part 4 (design [2026-11-14-part4-applications.md](2026-11-14-part4-applications.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| How apps are listed | Groups All, Unused, Suspicious, Stores, Vendors, Plugins; sort by size, name, last opened | Filters All, Unused, App Store, Leftovers; same sorts. No Suspicious group, no vendors or plugins yet | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| What is selected when an app is ticked | Not documented | Bundle, id matches and container matches. Name matches, parts that hold documents or another module's items are ticked one by one | https://macpaw.com/how-to/uninstall-apps-on-mac |
| Uninstall or reset | Both in the older version; reset not documented in version 5 | Both. Reset is the same selection without the bundle | https://macpaw.com/support/cleanmymac-x/knowledgebase/uninstaller |
| Leftovers of deleted apps | A list of their own; matching and defaults not documented | Group `leftovers`, by id shape only, never preselected, none while the index is incomplete, never a launch agent | https://macpaw.com/support/cleanmymac/knowledgebase/my-tools ; https://cleanmymac.com/blog/remove-app-leftovers-mac |
| System and Apple apps | Cannot be uninstalled; hidden by default; can be reset | Never offered for uninstall. Their parts are not offered either: they hold system data | https://macpaw.com/support/cleanmymac/knowledgebase/ignore-lists ; https://macpaw.com/support/cleanmymac-x/knowledgebase/uninstaller |
| App is running | Not documented for uninstall | Every item of the app refused until it is quit | https://macpaw.com/support/cleanmymac/knowledgebase/safety-database (cache cleaning only) |
| Trash or delete | Not documented | The Trash by default. In a run chosen as "delete permanently", the kinds of the permanent-delete design are deleted; the rest still goes to the Trash (part 4 sections 6 and 9) | none found |
| Administrator password | Asked once for a helper | Never asked in this part. Such apps are listed with `needs-admin` | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| Unused | Six months | Six months; an unknown date is not unused | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Password managers, VPNs | Not documented | `never-auto`, each confirmed alone | none found |
| Matching | A private database of rules | Exact id, container metadata, and exact unique name as a weaker claim | https://macpaw.com/support/cleanmymac/knowledgebase/safety-database ; https://github.com/alienator88/Pearcleaner |
| Select everything | Select All exists | Not for installed apps. One app at a time by name, id or tick | none found |

Part 6, Memory (design [2026-11-14-part6-memory.md](2026-11-14-part6-memory.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Figures | Available memory, a split, pressure, swap | Used, app, wired, compressed, cached, free, pressure, swap | https://macpaw.com/support/cleanmymac-x/knowledgebase/ram-monitoring ; https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-menu |
| Top consumers | A list refreshed every second, paused on hover, heavy ones marked above 20%, Quit per row | The same, every two seconds, helpers grouped under their app | https://macpaw.com/support/cleanmymac/knowledgebase/ram-intensive-apps |
| Quit | Per row; graceful or forced not documented | Graceful first; Force Quit separate and confirmed | https://macpaw.com/support/cleanmymac/knowledgebase/ram-intensive-apps ; https://developer.apple.com/forums/thread/768174 |
| Free up | A button in the older version; a maintenance task on Intel only in version 5; what it does is not documented | Empties the file cache through the helper, with measured before and after and a note that it is temporary | https://macpaw.com/support/cleanmymac-x/knowledgebase/ram-monitoring ; https://macpaw.com/support/cleanmymac/knowledgebase/maintenance-tasks |
| Automatic freeing | Not documented | None. Nothing is quit or purged without a click | none found |

Delete permanently (design [2026-11-15-permanent-delete.md](2026-11-15-permanent-delete.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Large and old files | Removal is permanent and bypasses the Trash | Trash, also in a permanent run. Preen safety rule wins | https://macpaw.com/support/cleanmymac/knowledgebase/large-and-old |
| Duplicates | Permanent; Photos items go to Recently Deleted | Trash in this version; later with a fresh hash of the kept copy | https://macpaw.com/support/cleanmymac/knowledgebase/duplicate-files |
| Downloads | Permanent | Installers older than 30 days can be deleted permanently; the Files module's Downloads review stays Trash | https://macpaw.com/support/cleanmymac/knowledgebase/downloads |
| Default and option | The older guide: removal skips the Trash by default, with an option to use the Trash | The other way round: Trash by default, permanent as a choice for one run, never remembered. Owner's ruling | https://dl.macpaw.com/manuals/CleanMyMacUserGuide.pdf |
| Uninstaller | Removes the app and its related files; Trash or delete not documented | Owner's decision: in a permanent run the app's exact-matched parts, its leftovers and a bundle the person can remove alone are deleted; name matches, shared parts, parts holding documents and bundles that need the Finder go to the Trash | https://macpaw.com/how-to/uninstall-apps-on-mac |

Quit to uninstall and permissions (design [2026-11-15-uninstall-and-permissions.md](2026-11-15-uninstall-and-permissions.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| A running app during removal | Guides say it may ask to quit apps during cleaning and warn about unsaved files; the uninstaller's page does not document it | Quit and uninstall in one confirmation; polite first; Force Quit as a second yes | https://setapp.com/how-to/completely-uninstall-annoying-macos-apps ; https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Helpers that start again | Its own helpers restart when force quit (user reports) | Launch agents of the app are stopped through launchd, not quit, so they do not come back | https://forums.macrumors.com/threads/cannot-kill-cleanmymac-x.2340857 |
| Where permissions are shown | Protection, then Application Permissions: groups by permission, each with its count of apps; urgent ones (camera, microphone, recent) as tiles | A Permissions filter in Applications, sections by permission with counts; also per app in its row | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Removing a permission | Select one or all, Revoke; how is not documented | One app at a time, reset with `tccutil`, read back; what cannot be reset opens System Settings. No "all" | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Permissions on uninstall | Not documented | Removed with the app by default, as the owner asked; listed in the confirmation | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| App Store edition | Cannot manage app permissions | Not applicable | https://macpaw.com/support/cleanmymac-x/knowledgebase/privacy |

Part 8, permissions of every app, Startup extended, uninstall every app (design [2026-11-17-part8-permissions-startup-uninstall-all.md](2026-11-17-part8-permissions-startup-uninstall-all.md)):

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Permissions view | Protection, Application Permissions: groups by permission with counts; select one or all, Revoke | Groups by permission, plus "Leftover permissions" for apps and tools that are gone and a list of command line tools; one app per reset. A reset of leftovers waits for a hand test | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Permissions of gone apps | Not documented | Listed as leftovers with the System Settings button; reset only if `tccutil` accepts the id of a gone app (hand test H-A2) | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Background items | One list, Select All, Remove; "Some apps need their background items to work properly" | Rows per kind with a switch; the system's items through the helper; one row per action; the same warning | https://macpaw.com/support/cleanmymac/knowledgebase/manage-background-items |
| System apps | Cannot be removed because of macOS; on the ignore list, hidden | Listed with "macOS keeps this app", never offered | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Files outside Applications | Removed with the app | Removed with the app when tied by its id; vendor folders later by installer receipt | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Apps that need an administrator | Its helper removes them after one administrator approval | The helper moves them to the person's Trash, with their daemons stopped first and their files under `/Library`; Restore within its bounds | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| System extensions | Not documented | Refused with steps; Apple's supported way is the Finder | https://developer.apple.com/forums/thread/132992 |

The icon (owner's decision, 2026-12-02). Every iRaven product uses the raven of iraven.io; Preen uses it
mirrored, beak to the left. It replaces the brush sweep in the Dock icon (`app/Tools/make-icon.swift`), the
mark in the window and the menu bar item (`app/Sources/PreenUI/PreenMark.swift`). The source drawing is
`app/Tools/brand/raven.svg`; `app/Tools/brand/raven-path.py` turns it into the outline both files use. The
line is painted with Aviary's colour field: a cyan disc under a blurred violet blob, the same shapes, turn
and blur as `raven.svg`, mirrored with the bird. It is drawn by stroking its centre line with round ends; a
filled outline of the line leaves gaps.

The look (owner's decision, 2026-12-03). Preen takes Aviary's look, as every iRaven product does.
- The raven has no tile in the window, the menu bar and the installer. Only the app icon keeps a tile,
  Aviary's dark one (`1C2130` to `090C12`).
- The window has a light and a dark mode in Aviary's colours (`app/Sources/PreenUI/Theme.swift`). It follows
  the system; Settings offers Automatic, Light and Dark.
- The installer shows the raven in the corner of its pages; the disk image window has Aviary's dark ground.
  `make-icon.swift --raven` draws the raven alone for both.

## Appendix: feature list for later parts

Part 3, Developer:

- Package manager caches through each tool's own command: Homebrew, npm, pnpm, Yarn, Bun, pip, uv,
  Go, Cargo, Gradle, Maven, CocoaPods and others.
- Project build folders (`node_modules`, `target`, `.venv`) accepted only with a marker file;
  recently used ones are not selected. The user chooses which folders to scan.
- Xcode: DerivedData, Archives, DeviceSupport (keep the newest, preselect the rest).
- iOS simulators and runtimes.
- Playwright browsers, JetBrains and VS Code caches.

Part 3, Virtual Machines:

- Docker, OrbStack, Colima, Lima, Podman, UTM, Parallels, VMware Fusion, VirtualBox, Tart, Apple
  containers, Android emulators.
- VM disks found inside other apps.
- Size on disk against nominal size, last used. Reveal, prune through the owner tool, delete with
  confirmation.

Part 3, AI Models:

- Ollama, LM Studio, Hugging Face cache, MLX, llama.cpp, GPT4All, Jan, Draw Things, DiffusionBee,
  ComfyUI, speech models.
- Per model: size, tool, last used. Flags a model stored twice by different tools.
- Removal through the owner tool where one exists.

Part 4, Applications:

- Uninstaller with leftovers grouped by kind: preferences, caches, support files, containers, logs,
  launch items, helpers, installer receipts.
- Three matching levels (strict, enhanced, deep) and a table of known name collisions.
- Leftovers of apps already deleted. App reset. Unused apps. Grouping by vendor and store.
- Protected apps (password managers, VPNs, input methods) need explicit opt-in.
- System extensions: detect and guide.

Part 5, Root helper:

- System caches and logs, leftover launch daemons.
- Flush DNS, reindex Spotlight, rebuild Launch Services, list and thin Time Machine snapshots.
- Optional memory purge, labelled as temporary.
- Accepts only a fixed list of typed actions, checks the caller's signature, re-checks every request.

Part 6, Memory, performance, menu bar:

- Memory monitor: pressure, swap, compressed, top processes with Quit.
- Login items, launch agents, background items: view, disable, remove.
- Menu bar tiles: memory, CPU, disk, battery, network, Trash. Alerts for low disk and high pressure.

Part 7, Files:

- Disk map with a size-sorted list.
- Large and old files, duplicates, Downloads review.

Part 8, Release:

- Developer ID signing, hardened runtime, notarization, in-app updates, download page, Homebrew cask.
