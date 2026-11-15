# Root helper design

Date: 2026-11-15
Status: design, nothing built
Builds on: [foundation](2026-11-11-foundation.md) sections 4, 7, 9 and 12,
[part 5](2026-11-14-part5-root.md) sections 4 to 7, [part 6 memory](2026-11-14-part6-memory.md)
sections 2 and 4, [part 6 startup](2026-11-15-part6-startup.md) section 5.5
Research: `docs/research/part5-root-helper.md` (local, not in git), and the sources in section 20
Replaces: part 5 section 6 steps 2 and 3. Step 2 (one password dialog per action) is dropped.

## 1. Goal

The owner asked: "The app must always run with root, so it can read and check everything."

What this design gives instead, and why:

- The window never runs as root. A graphical app as root is unsafe (every library it loads, every
  file dialog and every plug-in runs with full rights) and macOS does not support it well. Apple's
  own advice is not to run GUI code as root.
- The same reach comes from a small root helper. The person installs it once, with macOS's own
  approval and an administrator password. After that the helper is always there when the app needs
  it, and never asks for the password again.
- The helper is not a general "run as root" channel. It does only the typed actions the root engine
  already has (`free`, `remove-system-file`, `stop-daemon`, `disable-daemon`, `enable-daemon`), plus
  three new read-only actions (section 9). It checks every request again itself.
- Root does not get past macOS privacy protection. "Read everything" also needs Full Disk Access,
  for the app and possibly for the helper (section 8).

In short: Preen can always reach root, but only for named, checked work. That is the most a
cleaner should have, and it is what the project rule allows: "The app may ask for what it needs,
including an administrator password and a root helper."

## 2. What exists

- `preen root <action>` under `sudo`, in `core/root` and `core/cmd/preen/root.go`. Five typed
  actions, each with a dry run. The gate (`IsRoot`, `resolvePerson` from `SUDO_UID`, user id 501 or
  more, home directly under `/Users`), the evidence rules, the "asked" line before and the outcome
  line after in root's operations log, and the hand-over of a moved item to the person by its
  handle only.
- The window shows the `sudo` line with a Copy button for root work (startup daemons, leftovers under
  `/Library`) and "needs an administrator" for Free up.
- The app starts one child, `Contents/Helpers/preen serve`, and talks JSON lines to it.
- `make app` signs ad hoc. The installed copy in `/Applications` was signed by hand with the
  Developer ID identity, hardened runtime, not notarized (handover of 2026-11-15). Its designated
  requirement is `identifier "dev.koushamad.preen" and anchor apple generic and certificate
  1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and
  certificate leaf[subject.OU] = <team>` (read on the reference Mac).
- The source check `app/Tools/check-sources.sh` allows one service management call,
  `SMAppService.openSystemSettingsLoginItems()`, in `PreenUI/LoginItemsSettings.swift`, and nothing
  else of the framework.
- `core/root` links AppKit today, through `core/trash` (the Finder recycle bridge) and
  `core/memory` (the quit call). Seen with `otool -L` on the installed engine.

## 3. Decisions

| Question | Decision | Why |
|---|---|---|
| How root is reached | `SMAppService.daemon`, plist inside the bundle, approved once in Login Items | Apple's supported way since macOS 13. `SMJobBless` is deprecated, needs requirement strings in two Info.plists, and one report says it fails on macOS 26.4. The app's minimum is macOS 14, so nothing older is needed |
| Language of the helper | Go: a separate executable `preen-helper`, built from the same `core` packages, with a small C file for the XPC listener | One copy of the rules. launchd starts the exact signed binary, so no root process ever runs a file the person could swap. Section 4 compares the options |
| Transport | XPC Mach service in the privileged bootstrap, C API on both sides | The system checks the peer's code signature on every message. No socket file, no hand-made signature check |
| Who talks to the helper | The app's main executable only. Not the engine child, not the command line | The engine is a command line tool anyone can run with any arguments; accepting its signature would let any local process drive the helper |
| When it runs | On demand. launchd starts it when the app connects; it exits 10 seconds after the last connection closes | Nothing runs as root while nobody needs it |
| Who it serves | A person whose user id is 501 or more and who is in the `admin` group | The same people `sudo` serves. A standard user on a shared Mac gets no root work from an admin's approval |
| Where the app must live | `/Applications/Preen.app`, not translocated, not in a Trash | Apple recommends `/Applications` for daemons, so the helper can start before login. A fixed place makes "moved" and "stale" easy to tell |

## 4. Language: options compared

| Option | One copy of the rules | Root runs a file the person can change | Caller check | New code |
|---|---|---|---|---|
| A. Go `preen-helper`, cgo XPC listener (chosen) | yes | no: launchd starts the signed binary it recorded | system, per message | a C file of about 150 lines for the blocks; a Go handler |
| B. Swift daemon that starts `preen root` for each request | yes | yes: the root daemon starts `Contents/Helpers/preen`, which lives in a folder the person can write. A check of its signature before the start leaves a window in which it can be swapped | system | a Swift daemon, plus the gap |
| C. Go daemon on a Unix socket, peer audit token checked by hand | yes | no | hand-made; Apple's engineer warns this is open to time-of-check problems | socket activation through cgo, signature check through cgo |
| D. The `preen` binary itself in a daemon mode | yes | no | system | none, but root then carries the scanner, the server, AppKit, and the command line's identity |

