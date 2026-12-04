# Phase 2: Protection (malware scan, processes, persistence)

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 2, with Kousha's answers 5, 6 and 7.
CleanMyMac's Protection module is the model for the flow: scan, list, choose, remove, report.

## 1. Preen's data files

**One format for every data set** (malware, later firewall lists, GeoIP, agent rules). A file is:

| Part | Content |
|---|---|
| Magic | `PREENDAT` |
| Header (JSON, length-prefixed) | `kind` (for example `malware`), `version` (an integer that only grows), `created` (UTC), `min_preen` (the oldest Preen that may read it), `count`, and `encoding` (left out for JSON lines; `binary` for kinds whose body is one binary blob, such as `geoip`). The reader takes the encoding from the kind and refuses a file whose header says otherwise. Unknown header fields are refused, so a new field means a new format byte. |
| Body | The entries of that kind, gzip-compressed JSON lines |
| Signature | Ed25519 over magic, header and body |

**Keys.** The public key is built into the engine. The private key lives in Vault at
`kv/preen/data-signing` and is used only by the build tool. Nothing in the repo holds it.

**Where files come from.**
- Built in: inside the app, `Preen.app/Contents/Resources/data/<kind>.pdat`.
- Update slot (answer 7): `~/Library/Application Support/Preen/data/<kind>.pdat` for the window and the
  person's engine, `/Library/Application Support/Preen/data/` for the helper (written only by the helper).
  A file there is used only when its signature is valid, its kind matches and its version is higher than
  the built-in one. Otherwise it is ignored and a quiet line says why.
- `preen data status` lists each kind, its version, date and source. `preen data install <file>` checks
  a file and copies it into the slot. The window's Settings has "Data" with the same facts and an
  "Update from server" button that is shown but off, with the line "No update server yet."

**Build tool.** `core/cmd/preen-data` (Go, in the repo) turns source lists into a signed file; `make data`
runs it with the key from Vault and the signed file is kept in the repo at `data/built/<kind>.pdat`. The
sources for `malware` are Preen's own rule file `data/malware-rules.json` and, once Preen has an abuse.ch
key, MalwareBazaar macOS samples (SHA-256, family name; CC0). MalwareBazaar's free exports ended; its API
needs an account key (open question for Kousha).

## 2. What a malware entry can say

| Rule kind | Matches |
|---|---|
| `hash` | SHA-256 of a file |
| `team` | A code-signing Team ID known to sign malware |
| `cdhash` | A code directory hash |
| `name` | A bundle id or launch label known to be malware |
| `path` | A glob of a place only malware uses |
| `bytes` | Up to 4 byte patterns that must all appear in the first 4 MiB of a Mach-O or script |

Each entry has an id, a family name, a severity (`malware` or `adware` or `pup`) and a one-line plain
description. There is no rule language beyond this table, so a data file cannot run code.

**Apple's XProtect as a second source.** Every Mac holds Apple's own malware rules in
`/Library/Apple/System/Library/CoreServices/XProtect.bundle/Contents/Resources`, updated by Apple. Preen
reads them in place at scan time and never copies them into the repo or the app:
- `XProtect.plist`: byte patterns and file hashes per family, read as `bytes` and `hash` rules.
- `XProtect.meta.plist`: blocked Safari extensions (bundle id and Team ID) and blocked plug-ins.
- `XProtect.yara` and `XPScripts.yr`: YARA rules. Preen reads a fixed subset of YARA (text, hex and
  simple regular-expression strings; `all of`, `any of`, counts, `filesize`, `uint8/16/32` at an offset,
  `and`, `or`, `not`). A rule that uses anything outside the subset is skipped and counted, never guessed.
The file is read no-follow, must be owned by root and sit on the sealed system volume or under
`/Library/Apple`. A finding from XProtect names "Apple XProtect" as its source and Apple's family name.

Limits of the matcher: one time budget per file covers every kind of rule; a file it cuts is marked
incomplete, never clean. A `*` gap in a plist pattern or an open-ended regular expression reaches at most
256 KiB past where its match starts: a longer match is not found (YARA has a scan limit of its own). If no
XProtect rule loads at all, the scan says so in a plain line and does not count as a clean scan.

## 3. The scan

**Who scans.** With the helper: the root engine scans the whole Mac. Without it: the person's engine scans
what the person can read, and the result says which places were not read.

