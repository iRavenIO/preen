# Preen: things left for later

Owner's instruction of 2026-11-17: finish the root helper fast. A problem that is not big goes
here and does not hold a step back. Blockers are still fixed before a commit; smaller review
points are listed here with where they came from.

## Root helper

- The helper binary will link more than the root engine needs (`trash`, `memory`, `owner`,
  `startup`, `launchd`, `perms` come in through `engine`, `executor` and `plan`). Split the
  person's parts out, or add a reachability test. (Review of R4, finding 6.)
- Leftover attempt folders in the staging folder after a crash: clean them at the helper's start.
- The person's ignore lists are not read for system paths.
- Nested admin groups: the admin check calls `mbr_check_membership` (built in R4, which follows nested groups); the hand test R4-3 in the design has not run.
- Prune sessions, plans and the per-person maps (`owners`, the session registry, the planner's plans) in a long-running helper. (Review of R4, finding 10.)
- Restore: write a marker file in root's restore folder before the rename and clear it after the `moved` line, so that a `moved` line that cannot be written (or a crash right after the rename) refuses a second Restore of the same id as "may have been put back: look at the place"; also stop Restore before anything if the `asked` line cannot be written, with a test. (Review of R4, finding 8.)
- Finish: when the `post` record already exists, reuse it after checking it against the `pre` record instead of refusing with EEXIST, so the move stays restorable. (Review of R4, finding 9.)
- R5, not built yet: memory of root and system processes.
- R5 follow-up: the scan lists `/Library/Logs/DiagnosticReports` as an item of `/Library/Logs`, and the executor refuses it (a place is never an item). Make the root scan skip a place that is inside another place.
- The helper's `read` op answers `unsupported`: the root engine has no system reads yet (part 8 step A5, only if
  hand test H-A1 needs it). (R6.)
- The root engine's per-person mover cache never refreshes if a user id is reused or the home changes; a helper that
  lives only seconds is unaffected, so this is low. (Review of R4, point 10.)
- The helper links `overview`, `disk`, `perms` and `owner` as well (through `engine`); the link check lists only what
  must never be linked.
- The helper's table of sessions and plans (256 entries) is shared by all users: cap it per user id. (Review of R5 to
  R7, point 9.)
- `finish` of a stopped hand-over has no request in `preen serve`, and the window has no button for it. (R9.)
- Restore in the window was built against a scripted engine; run it against the real helper (hand test T5).
- `helper_state` `none` does not end open relay calls; they wait for their timers. (Review of R9, notes.)
- A `free` done by the helper leaves no line in the person's log; root's log has it. (Review of R9, notes.)
- `min_age_days` on a folder reads the folder's own modification time, so a service that writes into an existing
  file inside a log folder does not make the folder look fresh. Block a place that a process holds open, with the
  name of the process. (Review of R5 to R7, point 7.)
- "Watching and protecting" (Endpoint Security): starts only after Apple grants the entitlement.

## Files

- Downloads view, duplicates, folder sizes (plan steps 9 to 15), then the real-machine check and
  `ready: true` (step 16).
- Grouping, Quick Look and Reveal in Finder in the list (the source check allows the Finder call
  only for the log today).
- Large Files start screen: the home folder as the default folder (design 3.1); the footer shows no "frees" figure until the engine's per-clone total is cheap to mirror.
- Large Files: Cmd-F does not focus the new search field.
- Purgeable files overstate what they free; compressed files are untested.

## Window and menu bar

- The engine's `vitals` request (CPU, disk total, Trash size) for the menu bar panel; start at
  login; alerts.
- An App Store filter in Permissions (design 9.1).
- Things only a look at the real window can prove: menu commands and shortcuts, Tab order and
  focus rings, focus moving into dialogs, Escape on the quit alert, real double clicks, all
  motion, VoiceOver.