A wins. D is close, but a separate main package keeps root's code small, gives the daemon its own
code signing identifier, and lets the build prove the daemon links no AppKit (section 12). Both A
and D are "the preen code in a daemon mode"; A is the narrow form.

Risk of A: Go's runtime with XPC's dispatch queues. Calls from C into Go on threads Go did not make
are supported by cgo. The C file does the minimum: it receives a message, copies its bytes, calls one
exported Go function, and sends the reply. All logic is in Go and tested without XPC.

## 5. How it fits together

```
Preen.app (person)                         launchd (root)
  window + menu bar                          starts on demand:
  HelperClient (XPC, privileged) ---------->   Contents/MacOS/preen-helper
       ^           |                              helper handler (Go)
       |           v                              core/root typed actions
  preen serve (person, child)                     root operations log
    plan, executor, person's operations log
```

1. The engine, as the person, decides what root work an item needs. It builds the request from
   what it scanned: the action and its typed arguments.
2. The engine writes the "asked" line in the person's operations log, then asks the app to relay
   the request (event `root_call`).
3. The app shows its own confirmation for an action that changes something (section 11), then sends
   the request to the helper.
4. The helper checks the caller (system), the person (section 6), and the request's shape (section
   10), then runs the root engine's action. The root engine checks everything again from scratch,
   writes its own asked and outcome lines in root's log, and returns its result.
5. The app passes the result back to the engine (request `root_reply`). The engine looks at what it
   can see as the person (the item gone from its place, the place in the Trash owned by the
   person), writes the outcome line in the person's log, and reports the item.

The app never builds a request from its own data and holds no rule. It only relays, and shows the
confirmation.

## 6. The root engine in helper mode

Changes to `core/root`, all small:

- The person. Today `resolvePerson` reads `SUDO_UID`. It gets a source: `sudo` (as today) or
  `helper` (the peer's effective user id from the XPC connection, `xpc_connection_get_euid`, taken
  by the C file, never from the message). In helper mode `SUDO_UID` is never read. Every other check
  of the person stays: 501 or more, home directly under `/Users`, owned by that user.
- New check in helper mode: the person is a member of the `admin` group, read from the user database
  (`getgrouplist` through a seam). Refused as `not-admin` otherwise.
- The log. Root's operations log is the one `sudo preen root` uses, in root's home as the user
  database names it (`/var/root/Library/Application Support/preen`), not from `HOME`, which launchd
  does not set for a daemon.
- AppKit. The Finder recycle call moves to its own package that only the executor imports; the quit
  call of `core/memory` moves out of the package that `purge` lives in. `core/root` then links no
  AppKit, and the build checks it (section 12).
- Nothing else changes. The five actions, their arguments, the evidence rules, the hand-over by
  handle and every reason word stay as they are.

## 7. Lifecycle

### 7.1 States the app shows

| State | How the app knows | What the person sees |
|---|---|---|
| `unsigned` | The app's own signature has no team (ad hoc build) | Helper cannot be used; the `sudo` line stays |
| `wrong-place` | The app does not run from `/Applications/Preen.app`, or runs translocated | "Move Preen to Applications" |
| `not-installed` | `status` is `notRegistered` or `notFound` | Install button |
| `needs-approval` | `status` is `requiresApproval` | Steps and a button to Login Items |
| `starting` | `status` is `enabled`, no answer yet | A spinner, at most 10 seconds |
| `ready` | `enabled`, and `hello` answered with the same build | The fixed actions are offered |
| `updating` | `enabled`, `hello` answered with another build, or another bundle path | Re-registered by itself (7.3) |
| `older-than-before` | The helper refuses: this build is older than one that ran before | "Install the newer Preen" |
| `no-answer` | `enabled`, but no answer in 10 seconds, twice | Remove and install again |

Every state but `ready` keeps the `sudo` line with Copy, as today. Nothing is hidden.

### 7.2 Install

1. The person presses Install Helper in Settings (or in a root row's "Set up" link, which opens
   Settings). Never at first launch, never by itself.
2. The app checks `wrong-place` and `unsigned` first.
3. `SMAppService.daemon(plistName: "dev.koushamad.preen.helper.plist").register()`. The first call
   fails with "needs approval" and macOS shows its Background Items notification. The app then shows
   the `needs-approval` steps and calls `openSystemSettingsLoginItems()` when the person presses the
   button.
4. The person switches Preen on in Login Items and gives an administrator password to macOS. Preen
   never sees the password.
5. When the app comes to the front it reads `status` again, then sends `hello`.

### 7.3 Update and version match

- Each build has a build number: the commit count, padded to 8 digits (`00000412`). It is
  `CFBundleVersion` of the app and of the helper's embedded Info.plist. Padding makes string order
  equal number order, which the requirement language needs (section 13, open point 3).
- At every connect the app sends `hello`; the helper answers with its build, its protocol version
  and the path of the bundle it runs from.
- Same build and same bundle path: `ready`.
- Different build or path: the app calls `unregister` with its completion handler, waits for it,
  then `register` again on the main queue. Apple's header says to re-register after the executable
  changes, and to unregister first. Approval is kept across this. Then `hello` again. If it still
  differs: `no-answer`, with Remove and install again.
