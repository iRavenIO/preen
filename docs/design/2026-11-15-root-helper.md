# Root helper design

Date: 2026-11-15 (revised the same day for full root reach)
Status: design, nothing built
Builds on: [foundation](2026-11-11-foundation.md) sections 4 to 7, 9 and 12,
[part 4](2026-11-14-part4-applications.md) section 6, [part 5](2026-11-14-part5-root.md) sections 4
to 7, [part 6 memory](2026-11-14-part6-memory.md), [part 6 startup](2026-11-15-part6-startup.md),
[overview](2026-11-15-overview.md), [permanent delete](2026-11-15-permanent-delete.md),
[uninstall and permissions](2026-11-15-uninstall-and-permissions.md) section 5.1
Research: `docs/research/part5-root-helper.md` (local, not in git), and the sources in section 21
Replaces: part 5 section 6 steps 2 and 3. Step 2 (one password dialog per action) is dropped.
Changes: part 5's rule "a bundle is never moved by root" (section 6.5)

## 1. Goal

The owner's rule (project rules, 2026-11-15): Preen has full root reach. Once an administrator
approved the helper, Preen can scan and clean everything on the Mac that macOS lets root touch,
without a password each time. The helper is a root copy of the engine with the same checks, plans,
confirmations and records, never a channel that runs a command or a path a client hands it. The
window itself does not run as root. Later parts build on this helper to watch files and hold back
harmful ones (section 18).

So the helper is not a list of five actions. It is the engine, run by launchd as root, for the places
the person's engine cannot read or change:

- system caches and logs;
- apps owned by root, and what apps left under `/Library`;
- launch daemons and agents for all users: stop, switch off, switch on, remove when the app is gone;
- privileged helper tools of removed apps;
- the system's privacy database, read only.

The window stays a normal app. A graphical app as root is unsafe (every library, dialog and plug-in
would run with full rights) and Apple advises against it. Root does not get past macOS privacy
protection: the helper needs Full Disk Access too (section 8).

## 2. What exists

- `preen root <action>` under `sudo` (`core/root`, `core/cmd/preen/root.go`): five typed actions with
  dry runs, the gate, evidence rules, asked and outcome lines in root's log, and the hand-over of a
  moved item to the person by its handle.
- The person's engine, `preen serve`, child of the app: catalogue, scanner, plan, executor, records,
  sessions, the Overview's one plan with one button and one confirmation.
- Items under `/Library` are listed `needs-admin` and refused; the window shows the `sudo` line.
- `make app` signs ad hoc; the installed copy was signed by hand with the Developer ID identity,
  hardened runtime, not notarized.
- `check-sources.sh` allows one service management call, in one file.
- `core/root` links AppKit through `core/trash` (Finder recycle) and `core/memory` (quit).

## 3. Decisions

| Question | Decision | Why |
|---|---|---|
| How root is reached | `SMAppService.daemon`, plist in the bundle, approved once in Login Items | Apple's supported way since macOS 13; the blessed helper is deprecated |
| What runs as root | `preen-helper`: the engine's catalogue, scanner, plan, executor and records, built as a separate Go program without the protocol server, the command line or AppKit | One copy of every rule; launchd starts the exact signed program |
| Transport | XPC Mach service in the privileged bootstrap, C API on both sides | The system checks the peer's signature on every message |
| Who talks to the helper | The app's main executable only | The engine and command line can be run by anyone with any arguments |
| Who leads a session | The person's engine. It owns the session the window sees and the one plan; root's part is a linked session of the root engine (section 5) | One plan, one confirmation, one report for the person |
| Who decides what root may touch | The catalogue (entries marked `scope: root`) and, separately, a root allow-list in code. Both must allow a path | A bug in one list alone cannot reach a new place |
| Removal as root | Always a move into the person's Trash, given to the person. Never a delete. Preen's own Restore puts it back | Owner's rule: permanent delete never as root |
| Who it serves | User id 501 or more, in the `admin` group | The same people `sudo` serves |
| Other users' data | Not cleaned, not listed by name. A note gives the total per account (section 9.3) | Section 9.3 |
| When it runs | On demand; exits 10 seconds after the last connection | Nothing runs as root while nobody needs it |
| Where the app must live | `/Applications/Preen.app` | Apple's advice for daemons; a fixed place makes "moved" easy to tell |

## 4. The program that runs as root

| Option | Verdict |
|---|---|
| A. Go `preen-helper`: the engine packages without `serve`, `cmd/preen` and AppKit, plus a small C file for the XPC listener (chosen) | One copy of the rules; launchd starts the signed binary it recorded; own identifier; the build can prove what it links |
| B. A Swift daemon that starts `preen` as root per request | Root would start a file in a folder the person can write; a signature check before the start leaves a gap |
| C. Go on a Unix socket with a hand-made check of the peer | Apple's engineer warns hand-made checks are open to time-of-check problems |
| D. `preen` itself in a daemon mode | Carries the command line and AppKit into root; same identifier as a tool anyone can run |

The helper links `catalogue`, `scanner`, `plan`, `executor`, `records`, `paths`, `fsx`, `apps`,
`startup`, `launchd`, `memory` (figures and `purge` only), `procs`, `root` and a new `helper`
package. It does not link `serve`, `cmd/preen`, the Finder recycle bridge or the quit call. The C
file only receives a message, copies its bytes, calls one Go function and sends what Go returns.

## 5. Two engines, one session for the person

### 5.1 Who owns what

- Every catalogue entry has a scope: `person` (today's entries, paths under `~`) or `root` (new,
  paths under the root allow-list, section 6.2). The load checks refuse an entry that mixes them.
- The person's engine scans only `person` entries; the root engine only `root` entries. A path
  belongs to exactly one rule (foundation section 5), and since `person` paths are inside the home
  and `root` paths are outside every home (section 6.2), a path also belongs to exactly one engine.
- Startup rows: the person's engine keeps the person's agents and app services; the root engine owns
  the rows of `/Library/LaunchDaemons` and `/Library/LaunchAgents`.

### 5.2 Scan

1. The window sends `scan` to the person's engine, as today. The session id `S` is the person's.
2. If the helper is `ready` and a scanned module has `root` entries, the person's engine sends
   event `root_call` with op `scan` and the module ids only. The app relays it.
