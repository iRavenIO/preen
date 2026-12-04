# Design: delete permanently, as a choice for one run

Date: 2026-11-15
Status: built, see the Status section at the end. Widened the same day for the Applications module (owner's decision)
Builds on: [foundation](2026-11-11-foundation.md) sections 5 to 9, 11 and 17,
[part 4](2026-11-14-part4-applications.md) sections 3, 6 and 9, [part 5](2026-11-14-part5-root.md)
sections 3 and 4, [startup](2026-11-15-part6-startup.md) section 5.4,
[files](2026-11-15-part7-files.md) sections 4 and 10
Plan: [../plans/2026-11-15-permanent-delete.md](../plans/2026-11-15-permanent-delete.md)

## 1. Goal

The owner wants to delete things directly, without the Trash, as CleanMyMac does, and that
includes uninstalling an app and removing its data. This is decided. This document says how to do
it without weakening any check.

In one sentence: the Trash stays the default; for one run the person may choose "Delete
permanently"; the engine then deletes, through the same handles and checks as today, only the
kinds of item this document allows, and every other selected item still goes to the Trash in that
run.

Out of scope: secure erase or overwriting, deleting from other volumes, anything run as root.

## 2. What exists today

Some items are already deleted outright. Exactly these:

| What | Catalogue entries | How |
|---|---|---|
| Every `safe` entry with `remove: delete` | `cleanup.user-caches`, `cleanup.user-logs`, the two crash report entries, the eight browser cache entries, and 18 developer entries (Xcode derived data, device support, device logs, previews, simulator caches, npm, Cargo, Gradle, Bun, uv, VS Code, and the seven project build folder rules) | `ActionDelete`, executor `remove`, `fsx.Dir.RemoveItem` |
| The Trash group | `cleanup.trash` (`review`, `remove: delete`) | the same; emptying the Trash is a delete by nature (foundation 11) |

Everything else that Preen removes is moved, or removed by another program:

| What | Today |
|---|---|
| `review` items with `remove: trash` (installers, Mail downloads, Xcode archives, module and documentation caches, Maven, pnpm, CocoaPods, Playwright) | `ActionTrash`, `NSFileManager trashItemAtURL` |
| `never-auto` items (virtual machines, AI models, iOS backups) | `ActionTrash` after a yes per item |
| Owner command items (simulators, Go modules, Ollama) | `ActionCommand`: the tool's own command; Preen deletes nothing itself |
| Applications parts and leftovers | `ActionTrash` only (`AppPolicy`) |
| App bundles | `ActionTrash`, or `ActionRecycle` through `NSWorkspace recycleURLs` for a bundle the person cannot move alone. Never deleted, never moved by root |
| System files under `/Library` | not removed by the plan at all; `sudo preen root remove-system-file` renames them into the person's Trash |
| Startup plists | `preen startup remove`: moved to the Trash by the existing mover |
| Files module (coming) | Trash only by its design; a catalogue load check refuses any `files` entry that is not `trash` |

The checks that hold for every removal (foundation 7): protected paths; the parent opened as a
handle by a path with no link in any component; links never followed; device compared; identity
(device, inode, type, creation time) checked right before acting; partial items refused at plan
time; plans made within 15 minutes of a finished scan, run once, expired after 15 minutes; dry
run by default; a failed move to the Trash never becomes a delete.

Records. The plan executor writes no "asked" line today: it writes one outcome line per item
before the next item starts, stops the run if a write fails, and writes a run line at the end of a
real run. Asked and outcome pairs exist for memory, root and startup actions. Section 9 adds asked
lines for every delete: first for today's direct deletes (its own step, before the rest), then for
permanent deletes.

## 3. Rules

1. The Trash is the default. "Delete permanently" is chosen for one run: in the window next to
   the Dry run switch, on the command line with `--delete-permanently`. It is never stored on disk
   and never remembered across launches.
2. A failed move to the Trash never becomes a delete. A failed delete never becomes a move to the
   Trash or a second try. Each item gets one way, fixed in the plan; the executor never switches.
3. Every check of foundation 7, part 4 section 6 and part 5 holds unchanged, in the same order.
   Permanent delete adds checks and removes none.
4. Only the kinds of section 4 are deleted permanently. Any other selected item is still accepted
   as before and goes to the Trash (or its tool, or its own way) in the same run. The confirmation
   says so. Choosing permanent delete never makes the plan accept an item it would refuse today.
5. The yes for a real permanent run names the apps, the number of items and their size, and says
   it cannot be undone and that the Trash keeps no copy. The engine checks that the yes was for
   this plan (section 5.4). On the command line the count is typed at a terminal; no flag stands
   for it.
6. Never as root. The engine refuses a permanent plan when it runs as root. No bundle is ever
   removed by root, by delete or by move.
7. A dry run of a permanent plan does every check and says "would delete permanently".

## 4. Which kinds may be deleted permanently

The rule is one function in `plan`, `PermanentAllowed`, used for the scan's display flag, by the
planner and again by the executor. An item may be deleted permanently only when all of these hold:
its remove method is `trash`; its risk is `review`; `KindGuard` passes; and it is one of the
allowed kinds below.

| Kind | Today | With "Delete permanently" | Why |
|---|---|---|---|
| `safe` with `remove: delete` (caches, logs, crash reports, browser caches, build caches, project build folders) | deleted | deleted, unchanged (`ActionDelete`) | Already a delete |
| Owner command items | the tool's command | the tool's command, unchanged | Preen never deletes a tool's data itself |
| Trash group | deleted | deleted, unchanged | Already a delete |
| `review` regenerable downloads: Xcode module cache, Xcode documentation cache, Maven, pnpm, CocoaPods, Playwright browsers | Trash | **deleted permanently** | Each tool fetches or rebuilds them |
| `review` old installers and disk images in Downloads (older than 30 days) | Trash | **deleted permanently** | Downloaded installers, not the person's own work. CleanMyMac deletes Downloads permanently |
| `review` Xcode archives | Trash | Trash | An archive holds the shipped build and its debug symbols; it cannot be made again identically |
| `review` Mail downloads | Trash | Trash | An attachment opened from Mail can be edited in place, so the folder may hold the only copy |
| `never-auto` (virtual machines, AI models, iOS backups) | Trash after a yes each | Trash after a yes each | The person's work or data that cannot be fetched again, and large |
| Applications part of an installed app, `review`, matched by `id` or `container`, not shared, no `holds`: `support`, `container`, `preferences`, `caches`, `logs`, `saved-state`, `web-data`, `scripts` | Trash | **deleted permanently** | Owner's decision: uninstall and reset delete directly, as CleanMyMac's uninstaller does. The exact match keeps another app's data out |
| Applications leftover, `review` | Trash | **deleted permanently** | Owner's decision. Every leftover rule of part 4 holds, and Launch Services is asked again right before the delete |
| App bundle that the person owns and can remove alone (the bundle verdict is a plain Trash move, not the Finder) and that passes the removability walk (section 6.2) | Trash | **deleted permanently** | Owner's decision. Removed through the handle of its app folder, as the person |
| App bundle that needs the Finder's recycle call or an administrator | Trash through the Finder, or refused | unchanged | The person cannot remove it alone. No bundle is ever removed by root |
| Applications part matched by `name` (the weaker claim) | Trash | Trash | A name can belong to another app |
| Applications part claimed by several apps (`shared`) | Trash, and only with every claiming bundle | Trash | Another app may need it |
| Applications item with `holds` (`documents`, `large`, or another module's item) | Trash; `documents` is `review`, the others `never-auto` | Trash | It holds the person's documents or bulk data. `holds: documents` is `review` today, not `never-auto`; it is kept Trash only all the same |
| Protected kinds of app (password managers, VPNs, security tools) | `never-auto`, Trash | Trash | `never-auto` |
| System files (`remove-system-file`) | the person's Trash, by root | unchanged | Root and an irreversible delete outside the home is the worst pairing. Rule 6 |
| Startup plists | Trash | Trash, unchanged | Startup actions are not plan runs; the choice is not shown there. Put Back and Enable is the undo |
| Files module, every item | Trash | Trash | The person's documents (below) |
| Protection finding (phase 2) with the choice "Delete permanently" | Quarantine | **deleted permanently** | Kousha's answer 6 (2026-12-03). Only the person's own findings; root findings wait for the helper. The choice is per run, never a fallback for a failed quarantine |

The Files module stays Trash only in this version. A large or old file may be the only copy of
something kept for years; a Downloads entry may be a folder the person worked in; a file in iCloud
Desktop and Documents leaves every device. Duplicates are the strongest case for a delete, since
the content stays in the kept copy; that waits for a later version with a fresh hash of the kept
copy right before each delete (agreed). The Files catalogue load check is extended: no `files`
entry may carry the new catalogue flag.

How the table is encoded:

- Catalogue: a new entry field `can_delete_permanently: true`. Load checks refuse it unless the
  entry is `risk: review` and `remove: trash`, and not in the `files` or `applications` module.
  It is set on exactly seven entries: `developer.xcode.module-cache`,
  `developer.xcode.documentation-cache`, `developer.packages.maven`, `developer.packages.pnpm`,
  `developer.packages.cocoapods`, `developer.editors.playwright`, `cleanup.installers`.
- Applications: code, not catalogue. `PermanentAllowed` allows an application item only when it is
  not a system file and not `never-auto`, `holds` is empty, and it is one of:
  - a part that is not shared, whose `match` is `id` or `container`, of any part kind but `bundle`
    and `system`;
  - a leftover;
  - a bundle, where `PermanentAllowed` says only "may be"; the plan decides with the bundle verdict
    and the removability walk (section 5.1).
- A test lists every built-in entry and every application case with its expected answer, so a new
  entry is Trash only until someone sets the flag on purpose.

## 5. Plan and executor

### 5.1 The plan carries the choice

- `plan.Request` gains `Removal`: `trash` (the zero value) or `delete-permanently`. Anything else
  is refused for the whole request.
- `plan.Plan` gains `Removal`, copied from the request and kept by `clonePlan`. It cannot change
  after the plan is made.
- A new action, `ActionDeletePermanently` (`"delete-permanently"`). `ActionDelete` keeps its
  meaning (the catalogue's own delete) and its checks word for word.
- In `check`, after every existing check has passed and the action is `ActionTrash`: when the
  plan's removal is `delete-permanently` and `PermanentAllowed(it)`, the action becomes
  `ActionDeletePermanently`. For a bundle two more conditions: the bundle verdict chose the plain
  Trash (not the Finder), and the removability walk of section 6.2 passes. Otherwise the action
  stays as it was. An item that gets `ActionRecycle` keeps it. The `confirmed` yes of a
  `never-auto` item is untouched, since such an item still goes to the Trash.
- `Make` refuses a `delete-permanently` request when the engine runs as root (`IsRoot`), before
  any item is looked at.
- The plan gains totals per action (items and size on disk) and, for application items, per app
  (name, items and size deleted permanently, items and size to the Trash), so the confirmation
  shows the engine's numbers. The app does not add them up.

### 5.2 Identity, expiry, one run

Unchanged: the plan id is random, the plan is made within 15 minutes of the scan, runs once and
expires 15 minutes after it was made. A dry run takes the plan too, so a real run after a dry run
needs a new plan, as today.

### 5.3 A change of the choice after planning

- The window reads the choice once, when it asks for the plan, as it does for Dry run. The choice
  is locked while a plan waits for its confirmation or runs. Going Back from the confirmation drops
  the plan; a new choice makes a new plan.
- The `execute` request states the removal again. It must equal the plan's. A missing field means
  `trash`. A difference is refused with `removal-mismatch`, nothing runs, and the plan is spent
  (it was taken). So a stale screen can never run a permanent plan it did not show, and a missing
  field can never mean a permanent run.

### 5.4 The engine checks the yes

A real run of a plan with any `ActionDeletePermanently` item needs `confirmed_permanent` in the
`execute` request, equal to the number of such items in the plan. Missing or different: refused
with `confirm-mismatch`, nothing runs, the plan is spent. A dry run needs no count. The count is on
`execute`, not on `plan`, because the count shown must be the accepted count, which is known only
after the plan.

### 5.5 Executor

For `ActionDeletePermanently` the executor runs the same path as `ActionTrash` up to the act: the
kind guard, the root refusal, the app policy, the parent opened through a link-free resolved path
(for a bundle: `paths.CheckBundle` and its own parent, as today), the path checks (for a preference
file: its own check and parent), the ignore lists, the owners asked fresh, the identity and device
check, for an application item the fresh "runs from inside" check and, for a leftover, Launch
Services asked again, and for a bundle the last `CheckBundle` and `bundleRecheck`. Then:

- Policy again, in case the plan was altered: the plan's removal must be `delete-permanently`,
  `PermanentAllowed(it)` must hold, the risk must be `review`, the remove method `trash`, and the
  engine must not run as root. For a bundle, `bundleRecheck` must choose the plain Trash. Otherwise
  `failed` with `policy` (a bundle that now needs the Finder is skipped as `needs-admin`, as today).
- For a bundle: the removability walk again (section 6.2). If it fails, `skipped` with
  `not-removable` and nothing is deleted.
- A dry run ends here: `deleted`, `dry_run`, the size on disk, detail "would delete permanently".
- The asked line is written (section 9). If it cannot be written the item is skipped as
  `log-failed` and the run stops, as for any log failure.
- The delete is `fsx.Dir.RemoveItem` through the parent handle already held, the same call the
  safe deletes use, with `paths.ProtectedName` as the refuse function.

`AppPolicy` allows `ActionDeletePermanently` for an application item only when `PermanentAllowed`
holds. The executor's check of application items (remove method `trash`, `AppPolicy`) is otherwise
unchanged.

Order and outcome of an uninstall (part 4 section 3) in a permanent run:

- Replaced by ruling 1 at the end of this document: in a permanent run the bundle goes first, and
  the parts of an app follow only when its bundle went. Parts of an app whose bundle stayed end as
  skipped with the reason `app-incomplete`. In a Trash run the order of part 4 is unchanged.
- New: before the first item of an app whose bundle is deleted permanently in this plan, the
  executor runs the bundle's checks without acting (path, parent, owners, running inside,
  `bundleRecheck`, removability walk). If the bundle would not go, every item of that app is
  skipped as `app-incomplete` and nothing of it is deleted. This keeps a run from deleting an
  app's data for good while the app obviously stays. The bundle is checked again in full when its
  turn comes.
- If the bundle still fails after its parts went, the report says per app: "not uninstalled; its
  data was deleted permanently".

The Trash way is not touched: in a permanent run a Trash item that fails ends `failed` with
`trash-failed`, as today.

## 6. The delete itself

### 6.1 The walk

All of it is the existing `fsx.RemoveItem`; the delete code in `fsx` is not changed.

- Handle based. The item is removed relative to its parent's handle. A folder is opened with
  `O_NOFOLLOW|O_DIRECTORY` and its handle is compared with the identity checked a moment before,
  so a swap between the check and the open is caught and nothing is removed.
- No-follow. Every entry is looked at with `fstatat(AT_SYMLINK_NOFOLLOW)`. A link is removed as a
  link; its target is never touched. A bundle's framework links (`Versions/Current`) are removed as
  links. A subfolder is opened by handle and must have the inode and device the listing saw.
- Devices. An entry on another device is left and not entered.
- Protected names. An entry the refuse function names is left.
- Once begun, an item is finished: a cancel stops the run after the current item. Stopping inside
  a folder would only leave it half deleted.

A folder that changes during the delete:

| Change | What happens |
|---|---|
| A file is added after its folder was listed | The folder is not empty at the end; its removal fails; the item ends `failed`, `incomplete` |
| A file is removed by someone else | Counted as gone, not an error |
| A subfolder is swapped for a link | The link is removed, not followed |
| A subfolder is swapped for another folder between listing and opening | Inode mismatch: left, "changed during the walk"; `incomplete` |
| A subfolder is renamed out of the item while being emptied | It is still emptied (an accepted window of foundation 7) |
| The item is replaced after its identity check | A file is unlinked under that name; a folder is caught by the handle check (accepted windows of foundation 7) |

There is no second pass: a second pass would chase whatever keeps writing.

### 6.2 The removability walk (bundles)

A half-deleted app is worse than a half-deleted cache: it no longer starts and is not cleanly
gone. So before a bundle is deleted, a read-only walk by handles, with the same no-follow and
device rules, checks that the person can remove every entry:

- every folder is owned by the person and has its owner's write and search bits;
- no entry carries an immutable or append-only flag (`UF_IMMUTABLE`, `UF_APPEND`,
  `SF_IMMUTABLE`, `SF_APPEND`) or the system's restricted flag (`SF_RESTRICTED`);
- in a folder with the sticky bit, every entry is owned by the person;
- no entry is on another device and none is refused by the refuse function;
- at most 1,000,000 entries and the existing depth limit.

Any failure: at plan time the bundle keeps the plain Trash action; at run time it is skipped as
`not-removable`. Access control lists that deny delete are not read; such an entry ends the delete
as `incomplete` (a known gap). The walk is a new read-only function in `fsx`, next to
`RemoveItem`, which is not changed.

### 6.3 Partial failure

An `incomplete` result is not undone and cannot be: what was deleted stays deleted. The result is
`failed`, reason `incomplete`, `bytes` the space already freed, and a detail that says, in words:
part of it was deleted and cannot be put back; N entries are left at the path; the first cause. For
a bundle the detail adds: "the app is damaged; remove the rest in Finder". The run line and the
window show it with the failed items. The measured free space before and after is the true total.

## 7. Protocol (all additive, version stays 1)

- `hello`: capability `delete-permanently`. Without it the app hides the choice, so a new app
  with an old engine never offers it.
- `item`: `can_delete_permanently` (bool, left out when false), from `PermanentAllowed` (for a
  bundle: not `via_finder`, not blocked), for display only. The plan decides again.
- `plan` request: `removal`, `"trash"` or `"delete-permanently"`; absent means `"trash"`.
- `plan_ready`: `removal`; `totals`, one entry per action with `items` and `bytes`; `apps`, one
  entry per app with name, `delete_items`, `delete_bytes`, `trash_items`, `trash_bytes`. An
  accepted item's `action` may be `"delete-permanently"`.
- `execute` request: `removal` (absent means `"trash"`), `confirmed_permanent` (number).
- New error codes: `removal-mismatch`, `confirm-mismatch`, `permanent-as-root`.
- New result reason: `not-removable`.
- `result`: `action` (the plan's action for the item). A permanent delete has state `deleted`,
  action `delete-permanently`.
- `run_done.summary`: `deleted_permanently` and `deleted_permanently_bytes`, a part of `deleted`
  and `freed_bytes`.

An old app sends no `removal`, so it gets Trash plans and Trash runs, as today.

## 8. Command line

- `preen clean ... --delete-permanently` without `--apply`: a dry run of a permanent plan. Every
  check is made; lines read `would delete permanently`, `would trash`, `would delete`.
- `--apply --delete-permanently`:
  1. Refused before the scan when stdin is not a terminal: "deleting permanently asks you to type
     the number of items at a terminal; no flag stands for it; nothing was run" (exit 2).
  2. Scan, select, the per-item questions of `never-auto` items and Finder bundles as today (they
     go to the Trash).
  3. Plan. Print, per app, its name with what is deleted permanently and what goes to the Trash;
     then the other items to be deleted permanently (each path and size), what goes to the Trash
     anyway and why, what is deleted as a cache, and the rejections.
  4. Ask: "These N items, SIZE, will be deleted permanently. This cannot be undone and the Trash
     will not keep a copy. Type N to delete them, anything else to stop: ". Anything but the exact
     number: "Nothing was deleted." and exit 3, as a declined `startup remove`.
  5. Execute with `removal` and the count.
- No flag stands for the yes: not `--yes`, not `--confirm-count` of the Files module.
- With `--json`, questions go to stderr and the result to stdout, as today.
- `preen clean` alone and `--apply` alone are unchanged.
- The help of `clean` says which kinds are deleted permanently and that the rest goes to the Trash.
- Under `sudo` the flag is refused (rule 6).

## 9. Records

- New item state `asked`, and item field `action` (left out when empty).
- Today's direct deletes (`ActionDelete`, the Trash group included) get an asked line before each
  `RemoveItem` of a real run. This is its own step, before the rest of this design.
- Permanent deletes get the same: after every check passed and right before `RemoveItem`, an
  `asked` line with time, plan, item, path, action and size on disk. Then the outcome line, as
  today. A dry run writes no asked line.
- An asked line with no outcome after it means the engine stopped during that delete: the item
  may be partly deleted. `preen log` shows such a line as "started, no outcome: may be partly
  deleted".
- The run line gains `removal`.
- The log reader accepts the new state and fields; an old line still reads.

## 10. Window

- Next to the Dry run switch, on every screen that has it: a two-way choice, "Move to Trash" and
  "Delete permanently". It shows only when the engine has the capability.
- Under it, one line: "Caches and logs are always deleted; they are rebuilt."
- It starts at "Move to Trash" at launch, after every real run, at a new scan and when the module
  changes. It survives a dry run, so a dry run can be followed by the real run. It lives only in
  the module model's memory; nothing writes it to defaults.
- While "Delete permanently" is chosen, ticked rows that will still go to the Trash show "goes to
  the Trash".
- The main button reads "Delete permanently" with the size, in a warning colour.
- A real permanent run always shows a confirmation after the plan, also in modules that run
  without one today:
  - Title: "Delete N items permanently?" with the size.
  - "This cannot be undone. The Trash will not keep a copy."
  - For the Applications module, or any plan with application items: each app by name with its
    count and size deleted permanently, and what of it goes to the Trash or stays.
  - Then, if any: "M items, SIZE, go to the Trash, because these kinds are never deleted directly."
  - The list of items.
  - The delete button is not the default button, arms after the existing delay (`armAfter`), and
    sends the engine's count. Back drops the plan.
- The `never-auto` card keeps its words and adds, when Delete permanently is chosen: "It goes to
  the Trash even though you chose Delete permanently."
- The applications confirmation's line "Everything goes to the Trash, never deleted" is shown only
  for a Trash run.
- Done: "Deleted permanently" with count and space, apart from "Deleted" (caches) and "Moved to
  the Trash". A partly deleted item is listed with the failed items and its detail; an app whose
  data went and whose bundle stayed is named.
- Startup has no choice.

## 11. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Large and old files | Removal is permanent and bypasses the Trash | Trash, also in a permanent run. Preen safety rule wins | https://macpaw.com/support/cleanmymac/knowledgebase/large-and-old |
| Duplicates | Permanent; Photos items go to Recently Deleted | Trash in this version; later with a fresh hash of the kept copy | https://macpaw.com/support/cleanmymac/knowledgebase/duplicate-files |
| Downloads | Permanent | Installers older than 30 days can be deleted permanently; the Files module's Downloads review stays Trash | https://macpaw.com/support/cleanmymac/knowledgebase/downloads |
| Default and option | The older guide: removal skips the Trash by default, with an option to use the Trash | The other way round: Trash by default, permanent as a choice for one run, never remembered. Owner's ruling | https://dl.macpaw.com/manuals/CleanMyMacUserGuide.pdf |
| Uninstaller | Removes the app and its related files; Trash or delete not documented | Owner's decision: in a permanent run the app's exact-matched parts, its leftovers and a bundle the person can remove alone are deleted; name matches, shared parts, parts holding documents and bundles that need the Finder go to the Trash | https://macpaw.com/how-to/uninstall-apps-on-mac |

These rows move into foundation section 17 when the change is built.

## 12. Tests that must exist

All on the fake home and fake system root, as every test. No test deletes outside a temporary
folder.

- Records and asked lines for today's deletes: an asked line before each real `ActionDelete`, none
  in a dry run, a failing asked write deletes nothing and stops the run; old logs still read.
- Catalogue: the flag is refused on `safe`, `never-auto`, `remove: delete`, `remove: command`, and
  in `files` and `applications`; the seven entries carry it and no other does.
- `PermanentAllowed`: a table with every built-in entry and every application case: each part
  kind, each match, shared, each `holds`, leftover, protected app, bundle, system, preference.
- Plan: a `trash` plan is identical to today's for the same selection (golden). A permanent plan
  accepts exactly the same items, with only allowed `ActionTrash` items turned into
  `ActionDeletePermanently`. A Finder bundle keeps `ActionRecycle`; a bundle that fails the
  removability walk keeps `ActionTrash`. Unknown removal value refused. Refused as root. Totals and
  per-app totals add up.
- Removability walk: an immutable file, an append-only file, a folder owned by another user (seam),
  a folder without the owner's write bit, a sticky folder with another user's file (seam), another
  device, the entry cap; a link is not followed.
- Executor: a permanent item is deleted through the handle; a link inside is removed and its
  target kept; a subfolder swapped for a link and for another folder; a file added during the walk
  ends `incomplete` with bytes and detail; another device left; identity changed skips; plan
  altered (permanent action on a disallowed item, on a `trash` plan, on `never-auto`, on a Finder
  bundle, on a system file, on a shared part) fails as `policy`; a Trash failure in a permanent run
  stays `failed` and nothing is deleted; a delete failure is not followed by a Trash move; dry run
  deletes nothing and says "would delete permanently"; the asked line comes before the delete; a
  leftover whose app is installed now is skipped; an uninstall deletes the bundle after deleted
  parts; a bundle that would not go stops every item of its app before any delete; a bundle that
  becomes non-removable between plan and run is skipped `not-removable` with nothing deleted; a
  bundle is never deleted when the engine runs as root (seam).
- Engine: `removal-mismatch` and `confirm-mismatch` refuse and spend the plan; a missing removal
  on a permanent plan is a mismatch; a dry run needs no count.
- Protocol goldens: the new fields, and an old request without them gives today's events.
- Command line: refused without a terminal; a wrong typed number runs nothing and exits 3; `--yes`
  and `--confirm-count` do not confirm; apps named in the output; dry run wording; `--json` clean.
- App: the choice resets at launch, after a real run, at a new scan and on a module change, and
  survives a dry run; no defaults key is written; the choice is locked during the confirmation and
  the run; Back drops the plan; plan and execute carry the same removal; the count sent is the
  engine's; the sheet names each app; the button arms after the delay; the choice is hidden without
  the capability.

Hand tests, "built, not run", need the owner: a real permanent delete of the Playwright cache
(`preen clean developer --rule developer.editors.playwright --delete-permanently --apply`), and a
real permanent uninstall of a small app the owner names and owns, each followed by `preen log`.

## 13. Risks

- Data that cannot be rebuilt. Containers, support folders, preferences and leftovers hold an
  app's own data, and sometimes the person's. Deleting them is the owner's decision. Mitigated by
  exact matches only, Trash for anything that holds documents or is shared, the per-app sheet and
  the typed count.
- What these folders really hold on a real Mac has not been surveyed. A container or support
  folder with the person's work outside `Data/Documents` is not marked `holds: documents` and can
  be deleted. Known risk, accepted by the owner.
- A half-deleted folder or bundle. A delete is not one step as a Trash move is. Mitigated by the
  removability walk for bundles, the bundle check before an app's parts, the plan's 15 minute life
  and an honest report. Safe deletes have the same risk today.
- An app's data deleted while the app stays, when its bundle fails at the last moment. Reported by
  name.
- Choosing permanent by habit. Mitigated by the reset after every real run, the warning colour,
  the delay before the button arms, the count in the yes and the engine's count check.
- An app bug that runs a permanent plan without its sheet. The engine refuses without the count.
- Space that does not come back at once. Local snapshots can hold the blocks of deleted files. The
  free space measured before and after is shown as it is.
- Time. A large folder takes longer to delete than to move, and cannot be stopped midway.
- Version skew. An old app sends no removal and gets the Trash; a new app hides the choice from an
  old engine.

## 14. Settled points

Ruled on 2026-11-15:

1. Asked lines are added for today's direct deletes too, as their own step before the rest.
2. The line "Caches and logs are always deleted; they are rebuilt." goes under the choice.
3. Applications: widened by the owner's decision (section 4).
4. Duplicates: later, with a fresh hash of the kept copy.
5. Mail downloads stay Trash only.
6. The choice survives a dry run and resets after a real run.
7. A declined typed count exits 3.

Settled by the lead on 2026-11-15: a `launch-agent` part is Trash only, also when it is an exact
match or a leftover. The project rules keep every startup plist Trash only, and the code
(`permanentApp` in `core/plan/permanent.go`) does the same.

## 15. Change to `.claude/rules/project.md`

Applied on 2026-11-15:

```diff
 - Wider reach never means a weaker check: protected paths, no-follow removal, identity re-check, partial
   removal refused, plans expire and run once, dry run by default. A failed move to Trash never becomes a delete.
+- The Trash is the default. Delete permanently is the person's choice for one run (the choice next to Dry run,
+  `--delete-permanently` with `--apply`): never remembered, never a fallback, never as root. Its yes names the
+  apps, gives count and size, and says it cannot be undone and the Trash keeps no copy; on the command line the
+  count is typed at a terminal and no flag stands for it. Only the kinds the permanent-delete design allows are
+  deleted; every other item of that run still goes to the Trash. Trash only: `never-auto` items, items that hold
+  documents, shared and name-matched app parts, bundles that need the Finder or an administrator, system files,
+  startup plists, the Files module, Xcode archives, Mail downloads.
@@
-- any real removal on the real home (`preen clean --apply`, emptying the real Trash, the Trash bridge hand test);
+- any real removal on the real home (`preen clean --apply`, `--apply --delete-permanently`, emptying the real
+  Trash, the Trash bridge hand test);
```

## Rulings after the review of P0 and P2

Settled by the lead on 2026-11-15, binding for P3 and P4:

1. In a permanent uninstall the bundle is deleted first, before any of the app's parts. If the bundle
   is not fully deleted, none of the app's parts is deleted in that run, and the result says the app
   was not uninstalled. This replaces "parts first" for this mode only. The reason: macOS can refuse
   to change another developer's signed bundle (App Management, macOS 13 and later) in a way no file
   mode or flag shows, so only the attempt itself proves the bundle can go.
2. The removability walk also checks the folder that holds the item, refuses any entry that carries
   an access control list, and refuses the flag that forbids unlinking. Any error of the walk that is
   not nil means "not removable": the plan keeps the Trash for that item and the run skips it.
3. The "asked" line is written after every check and right before the removal. Its synced write is
   the one slow thing between the slow questions (owners, runs from inside, Launch Services) and the
   removal. The removal re-checks identity, device and protected names itself. This window is
   accepted and recorded here.
4. A real permanent uninstall of an app of another developer is a hand test that needs the owner's
   yes. Until it has run, the mode is "built, not run on the reference Mac".

## Status

Updated 2026-11-15.

- Steps P0 to P8 of the plan are built and committed: asked lines, the catalogue flag, the
  removability walk, the plan, the executor, the engine and protocol, the command line, the app
  model and the window.
- Step P9, the documents, is done with this change: foundation sections 7, 9 and 17, part 4
  sections 6 and 9, the Files design's section 10, and the README.
- Open hand tests, each "built, not run". They delete real data, so each needs the owner's yes:
  1. A real permanent delete of the Playwright cache, then read the log:
     `preen clean developer --rule developer.editors.playwright --delete-permanently --apply`
     then `preen log`. Built, not run.
  2. A real permanent uninstall of a small app the owner names and owns, then read the log:
     `preen clean applications --app <a small app the owner names and owns> --delete-permanently --apply`
     then `preen log`. Built, not run. This includes the ruling 4 case, an app of another developer.
- A `launch-agent` part is Trash only, also when it is an exact match or a leftover (section 4 and
  `permanentApp` in `core/plan/permanent.go` agree).