- The person is told in one line: "Preen updated its helper to match this version."

### 7.4 Downgrade floor

- The helper keeps the highest build it has ever run as in a root-only file,
  `/var/root/Library/Application Support/preen/helper-floor` (0600, opened by handle, no link). It
  only ever raises it.
- A helper whose own build is below the floor refuses every request but `hello` with
  `older-than-before`. Section 14 says why.
- The app's signature requirement on the helper side carries the floor (section 13), so an older
  signed app is also refused.
- Lowering the floor, for a person who means to go back, is an administrator's act at a terminal:
  `sudo preen root forget-helper-floor`, a typed action that only runs under `sudo` and that the
  helper itself refuses.

### 7.5 Remove

- Settings has Remove Helper, with a confirmation: "Remove Preen's helper? Free up, and removing
  files from the system Library, will need sudo in Terminal again." It calls `unregister`. Apple's
  header says a running service is killed. The state becomes `not-installed`.
- The helper's root log and floor file stay. They are a few kilobytes and are an administrator's
  record.

### 7.6 The app is moved or deleted

- Moved out of `/Applications`: at its next start the app is `wrong-place`. It does not use the
  helper, says "Move Preen back to Applications", and offers Remove Helper. Apple's header says
  `BundleProgram` follows a moved bundle, so the helper itself would still start; Preen chooses not
  to rely on a place it did not check.
- Two copies (say one in Downloads): only the copy in `/Applications` registers. A copy elsewhere is
  `wrong-place`.
- Deleted (dragged to the Trash, Trash emptied): the program is gone, so launchd cannot start the
  helper. The record stays in Login Items until the person switches it off. Nothing runs. Preen
  cannot clean this up after it is gone; the uninstall note on the download page (part 8) says to
  press Remove Helper first. Known gap 3.
- In the Trash, not emptied: the app there is still Preen's signed code. If it is opened from the
  Trash it is `wrong-place`.

## 8. Privacy protection (TCC)

Root does not pass privacy protection. What each part needs:

| Who | Needs | For |
|---|---|---|
| Preen.app | Full Disk Access | The Trash, Mail downloads, iOS backups, other apps' containers (as today). The engine child is covered by the app's grant, as foundation section 16 found |
| preen-helper | Full Disk Access, unless the app's grant covers it | Moving an item into the person's `~/.Trash` (`remove-system-file`), and reading the few `/Library/Caches` entries that answer "Operation not permitted" |
| preen-helper | nothing | `purge`, `launchctl`, reading `/Library/LaunchDaemons`, `/Library/PrivilegedHelperTools`, `/Library/Logs`, `/private/var/log` |
| Neither | App Management | Root never moves an app bundle (part 5 section 3) |

Whether the app's grant covers the helper is not settled. Apple's engineer says in one thread that a
daemon installed by `SMAppService` has the app as its "responsible code", and in a later one that
TCC's ability to trace a daemon to its app is "rather limited". So Preen measures instead of
assuming:

- The helper's `hello` answer carries `access`: whether it could open the person's `~/.Trash` and
  `/Library/Application Support/com.apple.TCC` as folders (both fail with "Operation not permitted"
  without Full Disk Access). It reads nothing inside them.
- Settings shows two lines: "Preen: Full Disk Access on/off" and "Helper: Full Disk Access
  on/off/unknown".
- When the app has it and the helper does not, the window says:
  "macOS did not pass Preen's access on to its helper. Open Full Disk Access, press +, press
  Command-Shift-G, paste the path below, and choose preen-helper." The path
  `/Applications/Preen.app/Contents/MacOS/preen-helper` has a Copy button. The Open button uses the
  one Full Disk Access link the app already has.
- After a grant the window sends `exit` to the helper, so its next start sees the grant.
- Until the helper has access, `remove-system-file` is refused by the helper with `no-access`
  before anything is moved, and read actions report the entries they could not open.

## 9. What root reading adds to scans

As the person the engine cannot read these, or reads them only in part (seen on the reference Mac):

| Place | As the person | With the helper |
|---|---|---|
| `/Library/Caches` (14 MB here) | some entries "Permission denied", some "Operation not permitted" | sizes of all entries, except those protected by TCC or SIP, which stay `no-access` |
| `/Library/Logs`, `/Library/Logs/DiagnosticReports` | the reports folder is `drwxrwx---` root | sizes and dates |
| `/private/var/log` (25 MB here) | partly | sizes and dates |
| The four folders of part 5 | names, but sizes of root-only support folders are partial | full sizes, so leftovers show real figures |
| Processes of root and system users | counted as "not read" (part 6 memory) | listed by name and footprint, without Quit |
| Launch daemons' running state | `launchctl print system/<label>` as the person; some fields hidden | loaded and pid for each plist in `/Library/LaunchDaemons` |

Out of scope, never read: other users' homes and their processes' names (only a count and a total
for each other person), anything under `/System`, file contents of any kind, extended attributes,
the Background Task Management store (startup open question 2 stays open).

### 9.1 Three read actions