3. The root engine starts its own session `R`, scans, and streams its items. The app passes each
   message back to the person's engine (`root_event`).
4. The person's engine adds root items to `S` under ids it makes (`r1`, `r2`, ...), keeps the map
   from its id to `R`'s item id, and sends them to the window as normal `item` events with
   `by: "administrator"`. Groups and totals add up across both.
5. `scan_done` of `S` waits for `R`'s end, or for its failure, which becomes a note ("the system
   places could not be scanned: <reason>") and leaves the person's part usable.
6. Without a ready helper, `root` groups show the state `needs-helper` with the way to set it up,
   the way `no-access` shows the way to grant access. Nothing is hidden.
7. A cancel of `S` is relayed as a cancel of `R`.

### 5.3 Plan and confirmation

1. The window sends one `plan` with ids of `S` and the yeses, as today.
2. The person's engine splits them. Its own items make its plan `P`. For the root ids it sends
   `root_call` op `plan` with `R`, the mapped item ids and their yeses.
3. The root engine makes its plan `Q` from `R` with every check of the plan, then runs a dry run of
   `Q` at once: every check of the executor, nothing changed. It returns `Q`'s id, its accepted and
   refused items, the dry run's lines, its totals, and its expiry.
4. The person's engine returns one `plan_ready` for `P` that holds `Q`: one plan id for the window,
   accepted and refused items of both, totals of both, and the root dry run's lines.
5. The window's one confirmation names the administrator items apart ("As administrator: <n> items,
   <size>. They go to your Trash; Preen can restore them"), with the dry run's lines under a
   disclosure, and every count and question the modules already ask (`never-auto` yeses, Trash
   emptying, uninstalls). One button.

### 5.4 Run

- `execute P` runs in this order: the person's items that are not app bundles; the person's app
  bundles; then `Q`. Within `Q`: root-owned bundles, then launch daemons stopped, then system files,
  caches and logs. This keeps part 4's "parts before the bundle" and part 5's "files under `/Library`
  only once the app is gone" true across both engines: the root engine looks up the app fresh when
  `Q` runs, after the bundle moved.
- The person's engine writes the asked line for `P`, and an asked line for `Q` before it sends
  `root_call` op `execute` with `Q` and `dry_run`.
- The root engine streams one `result` per item, then `run_done`. The person's engine maps the ids
  back and sends them to the window as normal `result` events with `by: "administrator"`.
- One `run_done` for the window, with totals of both, the free space before (measured before the
  first item) and after (after the last), and an `error` when either part failed.

### 5.5 Expiry, run once and re-checks across the two

- `Q` follows every rule a plan has: made only from a finished `R`, within 15 minutes of `R`'s end,
  runs once, one run at a time in the root engine. The root engine enforces this itself; it trusts
  no clock or flag of the person's engine.
- `P` expires at the earlier of its own expiry and `Q`'s. A `P` that has expired is refused whole.
- `P` runs once. If `Q` is refused at `execute` (expired, used, unknown, helper gone), its items end
  as `skipped` with that reason, and the person's part still reports what it did.
- Every item is re-checked right before it is acted on by the engine that scanned it: identity
  (device, inode, type, creation time), the ignore lists, owners running, protected paths. Root's
  items are also checked against the dry run of `Q`: an item whose checks now say something other
  than the dry run said is `skipped`, `changed`.

### 5.6 Records

- The root engine writes its own asked and outcome lines in root's log, one pair per item, as the
  person's executor does. It never writes in the person's home.
- The person's engine writes, in the person's log, the asked line of `Q`, then one line per root item
  with `by: "administrator"` and the root log's line id, then the outcome of `Q`.
- `preen log` shows both kinds; the window's Done screen shows one list. The administrator's log
  keeps the full detail.

## 6. The root engine

### 6.1 The person, the log, the program

- The person is the peer's effective user id from the XPC connection (`xpc_connection_get_euid`),
  taken by the C file, never from a message. `SUDO_UID` is read only under `sudo`. The existing rules
  stay: user id 501 or more, home directly under `/Users`, owned by that user. New: the person is in
  the `admin` group.
- The home the root engine uses for the person's Trash comes from the user database, never from a
  request or `HOME`.
- Root's log is the one `sudo preen root` uses, in root's home as the user database names it.
- The program refuses to run unless launchd started it as root (parent pid 1, effective user 0). It
  sets umask 077 and starts with a fixed, empty environment.

### 6.2 The root allow-list

A list in Go code, apart from the catalogue. A root entry's path, and every item path the root
engine acts on, must sit inside one of these places. Each has its own depth and its own kinds.

| Place | What may be acted on | Read only |
|---|---|---|
| `/Library/Caches` | one entry directly inside | |
| `/Library/Logs`, `/Library/Logs/DiagnosticReports` | one entry directly inside | |
| `/private/var/log` | one file directly inside, not the folders of the system's logging (`asl`, `DiagnosticMessages`) | |
| `/Applications` | one app bundle directly inside, or one level down in a folder | |
| `/Library/LaunchDaemons`, `/Library/LaunchAgents` | one plist, by part 5's and startup's rules | |
| `/Library/PrivilegedHelperTools` | one entry, by part 5's rules | |
| `/Library/Application Support` | one entry named by an app's id, by part 5's rules | |
| `/Library/Application Support/com.apple.TCC/TCC.db` | | yes, through the privacy reader only |
| `/private/var/db/receipts` | | yes, to tie installed files to packages |

Nothing else, and no place inside any home. A path that is not inside the list is refused as
`not-allowed` by the plan and again by the executor, whatever the catalogue says.

### 6.3 Root protected list

Never touched, never offered, also if a catalogue entry or a bug names them:

- anything with the system's `restricted` flag (protected by System Integrity Protection), checked on
  the entry and on every folder above it; on the reference Mac `/System` and `/usr/bin` carry it;
- the sealed system volume and its firmlinked folders: `/System`, `/usr` (except `/usr/local`),
  `/bin`, `/sbin`, `/private/var/db` (except the read-only receipts), `/Library/Apple`;
