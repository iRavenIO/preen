# cmm: foundation design

Date: 2026-11-11
Status: design agreed section by section, not yet implemented
Covers: part 1 (core engine and command line) and part 2 (app window and Cleanup module)

## 1. Goal

A Mac cleaner with the structure of CleanMyMac, built for a developer's machine. It keeps the familiar
flow (a sidebar of modules, each one scan, results, review, clean) and adds what generic cleaners
handle poorly: developer caches, virtual machines and containers, and local AI models.

On the reference machine (16 GB RAM, data volume 92% full) only about 6 GB is ordinary regenerable
cache. The large items are a 64 GB VM disk, about 26 GB of simulator runtimes, 11 GB of VM bundles
inside another app, and 7.3 GB of Ollama models. The design is shaped by that: the valuable modules
are the ones that show and manage user-owned bulk data safely.

## 2. Decisions

| Topic | Decision |
|---|---|
| Form | Native Mac window app plus a `cmm` command line |
| Audience | Public release: signed with Developer ID, notarized, safe on unknown machines |
| Look | Close to CleanMyMac in layout, colour feel and flow. Name, logo, icons and artwork are our own |
| Stack | Go core and command line, Swift (SwiftUI) app, Swift root helper later |
| Distribution | Direct download, not the Mac App Store (the App Sandbox rules out a full cleaner) |
| Name | `cmm` is a working name. The public name is chosen in part 8 |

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
| 1 | Core engine and `cmm` command line | usable alone |
| 2 | App window and Cleanup module | first app release |
| 3 | Developer, Virtual Machines, AI Models | no root needed, biggest gains |
| 4 | Applications: uninstaller, leftovers, orphans, reset | highest false-positive risk |
| 5 | Root helper: system caches and logs, launch daemons, maintenance | needs admin password |
| 6 | Memory, performance, menu bar app | background process |
| 7 | Files: disk map, large and old files, duplicates | heaviest UI work |
| 8 | Signing, notarization, updates, public name | before going public |

This document designs parts 1 and 2. The feature list for the later parts is in the appendix so the
foundation is built with them in mind.

## 4. Architecture

```
cmm.app (Swift)                       cmm (Go command line)
  sidebar, scan/review/clean screens    scan, clean, rules, ignore, log, doctor
  Full Disk Access setup                released alone, also bundled in the app
        |                                        |
        |  cmm serve: JSON lines on stdin/stdout |  direct calls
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
- The app starts the bundled `cmm` binary as a child process (`cmm serve`).
- The same `cmm` binary is released on its own.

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
- `owners`: bundle ids or absolute executable paths. The item is skipped while any of them runs.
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
   whether it is preselected, size on disk, nominal size, last-used date and a `partial` flag.
2. Plan. The front end sends a selection of item ids. The engine checks each item and returns a plan
   with an id, the accepted items and the rejected items with reasons.
3. Execute. The front end sends "run plan X". There is no request that takes a path to remove.
4. Log. Every action and its result is appended to the operations log.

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
- `cmm serve` allows nothing that the command line's own checks would refuse.

Partial items. An item is `partial` if its rule's folder, or any entry inside the item, could not
be read. Partial items are shown with their known size and are rejected at plan time.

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

Running owners. An item is skipped while one of its owners runs. Owners are matched by bundle id or
absolute executable path, never by process name, against all processes of the current user. For a
generic item named after a bundle id (such as `~/Library/Caches/<bundle id>`), that bundle id is the
owner. The check runs at plan time and again immediately before each item.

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
- A failed move to the Trash ends the item as failed. It never falls back to delete.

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

- The command line is a dry run unless `--apply` is passed. `--apply` alone removes only `safe` items.
- A `review` item is removed only when named by item id, or by an exact path that matches one
  scanned item. A path that is an ancestor of scanned items names nothing.
- A `never-auto` item additionally needs confirmation for that single item: an interactive yes on
  the command line, or `confirmed: true` for that item in the plan request. The engine rejects a
  `never-auto` item without it.
- `review` and `never-auto` items go to the Trash so they can be restored. Only `safe` items are
  deleted directly, with the one exception of the Trash group (section 11).

Test root. The setting that points the engine at a fake home exists only in test builds. Release
builds have no setting, environment variable or request that changes where paths resolve.

## 8. Command line

| Command | What it does |
|---|---|
| `cmm scan [module]` | Scan and print findings; `--json` for scripts |
| `cmm clean [module]` | Dry run by default; `--apply` removes |
| `cmm rules` | List catalogue entries |
| `cmm ignore add/remove/list` | Manage ignore lists |
| `cmm log` | Show the operations log |
| `cmm doctor` | Report Full Disk Access status and versions |
| `cmm serve` | Engine mode for the app |

## 9. App and engine protocol

One JSON object per line on the child process's stdin and stdout.

- Requests: `hello`, `scan`, `cancel`, `plan`, `execute`, `ignore`. Every request has a
  `request_id`, and every event caused by it carries the same id.
- Events: `progress`, `item`, `scan_done`, `plan_ready`, `result`, `run_done`, `error`.
- `hello` carries a protocol version from both sides. On a mismatch the app refuses to continue and
  says so, since the bundled engine should always match.
- `scan` names one or more modules and starts one scan session. The engine may scan the named
  modules at the same time.
- `item` carries the fields listed in section 6. The app shows preselection and grouping from these
  fields and does not compute them.
- `plan` carries item ids, and `confirmed: true` per `never-auto` item.
- `execute` carries a plan id and `dry_run`. A dry run performs every check and reports what would
  happen without removing anything.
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

Trash is `review`, never preselected, and is not touched by a plain `cmm clean --apply`. Otherwise
the next cleanup would permanently delete items this tool moved there to keep them restorable.
Emptying it is the one case where a `review` entry deletes directly, since the Trash cannot be
moved to the Trash.

Reading `~/Downloads` makes macOS show its own consent prompt for that folder when the app lacks
Full Disk Access. The installers group is therefore scanned only after the user starts a scan, never
in the background.

System caches and logs arrive with the root helper in part 5.

## 12. First launch

- A short screen explains Full Disk Access and opens the matching page in System Settings.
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
- Protocol tests drive `cmm serve` with recorded requests.
- The app's screens are tested against a fake engine that replays recorded event streams.

## 15. Repo layout

```
cmm/
  core/    Go: catalogue, scanner, plan, executor, records, cmd/cmm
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

Still to verify:

- A child process started by the app inherits the app's Full Disk Access grant; the standalone
  command line uses the terminal's grant. Checked in part 2.
- The exact paths in every catalogue entry. Each is checked on a real machine before it ships
  (part 1, step 4).
- Creation time through the bulk attribute call was not tested. The scanner does not rely on it.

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
- Public name.