New typed actions of the root engine. They change nothing and write no log line (reading changes
nothing, as for the person's scans).

| Action | Argument | Answer |
|---|---|---|
| `list-folder` | one key from a fixed list: `library-caches`, `library-logs`, `diagnostic-reports`, `var-log`, `launch-daemons`, `launch-agents`, `privileged-helpers`, `app-support` | for each entry directly in that folder: name, kind, allocated size of the whole entry, newest modification time, owner user id, identity (device, inode, type, creation time), and `partial` or `no-access` |
| `processes` | none | for each process of a user id below 501: name, executable path, footprint, user id. For each other person: one line with a count and a total, no names |
| `daemon-states` | none | for each label that names a plist directly in `/Library/LaunchDaemons` and passes `validLabel`: loaded yes, no or unknown, and the pid |

Rules that keep them from becoming a general file reader:

- No path in a request. The folder key maps to one absolute path in Go code. Unknown key:
  `bad-request`.
- One level of names. Inside an entry only sizes and dates are gathered, by the scanner's bounded walk
  through handles, no link followed, one device.
- Bounds: at most 5,000 entries per folder, 200,000 visited objects and 20 seconds per request.
  Beyond any bound the answer is marked `partial` and says which bound.
- Names are returned as the system gives them; the engine treats them as data. A later removal never
  takes a name from a read: it re-derives everything (part 5 section 4).

### 9.2 How a scan uses them

- The engine sends event `root_read` with the read and its key; the app relays it and returns
  `root_read_reply`. Without a ready helper the app answers `no-helper` at once.
- Cleanup gets two groups, "System caches" and "System logs". Each entry is an item with its size,
  `needs-admin`, never preselected. With no helper the group's state is `needs-helper` and the
  results say how to set it up, the way `no-access` says how to grant access.
- Removing system caches and logs is not in this design. The plan refuses these items with
  `needs-admin` and the detail "removing system caches arrives in a later step". They are listed so
  that nothing is hidden (known gap 1).
- Applications' leftovers under `/Library` keep their part 5 rules; only their sizes become full.
- Memory's consumer list adds the root and system rows without a Quit button, as part 6 promised.
- Startup's daemon rows get their running state.

## 10. Protocol between the app and the helper

One XPC dictionary per message, with one key `json` holding UTF-8 bytes. Every request expects one
reply (`xpc_connection_send_message_with_reply`). JSON is strict: unknown fields, missing fields, a
wrong type, a string over 1,024 bytes, a NUL byte, or a message over 16 KiB is `bad-request`, and
nothing runs.

Requests (`v` is the helper protocol version, 1):

| `op` | Other fields | Answer |
|---|---|---|
| `hello` | none | `protocol`, `build`, `bundle` (the path of the bundle the helper runs from), `floor`, `person` (`uid`, `admin`), `access` (`trash`, `tcc`: yes, no) |
| `act` | `action`, `dry_run` (required), and the action's own arguments: `free`: none; `remove-system-file`: `bundle_id`, `path`; `stop-daemon`: `bundle_id`, `label`; `disable-daemon`, `enable-daemon`: `label` | the root engine's `Result` as JSON |
| `read` | `read`, and `folder` for `list-folder` | the answer of 9.1 |
| `exit` | none | `ok`; the helper exits once the reply is sent and nothing runs |

Errors: `{"v":1,"ok":false,"code":...,"message":...}` with codes `bad-request`, `busy`,
`not-admin`, `no-person`, `older-than-before`, `no-access`, `unsigned`.

No request carries a user id, a pid, a home, a log path, an environment, a command or a free path.
The `path` of `remove-system-file` is the one argument the action already takes, and the root engine
accepts it only as exactly one entry of one of four folders, named by the id (part 5 section 4).

- One `act` or `read` at a time across all connections. A second gets `busy`.
- An `act` is not cancelled when the connection drops: the root engine finishes the action and
  writes its outcome line. A `read` is cancelled.
- The app waits up to 5 minutes for an `act` and 60 seconds for a `read`, then reports `no-answer`
  with "it may still have run; the administrator's log has the outcome".

### 10.1 Engine protocol (additive, `preen serve`)

| Message | Direction | Fields |
|---|---|---|
| request `helper_state` | app to engine | `state` (`ready` or `none`), `build` |
| event `root_call` | engine to app | `call`, `action`, its arguments, `dry_run`, and `confirm` (the words of 11.2) |
| request `root_reply` | app to engine | `call`, and either the helper's answer or `error` (`declined`, `no-helper`, `no-answer`, a helper code) |
| event `root_read` | engine to app | `call`, `read`, `folder` |
| request `root_read_reply` | app to engine | `call`, the answer or `error` |

- `hello` lists the capability `root-helper`.
- The plan accepts a `needs-admin` item only while the last `helper_state` was `ready`, and only
  with `confirmed: true` for that item. The executor sends `root_call` for it. An unknown `call` in a
  reply is ignored and logged to stderr.
- Free up: the `free` request gains `via: "helper"`. The engine measures before, writes the asked
  line, sends `root_call`, measures after, writes the outcome, and sends `free_done`.
- Startup: `startup_change` on a daemon row sends `root_call` for `disable-daemon` or
  `enable-daemon`.

## 11. Confirmations

### 11.1 Rules

- Every confirmation of the window stays as it is. `never-auto` items still need their own yes.
- In addition, the app shows its own confirmation before it sends any `act` that is not a dry run
  and is not `free`. The words come from the request's own fields, so an engine that misbehaved
  cannot make the app send a change the person did not see.
- `free`, dry runs and reads need no extra confirmation. Free up has none in the window today.
- The menu bar sends only `free` (menu bar design). Everything else opens the window.

### 11.2 Window texts

Settings, section "Administrator helper":

| State | Text | Buttons |
|---|---|---|
| `not-installed` | "Some work needs an administrator: emptying the file cache, moving files an app left in the system Library to your Trash, and switching launch daemons off or on. Preen can install a small helper for this. macOS asks you to allow it once and asks for an administrator password. After that Preen does not ask again. The helper does only these named actions, and each one that changes something asks you first." | Install Helper |
| `needs-approval` | "macOS is waiting for you to allow Preen's helper. In Login Items, under Allow in the Background, switch Preen on. macOS will ask for an administrator password." | Open Login Items Settings |
| `starting` | "Starting the helper." | none |
| `ready` | "The helper is on. It runs only while Preen needs it." | Remove Helper |
| `updating` | "Preen updated its helper to match this version." | none |
| `unsigned` | "This copy of Preen is not signed by its developer, so macOS will not run its helper. Use the sudo command shown next to each action instead." | none |
| `wrong-place` | "macOS starts the helper only for Preen in the Applications folder. Move Preen there and open it again." | Remove Helper (when registered) |
| `older-than-before` | "A newer Preen ran on this Mac before. The helper does not work with an older one. Install the newer version." | none |
| `no-answer` | "The helper did not answer. Remove it and install it again." | Remove Helper |

Confirmations before an `act`:

| Action | Title | Body | Button |
|---|---|---|---|
| `remove-system-file` | "Move this file to your Trash?" | "<path> was left by <app id>, which is no longer installed. Preen's helper will move it to your Trash as an administrator. It cannot be put back with Put Back; the log keeps where it came from." | Move to Trash |
| `stop-daemon` | "Stop this launch daemon?" | "<label> belongs to <app id>, which is no longer installed. It stops now and starts again at the next restart unless its file is removed." | Stop |
| `disable-daemon` | "Switch this launch daemon off?" | "<label> stops now and stays off after a restart, for every user of this Mac. You can switch it on again here." | Switch Off |
| `enable-daemon` | "Switch this launch daemon on?" | "<label> is switched on and started, for every user of this Mac." | Switch On |

Every confirmation has Cancel as the default button. Cancel sends `root_reply` with `declined`;
the engine ends the item as `skipped`, reason `declined`.

## 12. Build and signing

### 12.1 Layout

```
Preen.app/Contents/
  MacOS/Preen                                   the app (SwiftPM)
  MacOS/preen-helper                            the root helper (Go)
  Helpers/preen                                 the engine and command line (Go), unchanged
  Library/LaunchDaemons/dev.koushamad.preen.helper.plist
  Info.plist
```

The helper goes in `Contents/MacOS`, where Apple's tested guide puts it; one report says a daemon
in `Contents/Helpers` failed to register.

The launchd plist, kept in the repo as `app/Bundle/dev.koushamad.preen.helper.plist` (outside
`app/Sources`, so the source check is not involved):

| Key | Value |
|---|---|
| `Label` | `dev.koushamad.preen.helper` |
| `BundleProgram` | `Contents/MacOS/preen-helper` |
| `MachServices` | `dev.koushamad.preen.helper`: true |
| `AssociatedBundleIdentifiers` | `dev.koushamad.preen` |
| `RunAtLoad`, `KeepAlive` | absent: started only on demand |
| `ProcessType` | `Interactive` (the person is waiting for it) |

### 12.2 Build

- SwiftPM builds only the app. Nothing changes in `Package.swift`: the new Swift files are in
  `PreenKit` and `PreenUI`, and the frameworks (`ServiceManagement`, `XPC`, `Security`) are linked
  by their imports.
- The Makefile builds the helper like the engine: `core/cmd/preen-helper`, `CGO_ENABLED=1`, for
  arm64 and amd64, joined with `lipo`. The linker embeds an Info.plist into the binary
  (`-sectcreate __TEXT __info_plist`), generated by the Makefile with `CFBundleIdentifier`
  `dev.koushamad.preen.helper`, `CFBundleVersion` the build number, and `CFBundleShortVersionString`
  the `git describe` version.
- The app's Info.plist gets the same build number as `CFBundleVersion`.
- The Makefile copies the plist and the helper into place.

### 12.3 Signing

- A variable `SIGN_ID`, default `-` (ad hoc). `make app SIGN_ID="$PREEN_SIGN_ID"` signs with the
  Developer ID identity. The identity name and team id are never written in the repo or the
  documents; they come from the environment, filled from Vault or the keychain by the person who
  builds.
- Inner code first, each with its own identifier, hardened runtime and a secure timestamp:
  `Contents/Helpers/preen` as `dev.koushamad.preen.engine`, `Contents/MacOS/preen-helper` as
  `dev.koushamad.preen.helper`, then the app as `dev.koushamad.preen`. No `--deep` for signing
  (`--deep` stays for the verify). No entitlements: no sandbox, no exceptions.
- Ad hoc builds still work for everything but the helper (state `unsigned`).
- Notarization is part 8. The helper does not depend on it, but Gatekeeper's bundle protection,
  which stops other apps from changing a launched app, applies fully only to notarized apps
  (section 14, threat 5).

### 12.4 What the build checks (`check-bundle.sh`)

- The helper exists, is executable, has both architectures, and its embedded Info.plist has the
  identifier and a build number equal to the app's.
- The plist is valid and has exactly the keys of 12.1; `BundleProgram` names the helper; the Mach
  service equals the label; no `RunAtLoad`, no `KeepAlive`.
- `otool -L` of the helper lists no AppKit and no SwiftUI.
- When `SIGN_ID` is not ad hoc: each of the three has the hardened runtime flag, its own identifier,
  and the same team as the app; `codesign --verify --deep --strict` passes; the two requirement
  strings of section 13 are tried with `codesign --verify -R` against the binaries they should and
  should not accept (13.3).

### 12.5 The source check (`check-sources.sh`)

What it must allow, and where. Everything else stays refused.

| File | Allowed | Nothing else of |
|---|---|---|
| `PreenKit/HelperService.swift` | `import ServiceManagement`; `SMAppService.daemon(plistName:)` with the one constant `"dev.koushamad.preen.helper.plist"`; `.register()`; `.unregister(completionHandler:)`; `.status` | `SMAppService` |
| `PreenKit/HelperClient.swift` | `import XPC`; `xpc_connection_create_mach_service` with the one constant service name and `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`; `xpc_connection_set_peer_code_signing_requirement`; `xpc_connection_set_event_handler`, `resume`, `cancel`, `send_message_with_reply`; `xpc_dictionary_*` and `xpc_data_*`; `import Security` for `SecCodeCopySelf` and `SecCodeCopySigningInformation` | `xpc_`, `SecCode` |
| `PreenUI/LoginItemsSettings.swift` | the one call it has today | as today |
| `PreenKit/LoginLaunch.swift` | `SMAppService.mainApp` (menu bar design) | as stated there |

Added to the banned list for every file: `NSXPCConnection`, `NSXPCListener`,
`XPC_CONNECTION_MACH_SERVICE_LISTENER`, `xpc_connection_create(` (anonymous connections),
`xpc_connection_create_from_endpoint`, `SMAppService.agent`, `SMAppService.loginItem`,
`AuthorizationCreate`, `AuthorizationExecuteWithPrivileges`, `kSMRight`. `check-sources-test.sh`
gets a passing and a failing case for each rule.

## 13. Who may talk to whom

### 13.1 The helper checks the app

On the listener, before it resumes each new peer connection, the C file calls
`xpc_connection_set_peer_code_signing_requirement` with:

```
identifier "dev.koushamad.preen" and anchor apple generic
and certificate 1[field.1.2.840.113635.100.6.2.6]
and certificate leaf[field.1.2.840.113635.100.6.1.13]
and certificate leaf[subject.OU] = "<team>"
and info[CFBundleVersion] >= "<floor>"
```

- `<team>` is read at start from the helper's own signature (`SecCodeCopySelf`,
  `kSecCodeInfoTeamIdentifier`), so no team id is in the source. A helper with no team refuses to
  start listening and exits.