- `/Library/Keychains`, `/Library/Security`, `/Library/Preferences`, `/Library/Managed Preferences`,
  `/private/etc`, `/private/var/vm`, `/private/var/protected`, `/private/var/folders`;
- `/Library/Extensions`, `/Library/SystemExtensions`, `/Library/Filesystems`, `/Library/StagedExtensions`;
- `/Users` and every home, `/Users/Shared`;
- every other volume, and the backing store of Time Machine.
- `/private` as a whole, except `/private/var/log` (the allow-list's log place) and
  `/private/var/db/receipts` (read only): this covers root's home `/private/var/root`, where root's log
  and the helper's floor file live, and everything else under `/private/var`.
- `/private/var/root` and `/var/root`: root's home, named on its own so a change to the row above cannot
  open it.
- `/etc`, `/var` and `/tmp`: the links macOS keeps to `/private`, whole, with no exception (so
  `/var/log/x` is refused; the allow-list names `/private/var/log` only).
- `/cores`, `/Network`, `/net`, `/home`: mount points and crash-dump folder that are not Preen's to touch.
- `/Applications/Preen.app`: Preen's own app.
- Every entry of `/Library/Application Support` whose name begins with `dev.koushamad.preen`: Preen's own
  folders (the app's bundle id). The helper's floor file and root's log are under `/var/root`, already
  protected above.

The list is engine data with a test, as the person's protected lists are; the test holds the whole list,
so a row added or removed in code fails until the design and the test say so.

A place of the allow-list is never made protected by a row inside it (`/Applications` holds
`/Applications/Preen.app`); the row protects its own entry.

On disk, the root checker also refuses, for an item it would act on: a file with a link count above 1
(a link made by another user in a shared folder such as `/Library/Caches` would otherwise get a system
file handed over), and an item or a folder between its place and it on another device than the place.

### 6.4 What the catalogue must say

- `scope: root` on every root entry; load checks refuse a root entry whose path is not inside the
  allow-list or touches the protected list, or that uses `~`.
- A root entry names the owners it expects (`root`, a system user, or `any`), and the scanner marks an
  entry with another owner `blocked: owner-unexpected`. `any` means root, the system accounts (user ids
  below 500) and the person the engine acts for, never another person's account (501 or more). The load
  takes every named owner from the user database and refuses one that is not there or is not a system
  account; the scan checks each item's owner against the same meaning.
- The person's engine never sees a root entry: the catalogue's `Entries`, `Module`, `Entry` and `Claim`
  return person entries only, `RootEntries` and `RootEntry` return the root ones, and the person's
  scanner refuses an absolute pattern.
- A root entry may not use `remove: delete`. Every root removal is `trash` (6.5).
- Risk: system caches are `safe` and system logs `safe`, as CleanMyMac lists them, but no root item
  is preselected in this version (open point 2). Root-owned app bundles, launch items, helper tools
  and support folders keep their part 4 and part 5 risks.

### 6.5 The Trash for root-owned items

- The root executor never calls the Trash API (as root it would fill root's Trash) and never
  deletes. It renames the item into the person's `~/.Trash` on the same volume, through the handle of
  its folder, with no link anywhere, and checks identity before and after. Not the same volume: the
  item fails (`other-volume`). This is part 5's mover, for every root item.
- After the move it gives the item to the person by its handle (part 5's hand-over), so the person
  can look at it and empty the Trash without a password.
- Before the move it records in root's log the item's place, owner, group and mode, and those of each
  entry inside it up to a bound (100,000 entries; beyond it the record says so).
- Put back: the Finder's Put Back does not know these items. Preen's Done screen and `preen log`
  offer Restore for each: root action `restore` names the root log line, never a path. The root
  engine renames the entry back if its identity still matches, the original place is free and its
  folder is the recorded one, then gives back the recorded owners and modes. Restore is offered
  until the person empties the Trash.
- App bundles owned by root move this way when the helper is `ready`. This changes part 5's rule "a
  bundle is never moved by root". What stays: every check of part 4 section 6; an app with a system
  extension is still refused (the Finder's prompt for extensions is not shown on this path); never
  deleted. Without the helper, the Finder route of part 5 section 3 stays. Whether the helper also
  needs App Management for this is hand test T9.

### 6.6 What root never does

- Delete permanently. A permanent run (`--delete-permanently`) never reaches the root engine; root
  items in it go to the Trash, as the permanent delete design's list says for system files.
- Start any program except `launchctl` (fixed forms), `purge`, and `tccutil reset <service> <id>`
  (only as a step of an uninstall, with a service from the fixed list of the uninstall design and an
  id that passes `CheckID`; open point 6). Each by absolute path, fixed environment, no shell, a
  timeout.
- Touch a path from a request. Requests carry session, plan, snapshot and item ids only.

## 7. Lifecycle

### 7.1 States the app shows

| State | How the app knows | What the person sees |
|---|---|---|
| `unsigned` | The app's own signature has no team (ad hoc build) | Helper cannot be used; the `sudo` line stays |
| `wrong-place` | The app does not run from `/Applications/Preen.app`, or runs translocated | "Move Preen to Applications" |
| `not-installed` | `status` is `notRegistered` or `notFound` | Install button |
| `needs-approval` | `status` is `requiresApproval` | Steps and a button to Login Items |
| `starting` | `status` is `enabled`, no answer yet | A spinner, at most 10 seconds |
| `ready` | `enabled`, and `hello` answered with the same build | Root groups are scanned; root items can be cleaned |
| `updating` | `enabled`, `hello` answered with another build or another bundle path | Re-registered by itself (7.3) |
| `older-than-before` | The helper refuses: this build is older than one that ran before | "Install the newer Preen" |
| `no-answer` | `enabled`, but no answer in 10 seconds, twice | Remove and install again |

Every state but `ready` keeps root groups listed as `needs-helper` and the `sudo` line where one
exists.

### 7.2 Install

1. The person presses Install Helper in Settings, or Set Up on a `needs-helper` group, which opens
   Settings. Never at first launch, never by itself.
2. The app checks `wrong-place` and `unsigned` first.
3. `SMAppService.daemon(plistName: "dev.koushamad.preen.helper.plist").register()`. The first call
   fails with "needs approval" and macOS shows its Background Items notification. The app shows the
   `needs-approval` steps and opens Login Items when the person presses the button.
4. The person switches Preen on and gives an administrator password to macOS. Preen never sees it.
5. When the app comes to the front it reads `status` again, then sends `hello`.

### 7.3 Update and version match

- Each build has a build number: the commit count, padded to 8 digits. It is `CFBundleVersion` of the
  app and of the helper's embedded Info.plist.
- At every connect the app sends `hello`; the helper answers with its build, protocol version and the
  path of the bundle it runs from. Same build and path: `ready`. Otherwise the app calls `unregister`
  with its completion handler, waits, then `register` on the main queue (Apple's header: re-register
  after the executable changes, unregister first). Approval is kept. Still different: `no-answer`.

### 7.4 Downgrade floor

- The helper keeps the highest build it has run in a root-only file,
  `/var/root/Library/Application Support/preen/helper-floor` (0600, opened by handle, no link), and
  only raises it.
- A helper below the floor refuses everything but `hello` (`older-than-before`). The floor is also a
  clause of the requirement on the app (section 13).
- Going back on purpose is an administrator's act: `sudo preen root forget-helper-floor`, which the
  helper itself refuses.

### 7.5 Remove

- Settings, Remove Helper, with a confirmation: "Remove Preen's helper? System caches, system logs
  and the files apps left in the system Library will no longer be scanned or cleaned until you
  install it again." It calls `unregister`; a running helper is killed.
- Root's log and the floor file stay: an administrator's record of a few kilobytes.

### 7.6 The app is moved or deleted

- Moved out of `/Applications`: `wrong-place`; the app does not connect, says "Move Preen back to
  Applications" and offers Remove Helper. `BundleProgram` follows a moved bundle (Apple's header), so
  the helper itself could still start; Preen does not rely on a place it did not check.
- Two copies: only the one in `/Applications` registers.
- Deleted: the program is gone, so launchd cannot start the helper; the Login Items record stays
  until the person switches it off (known gap 3).

## 8. Privacy protection (TCC)

| Who | Needs | For |
|---|---|---|
| Preen.app | Full Disk Access | as today; covers its engine child |
| preen-helper | Full Disk Access, unless the app's grant covers it | moving into the person's `~/.Trash`; reading the privacy database; the `/Library/Caches` entries that answer "Operation not permitted" |
| preen-helper | App Management, perhaps | moving a root-owned app bundle (T9 decides) |
| Neither | anything for `purge`, `launchctl`, `/Library/LaunchDaemons`, `/Library/PrivilegedHelperTools`, `/Library/Logs`, `/private/var/log` | |

Apple's engineer says a daemon installed by `SMAppService` has the app as its responsible code, and
in a later thread that this tracing is "rather limited". So Preen measures:

- `hello` carries `access`: whether the helper could open the person's `~/.Trash` and
  `/Library/Application Support/com.apple.TCC` as folders. It reads nothing inside them.
- Settings shows "Preen: Full Disk Access on/off" and "Helper: Full Disk Access on/off/unknown".
- When the app has it and the helper does not: "macOS did not pass Preen's access on to its helper.
  Open Full Disk Access, press +, press Command-Shift-G, paste the path below, and choose
  preen-helper." The path `/Applications/Preen.app/Contents/MacOS/preen-helper` has Copy; Open uses the
  app's one Full Disk Access link. After a grant the app sends `exit` so the helper restarts with it.
- Without access the root engine refuses moves into the Trash before anything moves (`no-access`),
  and its scan reports the entries it could not open.

## 9. What the root reach covers

### 9.1 Modules and places

| Module | Root's part | Removal |
|---|---|---|
| Cleanup | groups "System caches" (`/Library/Caches`), "System logs" (`/Library/Logs`, `/private/var/log`), "System crash reports" (`/Library/Logs/DiagnosticReports`) | to the person's Trash, Restore offered |
| Applications | root-owned bundles in `/Applications`; files under the four folders of part 5; full sizes for them | bundles and files to the person's Trash |
| Startup | rows of `/Library/LaunchDaemons` and `/Library/LaunchAgents` with their running state | stop, switch off, switch on; remove when the app is gone (part 5 and startup 5.5 rules) |
| Memory | processes of root and system users, without Quit; Free up (`purge`) | none |
| Uninstall and permissions | reading the system privacy database; resetting an app's system permissions with `tccutil` if the uninstall design's H3 shows it needs root | none removed |

Each module's own design keeps its risks, owners and refusals; root changes who can reach the place,
not the rule.

### 9.2 Reading the privacy database

Read only, as the uninstall design section 5.1 says: opened through its folder's handle with no link,
size capped, read with SQLite in read-only, immutable mode, the schema version checked against a
tested list, never written. Only rows for the apps the person's scan asked about leave the helper.

### 9.3 Other users' data: the default

Proposed default: not cleaned, and not listed item by item. The scan adds one note per other account:
"<account> has <size> in its Trash and caches. It can be cleaned when that person runs Preen."

Why:

- Emptying another account's Trash is a permanent delete, which root never does.
- Moving another person's caches into the administrator's Trash would put their files in someone
  else's hands, and their names can say private things.
- Each account holder can run Preen and clean their own caches without root.
- CleanMyMac's documentation does not say it cleans other accounts' files; its "deleted users" item
  is for accounts already removed, which is out of scope here.

If the owner wants more later: an opt-in in Settings, per account, that offers that account's caches
as `review` items moved into that account's own Trash and given to that account, never preselected.
Not in this version (open point 3).

## 10. Protocol between the app and the helper

One XPC dictionary per message, key `json` with UTF-8 bytes. Requests expect one reply; a long
request also sends events on the connection before its reply. JSON is strict: unknown fields,
missing fields, wrong types, a string over 1,024 bytes, a NUL byte, more than 2,000 ids, or a
message over 64 KiB is `bad-request`, and nothing runs.

| `op` | Fields | Reply and events |
|---|---|---|
| `hello` | none | `protocol`, `build`, `bundle`, `floor`, `person` (`uid`, `admin`), `access` |
| `scan` | `modules` (ids from the catalogue) | events `item`, `group`, `progress`; reply `scan_done` with session `R` |
| `cancel` | `session` or `run` | `ok` |
| `plan` | `session`, `items`, `confirmed` (per id) | `plan_ready` with `Q`, accepted, refused, the dry run's lines, totals, `expires` |
| `execute` | `plan`, `dry_run` (required) | events `result`; reply `run_done` |
| `startup` | none | the root snapshot's rows |
| `startup_change` | `snapshot`, `row`, `action`, `dry_run` | the result |
| `restore` | `record` (a root log line id) | the result |
| `free` | none | before and after, as `free_done` |
| `read` | `read`: `processes`, `daemon-states`, `privacy-system` (with `apps`: bundle ids that pass `CheckID`) | the rows |
| `exit` | none | `ok`; the helper exits after it |

Error codes: `bad-request`, `busy`, `not-admin`, `no-person`, `older-than-before`, `no-access`,
`unsigned`, `unknown-session`, `unknown-plan`, `plan-expired`, `plan-used`, `too-large`.

- No request carries a path, a command, an argument list, a user id, a pid, a home, a log place or an
  environment. Ids are opaque, made by the root engine, valid only in the session or snapshot that
  made them, and only for the person whose connection made it.
- One scan or run at a time across all connections; a second gets `busy`. Reads wait.
- A run is not stopped when the connection drops: the current item finishes, and the rest stop as for
  a closed stdin today (foundation section 6). A scan is cancelled.
- The app waits up to 10 minutes for a run's reply and 2 minutes for a scan's silence.
- The `sudo preen root` actions stay for the command line under `sudo`; the helper does not accept
  them. The command line also gets `sudo preen root scan` and `sudo preen root clean`, the same engine
  as the helper with the same selectors as `preen clean`, dry run unless `--apply`.

### 10.1 Engine protocol (additive, `preen serve`)

| Message | Direction | Fields |
|---|---|---|
| request `helper_state` | app to engine | `state` (`ready` or `none`), `build` |
| event `root_call` | engine to app | `call`, `op` and the op's fields as in section 10 |
| request `root_event` | app to engine | `call`, one event from the helper |
| request `root_reply` | app to engine | `call`, the helper's reply or `error` (`no-helper`, `no-answer`, a helper code) |

`hello` lists the capability `root-helper`. Free up, startup changes on root rows, restores and the
privacy reads go the same way.

## 11. Confirmations and the size of a root plan

- Root items are confirmed in the same confirmation as the rest of the plan (5.3), with the root
  dry run's lines. No second dialog: the person sees one plan.
- Every rule of the modules stays: `never-auto` yeses per item, uninstall's names, the Trash count.
- A root plan holds at most 300 items and at most 64 GB. Beyond either, the root engine refuses the
  plan (`too-large`) and the window says "Select fewer system items: one clean can move at most 300
  items or 64 GB as administrator." This bounds what one wrong rule can move in one click.
- The window confirms with the dry run in hand; it never sends `execute` for a `Q` whose dry run it
  did not show.
- Without developer mode a window clean is real after its confirmation, as the project rules say;
  the dry run inside the plan is not the Dry run switch.

Window texts:

| Place | Text |
|---|---|
| Settings, `not-installed` | "Some of the Mac's files belong to the system: its caches and logs, apps installed for all users, and what removed apps left behind. Preen can scan and clean them with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password. After that Preen does not ask again. Every clean still shows you what it will do first, and everything it moves goes to your Trash." Button: Install Helper |
| Settings, `needs-approval` | "macOS is waiting for you to allow Preen's helper. In Login Items, under Allow in the Background, switch Preen on. macOS will ask for an administrator password." Button: Open Login Items Settings |
| Settings, `ready` | "The helper is on. It runs only while Preen needs it." Button: Remove Helper |
| Settings, `updating` | "Preen updated its helper to match this version." |
| Settings, `unsigned` | "This copy of Preen is not signed by its developer, so macOS will not run its helper." |
| Settings, `wrong-place` | "macOS starts the helper only for Preen in the Applications folder. Move Preen there and open it again." |
| Settings, `older-than-before` | "A newer Preen ran on this Mac before. The helper does not work with an older one. Install the newer version." |
| A `needs-helper` group | "These are system files. Preen needs its helper to scan them." Button: Set Up |
| Confirmation, root part | "As administrator: <n> items, <size>. They go to your Trash. Preen can restore them; the Finder's Put Back cannot." Disclosure: "What will happen" with the dry run's lines |
| Too large | "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator." |
| Restore | "Put <name> back in <folder>?" Button: Restore |

## 12. Build and signing

### 12.1 Layout

```
Preen.app/Contents/
  MacOS/Preen                                   the app (SwiftPM)
  MacOS/preen-helper                            the root engine (Go)
  Helpers/preen                                 the person's engine and command line (Go)
  Library/LaunchDaemons/dev.koushamad.preen.helper.plist
  Info.plist
```

The plist (repo: `app/Bundle/dev.koushamad.preen.helper.plist`): `Label` and `MachServices`
`dev.koushamad.preen.helper`; `BundleProgram` `Contents/MacOS/preen-helper`;
`AssociatedBundleIdentifiers` `dev.koushamad.preen`; no `RunAtLoad`, no `KeepAlive`; `ProcessType`
`Interactive`.

### 12.2 Build

- SwiftPM builds only the app; `Package.swift` is unchanged.
- The Makefile builds `core/cmd/preen-helper` for arm64 and amd64, joins them with `lipo`, and embeds
  an Info.plist (`-sectcreate __TEXT __info_plist`) with `CFBundleIdentifier`
  `dev.koushamad.preen.helper` and `CFBundleVersion` the build number. The app's `CFBundleVersion` is
  the same number.

### 12.3 Signing

- `SIGN_ID`, default `-` (ad hoc). `make app SIGN_ID="$PREEN_SIGN_ID"` uses the Developer ID identity.
  The identity name and team id are never written in the repo or documents.
- Inner code first, each with its own identifier, hardened runtime and a timestamp:
  `dev.koushamad.preen.engine`, `dev.koushamad.preen.helper`, then the app `dev.koushamad.preen`. No
  `--deep` for signing. No entitlements.
- Notarization is part 8; Gatekeeper's bundle protection is weaker before it (threat 5).

### 12.4 Build checks (`check-bundle.sh`)

- Helper present, both architectures, its identifier and build number equal to the app's.
- Plist valid with exactly the keys of 12.1.
- `otool -L` of the helper: no AppKit, no SwiftUI. `go list -deps ./cmd/preen-helper`: no `serve`, no
  `cmd/preen`, no recycle bridge.
- Signed builds: hardened runtime on all three, same team, `codesign --verify --deep --strict`, and
  the requirement checks of 13.3.

### 12.5 Source check (`check-sources.sh`)

| File | Allowed | Nothing else of |
|---|---|---|
| `PreenKit/HelperService.swift` | `import ServiceManagement`; `SMAppService.daemon(plistName:)` with the one constant; `.register()`; `.unregister(completionHandler:)`; `.status` | `SMAppService` |
| `PreenKit/HelperClient.swift` | `import XPC`; `xpc_connection_create_mach_service` with the one constant name and `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`; `xpc_connection_set_peer_code_signing_requirement`; event handler, resume, cancel, send with reply; `xpc_dictionary_*`, `xpc_data_*`; `import Security` for `SecCodeCopySelf` and `SecCodeCopySigningInformation` | `xpc_`, `SecCode` |
| `PreenUI/LoginItemsSettings.swift` | the one call it has today | |
| `PreenKit/LoginLaunch.swift` | `SMAppService.mainApp` (menu bar design) | |

Banned everywhere: `NSXPCConnection`, `NSXPCListener`, `XPC_CONNECTION_MACH_SERVICE_LISTENER`,
`xpc_connection_create(`, `xpc_connection_create_from_endpoint`, `SMAppService.agent`,
`SMAppService.loginItem`, `AuthorizationCreate`, `AuthorizationExecuteWithPrivileges`, `kSMRight`.
Each rule gets a passing and a failing case in `check-sources-test.sh`.

## 13. Who may talk to whom

### 13.1 The helper checks the app

On every new peer connection, before it is resumed, the C file sets
`xpc_connection_set_peer_code_signing_requirement` to:

```
identifier "dev.koushamad.preen" and anchor apple generic
and certificate 1[field.1.2.840.113635.100.6.2.6]
and certificate leaf[field.1.2.840.113635.100.6.1.13]
and certificate leaf[subject.OU] = "<team>"
and info[CFBundleVersion] >= "<floor>"
```

`<team>` is read from the helper's own signature at start; a helper with no team exits. The two
certificate fields are those of Developer ID, so a development build of the same team is refused (the
shorter team identity call of macOS 14.4 accepts development certificates, per its header). Apple's
header: on a listener, messages from a peer that does not satisfy the requirement are dropped.

### 13.2 The app checks the helper

The app connects with `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED` (only root can register in that
bootstrap) and sets the same kind of requirement with `identifier "dev.koushamad.preen.helper"`.
`hello` then checks the build.

### 13.3 Proven without installing

`codesign --verify -R="<requirement>"` against: the signed app (accepted), the signed engine
(refused), an ad hoc app (refused), a copy with a lower build number (refused). It changes nothing.

## 14. Risk and threats

### 14.1 What the wider reach costs

Before this revision, root could do five narrow things. Now root runs the scanner, the plan and the
executor over system places. The cost, plainly: a bug in a catalogue entry, in the scanner's
matching, or in the plan's checks no longer moves a file of the person's; it moves a file of the
system, as root, with nothing in macOS's file permissions to stop it. A wrong glob in a root entry
could offer the whole of `/Library/Caches/com.apple.*`, and a person who trusts the button would move
it.

### 14.2 The guards that answer it

| Guard | What it stops |
|---|---|
| Two lists must agree: the catalogue's `scope: root` and the root allow-list in code (6.2) | a wrong catalogue entry reaching a new place |
| The root protected list and the `restricted` flag, checked on the item and every folder above it (6.3) | anything of SIP, the sealed volume, keychains, homes |
| Owner expected per root entry (6.4) | a file of another kind in a known place |
| Depth fixed per place; links never followed; one volume | a wrong walk going deeper or elsewhere |
| A dry run of every root plan, shown in the one confirmation, and checked against at execute (5.3, 5.5) | a plan that does something other than what the person saw |
| At most 300 items and 64 GB per root plan (11) | one wrong rule moving a lot in one click |
| No root item preselected in this version (6.4) | a wrong rule acting without a tick |
| Never a delete as root; the person's Trash; Restore with owners and modes (6.5, 6.6) | a mistake that cannot be undone |
| No request carries a path; ids only; everything re-derived by the root engine | a client choosing what root touches |
| A catalogue test per root entry with a tree that should match and one that should not, on the fake system root | the most likely bug |
| An independent review of every change to root entries, the allow-list or the protected list | the same, by a second reader |

### 14.3 Threats

| # | Threat | What stops it | What is left |
|---|---|---|---|
| 1 | A hostile process connects to the helper | The system drops messages from a peer that fails 13.1 | none known |
| 2 | A hostile process pretends to be the helper | Only root registers in the privileged bootstrap; 13.2 | none known |
| 3 | A hostile process runs the engine or command line with its own arguments | Their identifiers are not accepted | none |
| 4 | A hostile process, as the person, swaps the engine in the bundle, then the person opens Preen | The engine can only ask for ids of root's own sessions; root re-derives everything; nothing changes without the window's confirmation, which shows the root dry run, made by the root engine | An engine that lies to the window could show a false summary next to a true dry run; the root plan's caps bound it. Open point 4 |
| 5 | A hostile process, as the person, swaps `preen-helper` in the bundle | launchd and Background Task Management check the code they start; bundle protection | Not documented in detail; T6 must show it. Until it passes, the threat is open |
| 6 | The bundle is swapped for another team's app | Refused both ways | none |
| 7 | The bundle is swapped for an older signed Preen | The root-only floor; the floor clause in 13.1 | The first install has no floor yet |
| 8 | A standard user uses an admin's approval | `admin` group check | none |
| 9 | A stale helper after Preen is deleted | No program, so it cannot start | The Login Items record stays |
| 10 | A stale helper after Preen is moved | The app refuses the wrong place | `BundleProgram` follows the move |
| 11 | A session or plan id of one person used by another person | Ids are bound to the person of the connection that made them | none |
| 12 | Flooding | Size limits, one scan or run at a time, only the signed app | none |
| 13 | Accessibility clicks on the confirmation | Outside Preen's reach | The person granted that process Accessibility |
| 14 | The helper loads something unexpected | Hardened runtime, library validation, no AppKit, fixed environment | none known |
| 15 | `sudo preen root` and the helper at once | Each re-checks identity; root's executor takes a lock file in root's home | none |

## 15. Tests

Without root and without touching the real Mac:

- Catalogue: load checks for `scope`, the allow-list, the protected list, `remove: delete` refused on
  root entries, expected owners; a fixture tree that should match and one that should not for every
  root entry, on the fake system root.
- Allow-list and protected list: tables; the `restricted` flag behind a seam; links, other devices,
  deeper entries.
- Root executor: the rename mover, the hand-over, the owner and mode record, Restore (identity changed,
  place taken, folder changed), the lock, the caps, no delete reachable (a test walks every action
  code path with the engine marked root and asserts no unlink of an item).
- Two engines: a fake root engine in the person's engine tests; session mapping, `scan_done` waiting,
  root failure as a note, cancel relay, one `plan_ready`, expiry as the earlier of two, run once,
  `Q` refused at execute, run order (person parts, person bundles, `Q`), merged `run_done`, both logs.
- Helper handler: strict decoding (table and fuzz), every op, `busy`, `not-admin`, person binding of
  ids, the floor file, `exit`, idle exit with a fake clock.
- Requirement builder goldens; `otool -L` and `go list -deps` checks; `check-bundle.sh` on an ad hoc
  build; 13.3 on a signed build.
- App: `HelperState` from every combination; re-register order; the relay; the confirmation with a
  root part; `check-sources-test.sh`.
- The C listener and the real XPC path are built in every `make build` and replaced in tests by an
  in-process pipe.

## 16. Hand tests that need the owner

Each changes something on the reference Mac and needs Kousha's yes, every time. Until run, a feature
is "built, not run".

| # | Test | Pass |
|---|---|---|
| T1 | Install the signed build in `/Applications`, Install Helper, allow in Login Items | `ready`; `sudo launchctl print system/dev.koushamad.preen.helper` shows it; the notification's words noted |
| T2 | Settings' access lines against System Settings | they agree |
| T6 | Swap `preen-helper` in an installed copy for an ad hoc program that only creates `/tmp/preen-swap-ran` | launchd refuses or `no-answer`; the file never appears. Run before T3 to T5, T7 to T9 |
| T7 | A rogue ad hoc client sends `hello` | no reply; nothing in root's log |
| T3 | Overview scan with the helper | system groups listed with sizes; nothing changed |
| T4 | Free up through the helper | before and after; both logs |
| T5 | A real clean of one system cache entry the owner picks, then Restore | in his Trash, owned by him; Restore puts it back with root as owner; all log lines |
| T8 | A planted leftover agent plist in `/Library/LaunchAgents` (owner plants it with `sudo`; it names a missing program; not loaded), removed through the window | in his Trash; four log lines |
| T9 | Uninstall a throwaway root-owned app the owner installs for the test | moved to his Trash, or refused with App Management named; Restore works |
| T10 | Update to N+1, then install N-1 | `updating` then `ready`; then `older-than-before` |
| T11 | Move Preen to the Desktop and open | `wrong-place` |
| T12 | Remove Helper | `not-installed`; gone from `launchctl print system` |
| T13 | A standard test account opens Preen | `not-admin` |
| T14 | Close the window, wait 20 seconds | no `preen-helper` process |
| T15 | Select more than 300 system items | `too-large`; nothing moved |

## 17. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| How root is obtained | A privileged helper installed after an administrator password prompt | A helper installed once with macOS's approval and a password | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| What root does | System files (caches, logs), maintenance, App Store and system-process apps, malware | System caches, logs and crash reports, root-owned apps and their leftovers, launch items, privacy database reading; later, watching (section 18) | same |
| When it runs | Idle unless needed; ends when the app quits | On demand; ends 10 seconds after the last connection | same |
| Removing it | An action in the app's menu | Remove Helper in Settings | same |
| System caches and logs | Listed in System Junk, selected | Listed, not preselected in this version (open point 2) | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| Other accounts | Not documented, beyond deleted users | A note with totals; not cleaned | same |

## 18. Later: watching and protecting

Not to build now. What an antivirus-like structure needs on macOS today, and how this helper is its
base.

### 18.1 What macOS requires

- Watching as it happens is done with the Endpoint Security framework, in a system extension that the
  app installs with the System Extensions framework (Apple: "Develop your system extension with
  Endpoint Security and package it in an app that uses the SystemExtensions framework to install and
  upgrade the extension").
- The entitlement `com.apple.developer.endpoint-security.client`. Apple: "You must request this
  entitlement from Apple." Without it `es_new_client` fails with `ES_NEW_CLIENT_RESULT_ERR_NOT_ENTITLED`.
  The request is made on Apple's System Extensions page ("Request an Entitlement", a contact form)
  by the developer account, for the team; it describes the product and why it needs the events. The
  owner has to file it himself, with his account; nobody else can. While it is in review Apple says
  the extension can be tried on a Mac with System Integrity Protection turned off: a test Mac, never
  the reference Mac.
- Full Disk Access for the client. Apple's header: the application calling `es_new_client` "must also
  be approved by users via ... Full Disk Access", and the supported way to check is to call
  `es_new_client` and handle `ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED`.
- The person approves the system extension once in System Settings, as for the helper.

### 18.2 How the pieces would fit

| Piece | Job | Base in this design |
|---|---|---|
| Endpoint Security extension | Receives events (a program about to run, a file written, a disk mounted) and answers "allow" or "deny" for the few it is asked to decide | New; signed like the helper; talks only to the helper |
| Root engine (this helper) | Scans files on demand and on the extension's request; holds the rules; quarantines; writes records | This design |
| Rules | Known-bad file hashes, signing identities Apple revoked, and later patterns | New catalogue kind, data files inside the signed app, updated with the app |
| Quarantine | A root-only folder on the same volume where a held file is renamed, with its place, owner, mode and hash recorded; restore or remove later by the person's choice | 6.5's mover and Restore, with a root-only target instead of the Trash |
| App | Shows what was found and held, asks before removal, offers restore | The window, the menu bar's alerts |

Where rules come from: Apple's own XProtect is on every Mac and is not Preen's to copy. Preen's rules
would come from public lists of known-bad hashes with clear terms of use, signed and shipped inside
Preen's own signed bundle, never fetched and run at a whim. Which lists, and how often, is a later
design.

### 18.3 What can ship without Apple's grant

- On-demand scans by the root engine: hashing files in chosen places (Downloads, Applications, launch
  items, browser extensions) and matching them against shipped rules; checking each app's signature
  and notarization; listing launch items whose program is unsigned. Found files are quarantined
  (moved, recorded, restorable), never deleted.
- These need only this helper and Full Disk Access.

What cannot ship without the grant: anything in real time. Blocking a program before it runs,
watching writes as they happen, holding a file at the moment it lands.

### 18.4 What must never be done

- Kernel extensions: deprecated by Apple and not needed.
- Denying events of system processes or of Apple's own programs; Endpoint Security already mutes
  many by default, and Apple's header warns that a client can still "interfere with critical system
  components". Rules never target Apple's signed code.
- Answering slowly or failing closed on the paths Apple mutes by default; unmuting them.
- Deleting a found file as the first step; quarantine comes first, and removal is the person's choice.
- Uploading the person's files anywhere.

## 19. Known gaps

1. No root item is preselected (open point 2).
2. Time Machine snapshots, DNS, Spotlight and Launch Services are not actions yet.
3. A deleted Preen leaves its record in Login Items.
4. The app does not check its engine's signature before starting it.
5. Before notarization, bundle protection may not cover Preen.
6. Root-owned items in the Trash have Preen's Restore, not the Finder's Put Back.
7. The approval text on macOS 27 is known only from macOS 15 sources until T1.

## 20. Open points

1. T6 decides threat 5. If launchd starts a swapped helper, the helper must check its own executable
   on disk against its requirement at start before any real use. Run T6 first.
2. Preselect system caches and logs, as CleanMyMac does? Recommendation: not in this version; turn it
   on once the root entries have run on the reference Mac (T3, T5) without surprise.
3. Other users' data: the default of 9.3 (note only). Recommendation: keep; an opt-in per account
   later if the owner wants it.
4. Should the app check `Contents/Helpers/preen` against its requirement before starting it? It
   narrows threat 4. Recommendation: yes.
5. The caps of 300 items and 64 GB: enough for the reference Mac (system caches 14 MB, logs 78 MB),
   but a root-owned Xcode is about 12 GB. Recommendation: keep; one Xcode fits.
6. `tccutil` as root: only if the uninstall design's H3 shows the person's run cannot reset system
   permissions. Recommendation: decide after H3.
7. Moving root-owned app bundles by root changes part 5's rule; the Finder route kept Put Back and the
   system extension prompt. Recommendation: root when the helper is ready, refusing any app with a
   system extension; the Finder route otherwise.
8. Whether `>=` on `CFBundleVersion` works in the requirement language (13.3). If not, the floor is
   checked in `hello` only.

## 21. Sources

Checked on 2026-11-15. Apple's headers were read from the SDK of Xcode on the reference Mac (macOS
27.2.1).

- `SMAppService.h`: daemon plists in `Contents/Library/LaunchDaemons`; `BundleProgram` "allows apps to
  support a user relocating the app bundle"; "recommended that the application bundle live in
  /Applications"; re-register after the plist or executable changes, unregister first; unregister
  kills a running service.
- https://developer.apple.com/documentation/servicemanagement/smappservice, `register()`, `Status`.
- `xpc/connection.h`: `xpc_connection_set_peer_code_signing_requirement` (macOS 12), dropped messages
  on a listener; `xpc_connection_set_peer_team_identity_requirement` (macOS 14.4) accepts development
  certificates; `xpc_connection_get_euid`; `xpc_connection_get_pid` can go stale;
  `XPC_CONNECTION_MACH_SERVICE_PRIVILEGED`.
- https://developer.apple.com/forums/thread/802443, /773573, /756510, /853725, /708765 (Apple DTS).
- https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.endpoint-security.client:
  "You must request this entitlement from Apple."
- https://developer.apple.com/documentation/endpointsecurity: Endpoint Security in a system extension,
  installed with the System Extensions framework.
- https://developer.apple.com/system-extensions/: request an entitlement for Endpoint Security; test
  with System Integrity Protection off while the request is in review.
- `EndpointSecurity/ESClient.h`: callers need the entitlement and Full Disk Access; the supported check
  is `es_new_client` with `ES_NEW_CLIENT_RESULT_ERR_NOT_PERMITTED`; default muted paths; the warning
  about critical system components.
- On the reference Mac: `/System` and `/usr/bin` carry the `restricted` flag (`stat -f %Xf` shows
  `80000`); `/Library/Caches`, `/private/var/log` and the home are on one volume.

## Rulings on the wider helper

The lead settled the open points of the wider design on 2026-11-15:

1. Hand test T6 runs before anything that cleans. If launchd does not refuse changed code, the
   helper checks its own file at start.
2. System caches and logs are not preselected until hand tests T3 and T5 have run clean. After
   that they are ticked like the person's caches, since the owner wants one button to clean.
3. Other users' data is not cleaned and not listed file by file. Each other account gets one note
   with its total.
4. The app checks its engine's signature before starting it.
5. The caps of 300 items and 64 GB for one root plan stand.
6. Whether `tccutil` runs as root waits for hand test H3 of the uninstall design.
7. A root-owned bundle is moved by root when the helper is ready, and through the Finder otherwise.
   An app with a system extension is refused by root.
8. Section 18 (watching and protecting) starts only after the owner has filed Apple's entitlement
   request and it was granted.
