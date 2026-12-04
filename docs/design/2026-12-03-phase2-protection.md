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