- The two certificate fields are those of a Developer ID application certificate. They keep out an
  Apple Development build of the same team, which can be debugged. This is why the shorter
  `xpc_connection_set_peer_team_identity_requirement` (macOS 14.4) is not used: its header says it
  also accepts development certificates.
- `<floor>` is the downgrade floor of 7.4.
- Apple's header: "All messages received on this connection will be checked ... For a listener
  connection, requests that do not satisfy the requirement are dropped." The check uses the
  sender's audit token for each message inside the system; Preen does no check of its own by pid.
- The person is `xpc_connection_get_euid` of the connection, "the EUID of the remote peer at the
  time the connection was made". The pid is used only in log lines, never to decide.

### 13.2 The app checks the helper

The app connects with `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`, so the name is looked up only in the
system's privileged bootstrap, where only root can register. It sets a requirement on its own
connection, built the same way from its own team:

```
identifier "dev.koushamad.preen.helper" and anchor apple generic
and certificate 1[field.1.2.840.113635.100.6.2.6]
and certificate leaf[field.1.2.840.113635.100.6.1.13]
and certificate leaf[subject.OU] = "<team>"
```

A reply from anything else is delivered as `XPC_ERROR_PEER_CODE_SIGNING_REQUIREMENT`; the app shows
`no-answer`. The build number is then checked by `hello` (7.3).