**Where.** `/Applications`, `~/Applications`, `~/Downloads`, `~/Desktop`, `~/Documents` (only executable
files and installers there), `~/Library/Application Support`, `~/Library/LaunchAgents`,
`/Library/LaunchAgents`, `/Library/LaunchDaemons`, `/Library/Application Support`, `/Users/Shared`,
`/private/tmp`, `/private/var/tmp`, and every program a persistence item or a running process points to.
Protected system paths (the sealed volume) are not scanned: macOS guards them.

**What is read.** Mach-O files, scripts with a `#!` line, app bundles, `.pkg`, `.dmg` (not mounted, only
hashed), `.zip` (not opened in phase 2). Files over 512 MiB are hashed only if a `hash` rule could match
that size. Every read is no-follow, from the file's own descriptor, as in the cleanup scan.

**Processes.** For each running process: its path, whether the file is gone (a deleted binary), its
signature (valid, Apple, Developer ID, ad hoc, none) from the `codesig` package, its parent, its user, and
what starts it (a launch item, a login item, none). A process matches a rule through its file. A process
with no file and no signature is "suspicious", never "malware".

**Persistence.** Launch agents and daemons (person and system), login items and background items (read
with `sfltool dumpbtm` in the helper, vetted as in the phase 1 design), configuration profiles (read with
`/usr/bin/profiles list -output stdout-xml` in the helper), and browser extensions for Safari, Chrome,
Edge, Brave, Firefox (read from their profile folders). Each item names the program it starts, and that
program is scanned.

**Browser extensions and login items (step 2b-3, the person's engine).** For each browser profile of the
person:
- Chrome, Edge and Brave: every `Extensions/<id>/<version>/manifest.json` under the profile folders in
  `~/Library/Application Support` (`Google/Chrome`, `Microsoft Edge`, `BraveSoftware/Brave-Browser`). A
  profile is any folder of the browser's folder that holds an `Extensions` folder (at most 64 per browser;
  `Default`, `Profile N`, `Guest Profile` and `System Profile` are also listed when they are links). The
  id is the folder name (32 letters `a` to `p`); the shown name is the manifest's `name`, or the id when
  the name is a `__MSG_` key. A Chrome finding's path is the extension's folder; its size and SHA-256 are
  those of one `manifest.json`, so they are not the size to move: step 2c measures the folder.
- Firefox: each profile in `~/Library/Application Support/Firefox/Profiles`, read from its
  `extensions.json` (id, `location`, name). An id that is empty, is `.` or `..`, starts with a dot,
  holds a `/` or is not plain text is refused and listed as not read. The file of an extension is the
  `.xpi` named `<id>.xpi` in the profile's `extensions` folder (hashed, not opened), else an unpacked
  `extensions/<id>` folder; each is found by handle with no link followed, and the path of a finding is
  given only for a file or folder that is really there. An entry whose `location` is not one of the add-ons
  that Firefox ships itself (`app-system-defaults`, `app-builtin`, `app-system-addons`, `app-system-share`,
  `app-global`, which stay quiet) and whose file is not there is listed as not read. A finding with no
  file has an empty path and the flag "no file": step 2c offers it no quarantine, only Keep, with the line
  "Remove it in Firefox's Add-ons page". Preen never edits Firefox's `extensions.json`.
- Safari: the app extensions that Safari loads live inside apps (`Contents/PlugIns/*.appex`). Every
  `.appex` of an app in `/Applications` and `~/Applications` whose `Info.plist` says
  `NSExtensionPointIdentifier` `com.apple.Safari.web-extension` or `com.apple.Safari.extension` is an
  extension; its bundle id and main program are read, the program with its signature (so XProtect's
  blocked extension list, bundle id plus Team ID, can match). The path of the finding is the `.appex`
  folder, whether or not the program could be read. A program name that cannot be opened is listed with
  the `.appex` path and the name as written, quoted.

A `name` rule matches an extension id or a Safari extension's bundle id. A finding names the browser and
profile under "what starts it". Extensions are never Suspicious (they hold no program of their own except
Safari's). Every read is no-follow and size capped (a manifest or `extensions.json` over 1 MiB is listed
as not read); a profile folder that cannot be read is listed by name.