- Part 8, from the review of wave 1 (2026-11-18):
  - The device rule of the privacy reader, of the root checker (`other-device`) and of the scanner compares
    `st_dev`, which is the same for the sealed system volume and the Data volume on macOS 27. It catches a mounted
    other volume only. Compare the `statfs` volume id instead, as the `macos` verdict does.
  - `preen rules` lists the person's entries only. Show the root and the tied entries too, with a scope and a tie
    column (the plan's proof for step C2 asked for it).
  - The locator of the person's privacy database uses the effective user id (`PROC_UID_ONLY`, `pbi_uid`) where the
    design says the real one; it keeps every open vnode, not only regular files; it does not read the process's path
    and parent again after the open-file list.
  - `not-found` now says "your privacy choices" for the system database too; the new reason sentences end in a
    full stop and the older ones do not.
  - `codesig`: check the return of `CFStringGetCString`; write the 512 MiB program bound into design 5.3; rename
    the field `DeveloperI`.
  - `catalogue/root.go` names the groups `installed-apps` and `leftovers` as plain strings.

- Part 8, from the review of wave 2 (2026-11-18):
  - `startup.SystemRows` and the root scan each build an app index: two bundle walks per scan that can disagree.
    Pass one index in.
  - The three lines that turn a program look-up into present, missing or unknown exist in `core/startup` and in
    `core/perms`. Share them through `core/progpath`.
  - `apps.Inspect` still uses the process's own user id and `parentWritable`; the root engine must not call it
    without a subject.

- Part 8, steps moved to a later version (design section 9):
  - A4, Reset Leftover Permissions: after hand test H-A2 shows `tccutil` resets an id of a gone app.
  - A5, the helper's read of the system privacy database: only if hand test H-A1 shows the person's engine cannot.
  - A6, the root permission reset: only if hand test H3 shows entries left behind.
  - B7, background items as macOS lists them (`sfltool dumpbtm`, display only): after hand test H-B2.
  - C7, vendor folders under `/Library/Application Support` tied by installer receipt.
  - C8, Apple's App Store apps (Pages, Numbers, Keynote, iMovie, GarageBand, Xcode) as an uninstall list.
  - C9, Remove Preen from Settings.
  - The MDM note in the uninstall confirmation, and a `managed` lock from the background items.

- Part 8, from the reviews of the root uninstall and the Startup relay (2026-11-18):
  - Root stops the background jobs an app registers from inside its bundle before the bundle moves (design 6.1;
    ruling 25 moved it out of 0.2.0).
  - Root startup rows carry the script of an interpreter job, so its grants can be shown (ruling 28).
  - The Overview's startup rows show what each item may do, as the Startup screen does.
  - A broken root row of an installed app can be removed without uninstalling the app (ruling 17 refuses it).
  - The root check "nothing of the app runs" looks at programs inside the bundle. A copy of the app that macOS
    runs from another place (a translocated app) carries the bundle id but another path; count processes by id
    too (needs the running ids on the app index).
  - The record of a root move keeps no file flags and no access lists, so a Restore does not put them back.
  - Root's own log says `move-denied` where the result says `app-management`.
  - When one of several chosen apps cannot be finished on the person's side, the root part of the others still
    runs (ruling 29 skips the whole root part for that run).
  - The person's Startup rows are not signed (only `SystemRows` asks `codesig`), so `preen startup` never prints
    "signed by". Sign them too, within a time budget, or drop the line. (Review of B5, point 8.)
  - The smaller points of the reviews of B5, C4, C5 (both parts) that were not fixed are listed in
    `docs/research/review-part8-b5.md`, `-c4.md`, `-c5a.md` and `-c5b.md`, sections "Smaller points".

## Engine wording and names

- The remark for a failed tool command still says "the item is still there"; part of it may be
  gone.
- "Background services of macOS" is said for any owner outside an Applications folder.
- Group names inside the modules (for example "User caches" to "App caches") in the catalogue,
  with the golden updates.

## Hand tests for the owner

See `docs/design/2026-11-17-part8-permissions-startup-uninstall-all.md` section 11 (part 8, in the order to run
them), `docs/design/2026-11-15-uninstall-and-permissions.md` (H1 to H10), the root helper design
(T1 to T15 and the five checks of the R4 review), the Files design (the cloud-only read and the
iCloud Desktop Trash test), and `sudo xcodebuild -license accept` for `swift test`.