### 13.3 Proven without installing

`codesign --verify -R="<requirement>"` evaluates a requirement against a binary on disk, changing
nothing. The build runs both strings against: the signed app (helper string must accept), the
signed engine (must refuse: other identifier), an ad hoc copy of the app (must refuse), and the app
with a lower build number in a test copy (must refuse). This proves the strings, the field names and
the order of padded build numbers before anything is registered.

## 14. Threat model

| # | Threat | What stops it | What is left |
|---|---|---|---|
| 1 | A hostile process of any user connects to the helper | The system drops every message whose sender does not meet 13.1 | none known |
| 2 | A hostile process pretends to be the helper | The privileged bootstrap needs root to register a name; the app's requirement 13.2 | none known |
| 3 | A hostile process runs `Contents/Helpers/preen` (the engine) with its own arguments | The engine's identifier is not accepted by the helper; only the app is | none |
| 4 | A hostile process, as the person, swaps the engine inside the bundle, then the person opens Preen | The helper re-checks every request; the app's own confirmation names every change (11.1); `free` and reads are the only unconfirmed calls | The swap breaks the bundle's seal; the app does not yet check its engine's signature before starting it (open point 4). Worst case without a click: `purge` or a read |
| 5 | A hostile process, as the person, swaps `preen-helper` inside the bundle, so launchd runs it as root | launchd and Background Task Management check the code they start against what was approved (Apple: installation security comes from code signing validation of the embedded components). macOS 13's app bundle protection stops other apps changing a launched app | Neither is documented in detail; hand test T6 must show a swapped helper is refused. Until it passes, this threat is open. Bundle protection is weaker before notarization |
| 6 | The whole bundle is swapped for another app with Preen's id | Signed by another team: refused both ways | none |
| 7 | The whole bundle is swapped for an older signed Preen (downgrade), to use an old bug | The helper's root-only floor file; the floor in 13.1 | The first run of a new install has no floor yet; the floor protects from then on |
| 8 | A standard user on the same Mac uses an admin's approval | The helper serves only `admin` members (section 6) | none |
| 9 | The helper is left behind after Preen is deleted | The program is gone, so it cannot start; nothing listens | The record stays in Login Items until switched off |
| 10 | The helper is left behind after Preen is moved | The app refuses to use it from the wrong place | `BundleProgram` follows the move, so a moved Preen could still start it; the app does not connect until it is back |
| 11 | A request with odd fields, odd strings, a path outside the four folders | Strict decode (10); the root engine's own checks from scratch | none |
| 12 | Flooding | Size limit, one action at a time, `busy`; only the signed app can send | none |
| 13 | A hostile process with Accessibility permission clicks the app's confirmation | Outside Preen's reach | The person gave that process Accessibility |
| 14 | The helper loads something unexpected | Hardened runtime with library validation; no AppKit; no plug-ins; launchd gives it a fixed environment | none known |
| 15 | `sudo preen root` and the helper run at once | Each action's own checks and identity re-checks | The two are not serialised with each other (known gap 4) |