The person's login items (Login Items in System Settings and the helpers apps register) come from the
same reader as the Startup screen; each one names its program, and that program is scanned like a launch
item's. The program is taken as the item writes it, never as the reader resolved it: a link is listed as
not read and is not read through. The item "starts at login" only when it is not switched off. App
services are labelled "App service", the others "Login item". A row with no program is listed as not read,
with two quiet exceptions: a row whose app is not installed (nothing can start; a note gives the count)
and a row that runs now (the process part reads its program). A row whose program the reader would not
name is always listed. The background item database (`sfltool dumpbtm`) and configuration profiles need root: they are
read by the helper in step 2d.

**Suspicious, not malware.** A finding with no rule match but at least two of: no valid signature, starts
at login, lives in a hidden folder or `/tmp`, its file is gone while it runs, its name imitates an Apple
name. At least one of the two must be a strong reason (starts at login, file gone while it runs, imitates
an Apple name); no signature plus a hidden folder is not enough, as developer tools live there. Only
running programs and programs that persistence starts can be suspicious; a file the walk finds is
reported only on a rule match. "No valid signature" counts only for a Mach-O program, since scripts are
never signed. Suspicious findings are shown in their own group, never ticked, with the reasons in plain
words. (A real scan of a developer's Mac gave 1,796 false findings under the looser rule.)

**What the scan does not read, and says so.** A program that a persistence item or a process names is
read even when its path holds a space or other odd characters; one that cannot be read is listed as "not
read" with the reason, and the scan does not call the Mac clean while such an item is listed. Inside an
app bundle only the main program is read (the one `CFBundleExecutable` names, or at most 32 programs of
`Contents/MacOS`; past that the rest is listed as not read); a folder named `.app` with no
`Contents/MacOS` is walked as a folder. A `BundleProgram` item is listed as not read. Walked files that
are kept in iCloud only are counted in a note; a program that persistence or a process names and that is
in iCloud only makes the scan incomplete. Walked loose files are not matched against Team ID or code
directory hash rules (too many to check one by one); items, processes and the main programs of apps are.
The person's ignore list can be written by malware running as that person; the root helper keeps its own.
Safari extensions are looked for only in the apps at the top level of `/Applications` and `~/Applications`:
apps in subfolders, host apps kept elsewhere (for example in `~/Library/Application Support`) and an `.app`
that is a link are not reached, and a link is skipped without a line. The `pluginkit` read in step 2d
closes this gap.

**Running often.** Until Apple grants Endpoint Security, the window repeats the process part every 10
seconds while Protection is open, and the menu bar does it every 5 minutes (phase 7 shows its alerts).

## 4. The list and the three choices (answer 6)

The list shows each finding: icon, name, family, severity, path, size, what starts it, whether it runs.
Groups: Malware, Adware and unwanted, Suspicious. Malware and Adware are ticked; Suspicious is not.

A finding inside an `.app` (an app's main program, a Safari extension) is acted on as the outermost
`.app`, the host app: moving a part would break the app's seal. The confirmation names that app. This
holds for the app main programs found by the walk as well.

For each finding (and for the ticked ones together) the person picks one:

| Choice | What happens |
|---|---|
| Quarantine (default) | The running process is stopped (section 5), its persistence item is turned off, and the file moves to Preen's quarantine with a record, so Restore can put it back. A person's file goes to `~/Library/Application Support/Preen/Quarantine`, a root file to `/Library/Application Support/Preen/Quarantine` (root only, mode 0700) |
| Delete permanently | Same stop and turn-off, then the file is removed. Follows the permanent-delete rules: the person's choice for one run, the yes names count and size and says it cannot be undone. Never as a fallback |
| Keep | Nothing is changed. The finding's SHA-256 and path go on the protection ignore list and it is not raised again. The ignore list is shown in Settings and an entry can be removed |

Quarantined files lose their execute bits and get the `com.apple.quarantine` attribute, so they cannot run
from the quarantine folder.

A root finding needs the phase 1 Touch ID check before the helper acts.

## 5. Stopping a process

Only through the helper for processes of other users or root, through the person's engine for their own.
The process is named by pid, start time and path; all three are checked again right before the signal.
SIGTERM, then SIGKILL after 5 seconds. Apple-signed processes and processes on the sealed volume are never
stopped. A stop that fails leaves the file in place and the finding open, with the reason.

## 6. The Overview

The Overview scan runs the Protection scan as one more group. Its findings join the one plan with the
default choice (quarantine). The confirmation names them as threats with count and size.

The Overview's Protection group (step 2e). The window does the joining; the engine does not change. When the
Overview's scan ends, the window runs the ordinary Protection scan, so the Protection screen shows the same
list. The summary shows at once and its Threats card says "Checking…" until that scan ends. Malware and Adware
are ticked; Suspicious is listed without a tick and is reviewed in Protection. The one button makes the
Overview's plan and then a Protection plan of the ticked threats with the choice Quarantine, never a permanent
delete. The one confirmation states both, the threats with count and size and each path. On yes the Overview's
plan runs first, then the Protection plan; a run that was stopped or ended with an error leaves the threats
untouched and says so. With only threats ticked, no Overview plan is made. A threat the plan refuses (it needs
the helper, it changed) is listed with its reason and is handled on the Protection screen. Every check of both
plans holds, as each runs through its own request. The scan list has no step row for Protection yet.

## 7. Engine and helper requests

| Request | Does |
|---|---|
| `protect_scan` | Runs the scan (session, progress events, results like other scans) |
| `protect_plan` | Takes findings and a choice per finding, answers a plan with a digest |
| `protect_execute` | Runs the plan (dry run by default on the command line) |
| `protect_ignore` | Adds or removes a protection ignore entry |
| `data_status`, `data_install` | Section 1 |

The helper gets matching fixed ops. It never takes a path or a command from a client: a plan is made by
the root engine from its own scan, as for cleanup.

Command line: `preen protect scan`, `preen protect clean [--apply] [--delete-permanently]`,
`preen protect ignore add|remove|list`, `preen data status|install`.

## 8. Tests

- Data: signature good, bad, wrong kind, lower version, too-new `min_preen`, truncated file.
- Rules: each kind matches and does not match; `bytes` reads no further than 4 MiB.
- Scan: a fake tree with test samples (harmless files whose hashes are put in a test data file; never real
  malware in the repo), symlinks not followed, places that cannot be read are reported.
- Choices: quarantine and Restore round trip; permanent delete only with the typed count; keep adds an
  ignore entry and the next scan does not raise it.
- Stop: identity changed between scan and stop is refused; Apple-signed is refused.
- Hand test H-P2-1 (built, not run): scan the real Mac with the helper and the EICAR-like test file Preen
  ships for this purpose; quarantine it; restore it.

## 9. Built in step 2c: the person's engine acts on findings

Step 2c builds the three choices, the stop and the turn-off for the person's own findings, on the command line.
The helper's part (root findings) is step 2d; the window and `protect_plan`/`protect_execute` follow in 2c-2.

**Which findings.** A finding whose target the person owns and can change. A target owned by another user or
root, on the sealed volume, in a protected path, or inside Preen's own quarantine is refused `needs-helper` or
`protected`; the finding stays open with that reason. In 2c Preen acts only inside the person's home; a
target the person owns elsewhere (an app in `/Applications`, a file under `$TMPDIR`) is refused `needs-helper`
and waits for the helper (2d).

**Target.** A file finding acts on the file. A finding inside a `.app` acts on the outermost `.app` (section 4).
A folder counts as an app bundle only when it holds `Contents/Info.plist` (read without following a link) and
the finding lies under its `Contents`; a plain folder whose name ends in `.app` is not a bundle, and the
finding itself is the target. A browser extension acts on its own folder (`<profile>/Extensions/<id>`) or
`.xpi`: a narrow exception inside the protected browser folders, for that folder only, and only while the
browser is not running ("Quit <browser> to remove it"). A `no_file` finding offers only Keep; the others are
refused `no-file`, and the line says "Remove it in Firefox's Add-ons page".

**Plan.** `preen protect clean` runs a fresh scan and plans from it; no path comes from the person. Malware and
Adware are picked with the choice Quarantine; Suspicious only when named (`--pick ID`). `--keep ID` makes a
finding Keep. Each target carries its identity (device, inode, size, modification time, and the SHA-256 of a
file) taken by handle without following a link. The plan has a digest, expires after 10 minutes and runs
once, like a cleanup plan. Without `--apply` it is a dry run.

**Order per finding.** Turn off what starts it, stop its processes, then move or delete. The turn-off comes
first because launchd would start a `KeepAlive` job again after the stop. A step that fails
ends that finding there, says what was done, and leaves the rest in place. A failed quarantine never
becomes a delete.

**Stop.** Only the person's own processes; others are `needs-helper`. Pid, start time and path are read again
right before the signal. Apple-signed programs and programs on the sealed volume are never stopped
(`apple`). SIGTERM, then SIGKILL after 5 seconds; a process still there ends the finding with `stop-failed`.
A pid can be reused in the moment between the last check and the signal; the check narrows that to
milliseconds and cannot close it without the kernel's help.

**Turn off.** A launch agent of the person in `~/Library/LaunchAgents` that starts the finding is switched off
through the Startup module's own launchctl forms (gui domain of the person only), and its plist moves into the
same quarantine entry. With Delete permanently the plist still moves to a quarantine entry of its own: a
startup plist is never deleted permanently. Other starters (login items, background items) are named in a line: "Turn it off in
System Settings, General, Login Items." Preen changes them in phase 1's BTM work, not here.

**Quarantine.** `~/Library/Application Support/Preen/Quarantine`, mode 0700, owned by the person; a link or a
folder of another owner there is refused. Each entry is a folder with a random 16-hex id holding the moved
item and `record.json` (original path, the identity of the original folder and of the item, size, SHA-256,
finding id, family, rule, time, and the modes changed). The move is one rename through folder handles; a
target on another volume is refused `other-volume` and stays. After the rename the moved object's identity
is read again in the entry; if it is not the checked one, it is renamed back and the finding ends `changed`. After the move every regular file in the item
loses its execute bits (a walk that follows no link, at most 100,000 entries; past that the record says
`modes-partial`), and every regular file in it gets `com.apple.quarantine`. The record keeps the old modes and whether the
attribute was there.

**Restore.** `preen protect quarantine list` and `preen protect restore ID [--apply]`. The item goes back only
when the original folder still has the recorded identity and the name is free; Restore never overwrites. The
record is checked before anything moves: its original path must equal its folder plus name, and the folder
must pass the same place rules as a plan (inside home, not protected, not in the quarantine, same volume).
The list and the dry run show the place that will be written. The modes come back (permission bits only, never
setuid or setgid), and the attribute is removed only if it was not there before. When one part of an entry
cannot go back, the parts already back leave the record and the result says "partly restored" with what is
left. A launch agent that was switched off stays switched off; the result line says so.

**Delete permanently.** `--apply --delete-permanently`, as for cleanup: the yes names the findings, gives count
and size, says it cannot be undone and the Trash keeps no copy, and the count is typed at a terminal. Never as
root. The removal re-checks the identity by handle and follows no link. Before anything is turned off or
stopped, the whole target is checked for removal (as an uninstall does); a target with one part that cannot be
removed is refused at plan time and again at run time, so it is never half deleted.

**Keep.** Adds the finding's SHA-256 and path to the protection ignore list (step 2b). A finding with no file
or no hash is kept by its key instead (rule id and the extension or item id), and the scan matches that key.

Each action is written to Preen's run log, as for cleanup: every stop, turn-off, move, delete and refusal,
with its reason. A move to the quarantine has its own state, `quarantined`.

In 2c the run-once guard and the digest protect plans made and run in one command. Before the window sends
plans (2c-2), the engine keeps the plans it issued by id and runs only those, once.

## 10. Step 2d: the helper acts on the findings the person cannot

**Which findings.** The ones the person's engine refuses `needs-helper`: a target outside the home, a target
another user or root owns, a process of another user. Everything the person can do stays with the person's
engine; the helper refuses a target that lies in the person's home and belongs to the person (`not-root`).

**Requests.** The helper gets three fixed ops. None takes a path, a pid or a command.

| Op | Fields | Does |
|---|---|---|
| `protect_scan` | none | Root runs the Protection scan itself, for the person the peer names, and keeps the result as a session of that person. Events: progress, then the findings and the verdict. |
| `protect_plan` | `session`, `items` (finding ids) | Plans from that session only. An id the session does not hold is refused `unknown-finding`. Answers the plan id, its digest, and per item: target, size, what will be turned off and stopped, or the refusal. |
| `protect_execute` | `plan`, `dry_run`, `confirm` (the digest) | Runs the plan once. A real run needs the digest. |

A finding id is the hash of path and rule, so the id the window got from the person's scan names the same
finding in root's scan, or nothing. The keep list stays with the person's engine: Keep never needs root, and
root's scan does not read it. Root acts only on the ids it is handed and found itself.

**The one choice.** Quarantine. Root never deletes permanently (the project rule); the window does not offer
Delete permanently for these findings, and a plan that asks for it is refused `root`.

**The plan trusts the scan's place and hash.** The folder of a finding must be the folder the scan named: if a
folder above it is a link now, the item is refused `link` (only the system's own `/tmp`, `/var` and `/etc`
links count as the same place). A file finding whose SHA-256 is no longer the scan's is refused `changed`.

**Where the item goes.** Through the root mover that cleanup and uninstall use (`root.Mover`): an app bundle
with `MoveBundle`, anything else with `Move`. Its checks all hold: handles, no link followed, identity, the
root lists of protected paths, the sealed volume, one rename, records before and after. The item lands in
the person's Trash and shows in Preen's list of moves, where Restore puts it back. It does not go into the
person's quarantine folder: root never writes there. The result line says "Moved to the Trash".

**Order per finding**, as in section 9: turn off what starts it, stop its processes, move.
- Turn off: a job in `/Library/LaunchDaemons` or `/Library/LaunchAgents` whose program is the target is
  switched off through the root package's own switch (the Startup module's forms). Its plist moves with the
  mover and is never deleted. A job that cannot be switched off ends the finding `turn-off-failed`; nothing moved.
- Stop: a process of any user whose program is the target. Pid, start time and path are read again right
  before each signal. Never an Apple-signed program, never one on the sealed volume, never pid 1, never
  Preen's own helper or engine. SIGTERM, then SIGKILL after 5 seconds; still there ends the finding `stop-failed`.
- Move: a refusal or failure of the mover ends the finding with the mover's reason. What was turned off
  stays off and the line says so.

**Never.** A target Apple signed, on the sealed volume, in the root lists of protected paths, or inside
Preen's own folders. A finding with no file. More than one run of a plan; a plan older than 10 minutes.

**Records.** Every turn-off, stop, move and refusal goes to root's log with its reason, as for cleanup.

**The window.** After a run, the findings refused `needs-helper` stay listed with one button, "Remove with
the helper", shown when the helper is approved. It runs root's scan, plans those ids, shows one confirmation
(names, count, size, "moved to the Trash", what will be stopped) and runs the plan. Without the helper the
line says "Preen's helper is needed to remove these."

**The person's engine relays (step 2d-2).** The window talks only to the person's engine. `protect_root_plan`
(`picks`: finding ids) runs the helper's scan, plans the picks that scan found, and answers the plan id and
the items; a pick that was not found again is refused `changed`. `protect_root_execute` (`plan`, `dry_run`)
runs it. The engine keeps the digest and sends it to the helper itself; the window never sees it. A plan is
gone after any run, a dry run too. The hello names the capability `protect-root`.

**Tests.** Root mode on a fake tree with fake process and launchctl seams: outside-home target moved; a
person's own target refused `not-root`; delete refused `root`; an unknown id refused; Apple-signed and
sealed refused; a changed identity refused; turn-off failure moves nothing; the plan runs once; a dry run
changes nothing. Protocol: strict fields per op, a path field is refused `bad-request`.
Hand test H-P2-2 (built, not run): with the helper approved, a harmless test file owned by root in
`/Library/Application Support` whose hash the test data names is found, moved to the Trash and restored.

## 11. Built: the page in the app's style, 2026-12-04

**Why the window hung.** The model set `progress` on every progress event of the engine. A scan sends
thousands, so the window drew the page thousands of times and stopped answering.

**Throttle.** The model shows a progress event at most five times a second (`progressInterval`, 0.2 s). An
event that comes sooner waits; a newer one replaces it; the waiting event is shown when the 0.2 s are over.
When the scan ends, the last waiting event is shown first, then the progress is cleared. The clock and the
timer are given to the model, so a test feeds 10,000 events and counts the changes.

**Start page.** In the style of a module's start page: the shield on the accent tile, the title, one
sentence, the round Scan button, and the last scan's time and verdict when there was one.

**Scanning page.** In the style of the Overview's scanning page: the pulse with the shield, "Checking your
Mac", the count of files as the large figure with grouped digits (92,500), one quiet line with the folder
(home as `~`, cut in the middle, one line, never wider than the page), and a bar at the bottom with "Nothing
is changed by a scan." and Stop.

**Result page.** The findings are row cards in one card per group. Only malware and adware carry the warning
mark. When nothing is found, the page is one calm line with the verdict and the scan time, and Scan again.
The picked items and the action button are in the bar at the bottom. Every word is in `ProtectText`.