## 15. Tests

What can be tested without root and without touching the real Mac:

- The helper handler (`core/helper`), pure Go behind a `Peer` value: strict decoding (table and fuzz),
  every op and action, the field sets, `busy`, `not-admin`, `no-person`, `older-than-before`, the
  floor file on the fake system root (create, raise, never lower, refuse a link), `exit`, idle exit
  with a fake clock. The root engine's existing test seams carry the actions; nothing runs
  `launchctl` or `purge`.
- The root engine changes: the `helper` person source, the admin check behind a seam, the log place,
  and the three read actions on the fake system root with links, other devices, unreadable
  entries and every bound.
- The requirement builder: goldens for both strings from a fake team and floor.
- Build: `otool -L` has no AppKit; `go list -deps ./cmd/preen-helper` has no `trash` recycle package
  and no `serve`; `check-bundle.sh` on an ad hoc build; with a signed build, 13.3.
- Engine relay: protocol goldens for `helper_state`, `root_call`, `root_reply`, `root_read`; the
  executor's person lines (asked before the call, outcome after; no call when the asked line fails);
  `declined`, `no-helper`, `no-answer`; the person-side look after a move.
- App: `HelperState` from every combination of signature, place, `status`, `hello` and errors; the
  re-register order (unregister, wait, register); the confirmation words from requests; the client
  against a fake transport. `check-sources-test.sh` for every new rule.
- The C listener and the real XPC path cannot be run in tests. They are built in every `make
  build`, and compiled with a test tag that replaces them with an in-process pipe.

## 16. Hand tests that need the owner

Each installs or changes something on the reference Mac. Each needs Kousha's yes, every time.
Until run, the feature is "built, not run".

| # | Test | Command or steps | Pass |
|---|---|---|---|
| T1 | Install | Signed build in `/Applications`; Settings, Install Helper; allow in Login Items | State `ready`; `sudo launchctl print system/dev.koushamad.preen.helper` shows it; the notification text noted for the design |
| T2 | Hello and access | Settings shows both Full Disk Access lines | Matches what System Settings shows |
| T3 | Free up through the helper | Memory, Free up | `free_done` with before and after; both logs have asked and outcome |
| T4 | Dry runs | Startup daemon row and a leftover, dry run | Steps listed, nothing changed |
| T5 | A real move | A throwaway launch agent plist planted by the owner with `sudo` in `/Library/LaunchAgents`, named by a test id, naming a program that does not exist, not loaded (a support folder would be refused by the 30-day rule); then removed through the window | In the person's Trash, owned by the person; four log lines |
| T6 | Swapped helper | Copy of the app; replace `preen-helper` with an ad hoc signed program that only writes a line to its own log; open | launchd refuses to start it, or the app shows `no-answer`; the line is never written |
| T7 | Rogue client | A small ad hoc signed tool connects to the Mach service and sends `hello` | No reply; the helper's log shows nothing done |
| T8 | Update | Install build N+1 over N | `updating`, then `ready`, without a new approval |
| T9 | Downgrade | Install build N-1 over N | `older-than-before`; nothing runs |
| T10 | Moved | Move Preen to the Desktop and open | `wrong-place`; nothing sent |
| T11 | Remove | Remove Helper | `not-installed`; the service gone from `launchctl print system` |
| T12 | Not an admin | A standard test account opens Preen | `not-admin` for every action |
| T13 | Idle | Close the window, wait 20 seconds | No `preen-helper` process |

## 17. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| How root is obtained | A privileged helper installed after an administrator password prompt | A helper installed once with macOS's approval and a password | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| When it runs | Idle unless needed; ends when the app quits | Started on demand; ends 10 seconds after the last connection | same |
| What it does | System files, maintenance scripts, App Store and system-process apps, malware | Only the five typed actions and three reads; never an app bundle | same |
| How to remove it | An action in the app's menu | Remove Helper in Settings | same |
| Full Disk Access | Asked for the app | Asked for the app; for the helper only if macOS does not pass it on, measured | https://macpaw.com/support/cleanmymac/knowledgebase/full-disk-access |

These rows move into foundation section 17 when the helper is built.

## 18. Known gaps

1. System caches and logs are listed with sizes but cannot be removed. Removing them needs its own
   design: which entries are safe, which owners must be quit, delete or Trash.
2. Time Machine snapshots, DNS, Spotlight and Launch Services (foundation appendix, part 5) are not
   actions yet.
3. A deleted Preen leaves its record in Login Items.
4. `sudo preen root` and the helper are not serialised with each other.
5. The app does not check its engine's signature before starting it.
6. Before notarization (part 8), bundle protection may not cover Preen.
7. The approval text and the Login Items page on macOS 27 are known only from macOS 15 sources until
   T1.

## 19. Open points

1. T6 decides threat 5. If launchd starts a swapped helper, the design must change before any real
   use: for example the helper checks its own executable on disk against its requirement at start
   and refuses to serve when it does not match. Asked of the owner: run T6 first, before T3 to T5.
2. Admin only (section 6). This is stricter than CleanMyMac, which documents nothing about standard
   users. Recommendation: keep.
3. The requirement language's `>=` on `info[CFBundleVersion]` must be proven by 13.3. If it compares
   in a way that breaks with padded numbers, the floor moves into `hello` only (the helper compares)
   and the requirement drops the clause.
4. Should the app check `Contents/Helpers/preen` against its requirement before starting it (gap
   5)? It narrows threat 4 but cannot close it (time of check). Recommendation: yes, cheap.
5. Should destructive actions also need Touch ID or the password each time (Authorization Services)?
   The owner asked for no password after setup. Recommendation: no; the app's own confirmation is
   the yes.

## 20. Sources

Checked on 2026-11-15. Apple's headers were read from the SDK of Xcode on the reference Mac
(macOS 27.2.1), which is the most current text available here.

- `SMAppService.h` (ServiceManagement): daemon plists must be in `Contents/Library/LaunchDaemons`;
  `BundleProgram` "allows apps to support a user relocating the app bundle"; "it is recommended that
  the application bundle live in /Applications"; re-register after the plist or executable changes,
  and unregister first; unregister kills a running service.
- https://developer.apple.com/documentation/servicemanagement/smappservice and its `register()` and
  `Status` pages: a daemon is not bootstrapped until an admin approves it; the four status values.
- `xpc/connection.h`: `xpc_connection_set_peer_code_signing_requirement` (macOS 12), messages that
  fail are dropped on a listener; `xpc_connection_set_peer_team_identity_requirement` (macOS 14.4)
  also accepts development certificates; `xpc_connection_get_euid` is the peer's user at connect;
  `xpc_connection_get_pid` can go stale; `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`.
- https://developer.apple.com/forums/thread/802443 (Apple DTS): tested layout, helper in
  `Contents/MacOS`, the Background Items notification, approval with a password.
- https://developer.apple.com/forums/thread/773573 (Apple DTS): rely on the requirement call; a
  check made by hand is open to time-of-check problems.
- https://developer.apple.com/forums/thread/756510 (Apple DTS): a daemon installed by `SMAppService`
  has the app as its responsible code.
- https://developer.apple.com/forums/thread/853725 (Apple DTS): TCC's tracing from a daemon to its
  app is "rather limited", even with `SMAppService`.
- https://developer.apple.com/forums/thread/708765 (Apple DTS): do not run GUI code as root.

## Rulings on the open points

The lead settled the open points on 2026-11-15:

1. Hand test T6 (a changed helper inside the bundle) runs before any real use of the helper.
2. The helper serves administrators only.
3. The version clause is proven with `codesign --verify -R` first; if it does not work, the floor
   check moves into the helper's `hello` reply.
4. The app checks its engine's signature before starting it.
5. No Touch ID or password for each action after the one-time approval.
6. Empty Trash is not a root action and stays out.
7. The owner asked for a Preen that always has root. He was told on 2026-11-15 that the window does
   not run as root and that the helper gives root for named actions only.
