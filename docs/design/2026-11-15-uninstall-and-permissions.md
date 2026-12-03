# Design: quit to uninstall, and the permissions and settings of an app

Date: 2026-11-15
Status: built, steps U1 to U11 (see Status at the end). Hand tests H1 to H10 are built, not run
Builds on: [part 4](2026-11-14-part4-applications.md) sections 3 to 6, [memory](2026-11-14-part6-memory.md)
section 3, [startup](2026-11-15-part6-startup.md) sections 3, 5 and 6,
[permanent delete](2026-11-15-permanent-delete.md) sections 5 and 9,
[root helper](2026-11-15-root-helper.md) sections 8 to 11
Plan: [../plans/2026-11-15-uninstall-and-permissions.md](../plans/2026-11-15-uninstall-and-permissions.md)

## 1. Goal

The owner asked for three things. They are decided; this document says how to do them safely.

1. "If the person wants to uninstall an app, Preen must be able to close it itself." Today a
   running app is refused in the plan with "quit <app> to clean" (`owner-running`).
2. "If the app added itself somewhere in Settings, for example it took permissions, those must be
   removed too." Privacy permissions, login and background items, and whatever else an app
   registers with the system that macOS gives a supported way to remove.
3. "I want to know exactly which app has which permissions." A view of permissions per app, and
   per permission.

In short:

- An uninstall of a running app asks once: "Quit and uninstall". The engine asks the app to quit
  the normal way, stops the app's own launch agents, checks that nothing of the app runs, and only
  then removes. If something still runs, nothing is removed and the person may choose Force Quit
  under the Memory module's rules. All of it is one run of one plan.
- Preen reads the privacy databases read only, shows every permission it can read in plain words,
  and says "unknown" where it cannot.
- An uninstall resets the app's privacy permissions with `tccutil`, the one supported tool, for
  that app's own bundle ids only, and checks afterwards that they are gone. What macOS gives no
  supported way to remove is listed with a button that opens the right page of System Settings.

## 2. What exists

- Part 4: an app is a bundle plus parts. Parts run before the bundle; a part refused as
  `owner-running` or `owner-unknown` stops the bundle (`appStops` in `core/plan/apps.go`). The
  scanner marks items `Blocked: owner-running`; the window then disables the uninstall tick
  (`ModuleModel+Apps.swift`, `uninstallTick`). The `launch-agent` part (`~/Library/LaunchAgents/<id>.plist`)
  is moved to the Trash without stopping the job first.
- Memory: `memory.Quit` asks one app row of a snapshot to quit through `NSRunningApplication
  terminate`, after checking every pid (start time, executable, user), the never list, Preen's own
  processes and the engine's ancestors (`core/memory/quit.go`, `rows.go`, `ancestors.go`). It waits
  10 seconds. Force Quit is allowed only within two minutes after a "still running" result for the
  same main process (`forceFor`). An "asked" line comes before the request and an outcome line
  after. Only regular apps (Dock presence) are quittable; a row whose main app does not run is
  `helper-only`.
- Startup: rows of launch agents, app services and login helpers, tied to an app by exact rules
  (program inside the bundle, registered parent bundle id, declared, exact id). `launchctl bootout
  gui/<uid>/<label>` is run through a vetted runner with checked labels (`core/startup`).
- Permanent delete: a plan carries a removal choice, `execute` restates it, and a mismatch spends
  the plan (`removal-mismatch`). The engine checks the person's yes by a count
  (`confirmed_permanent`).
- Root helper (designed): typed root actions only, each confirmed in the window; root does not pass
  privacy protection without Full Disk Access.
- The window already opens one System Settings link,
  `x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles`, in
  `PreenUI/FirstLaunchView.swift`, and the source check allows exactly that call.
- Nothing in Preen reads a privacy database or runs `tccutil` today.

## 3. Findings on this Mac (read only, 2026-11-15)

macOS 27.2.1. Read from a terminal session without Full Disk Access. Nothing was changed.

| What | Seen |
|---|---|
| `/Library/Application Support/com.apple.TCC` | Folder owned by root, mode `drwxr-xr-x`. Listing it: "Operation not permitted". `sqlite3` read only: "authorization denied". Full Disk Access is needed |
| `~/Library/Application Support/com.apple.TCC` | Answers "No such file or directory", and the folder is not in the listing of `Application Support`. Either privacy protection hides it from a process without Full Disk Access, or it moved. `tccd` still builds the person's database path as `<home>/Library/Application Support/com.apple.TCC/TCC.db`. To be seen with Full Disk Access (hand test H1) |
| Schema of `TCC.db` | Taken from the `CREATE TABLE` text inside `/System/Library/PrivateFrameworks/TCC.framework/Support/tccd`: `admin` with `version` 37; `access` with `service`, `client`, `client_type`, `auth_value`, `auth_reason`, `auth_version`, `csreq`, `policy_id`, `indirect_object_identifier_type`, `indirect_object_identifier`, `indirect_object_code_identity`, `flags`, `last_modified`, `pid`, `pid_version`, `boot_uuid`, `last_reminded`, `one_time_reprompt_eligible`, `reminder_count`; also `policies`, `active_policy`, `access_overrides`, `expired`, `integrity_flag`, `managed_overrides` |
| Stability of the schema | `tccd` carries migration statements that rebuild `access` from older shapes (an `allowed` and `prompt_count` pair before `auth_value`). The schema changes between major versions and is not documented |
| Other `tccd` stores | `TCCAccessory.db` (`accessory_access`) and `REG.db` (`registry`). Not used by this design |
| Service names | `tccd` knows 118 `kTCCService...` names. The prompt texts in `TCC.framework` name 42 of them. Apple's page on `tccutil` lists 41 service names it accepts (section 17) |
| `tccutil` | Usage: `tccutil reset SERVICE [BUNDLE_ID]`. Its manual page dates from 2012 and documents only `reset` |
| Location Services | `/var/db/locationd/clients.plist`, owner `_locationd`, mode `-rw-r--r--`, 98 entries keyed by an opaque value; entries carry `BundleId`, `BundlePath`, `Authorized` and private keys. Readable here as the person. Not TCC |
| Notifications | `~/Library/Preferences/com.apple.ncprefs.plist`, the person's own, 135 app entries with `bundle-id`, `auth`, `flags`, `path`. The newer store in `~/Library/Group Containers/group.com.apple.usernoted` is "Operation not permitted" |
| Screen Recording extras | `~/Library/Group Containers/group.com.apple.replayd`: "Operation not permitted" |
| Background items | `/private/var/db/com.apple.backgroundtaskmanagement`: "Operation not permitted" (root and privacy protection) |
| System extensions | `systemextensionsctl list` as the person works: 5 extensions, a tab separated table under a category line. `/Library/SystemExtensions/db.plist` is readable (private format) |
| VPN and network extensions | `scutil --nc list` as the person works: 2 configurations, each with the provider's bundle id in brackets (`[VPN:<bundle id>]`). `/Library/Preferences/com.apple.networkextension.plist` is a keyed archive (private) |
| Profiles | `profiles list` as the person: none for this user. `profiles status -type enrollment`: no MDM |
| System Settings pages | `SecurityPrivacyExtension.appex` holds the anchors `Privacy_Accessibility`, `Privacy_ScreenCapture`, `Privacy_Camera`, `Privacy_Microphone`, `Privacy_Automation`, `Privacy_FilesAndFolders`, `Privacy_DesktopFolder`, `Privacy_DocumentsFolder`, `Privacy_DownloadsFolder`, `Privacy_DevTools`, `Privacy_LocationServices`, `Privacy_Calendars`, `Privacy_Photos`, `Privacy_AudioCapture`, `Privacy_Pasteboard` and others, and page types for all files, local network and accessibility. Login Items, Notifications, VPN and Profiles have their own extensions. None of it is documented |

From documentation and reports (section 17):

- `tccutil reset <service> <bundle id>` is Apple's documented way to reset one app's decisions.
  "By default, the command affects only your current user account"; with `sudo` it affects all
  users.
- It resolves the bundle id through the installed apps. For an app that is gone it fails with "No
  such bundle identifier" (Apple forum report, and Eclectic Light: a reset by bundle id fails once
  the bundle is removed). So the reset must run while the bundle is still on disk (section 6.2).
- It cannot reset an entry whose client is a path (a command line tool) rather than a bundle id.
- Location Services: Apple's engineer says there is no supported way to reset an app's location
  authorization. Not TCC.
- Local Network: not TCC, no reset command. macOS 27.2 adds removing an app from the Local
  Network list in System Settings.
- Some entries stay in the lists of System Settings after a reset (reports since macOS 13). Preen
  therefore checks after each reset and never claims more than it read back.

## 4. Quit and uninstall

### 4.1 Which apps Preen may quit for an uninstall

The flow quits only what belongs to the app being uninstalled, and only when every process of it
may be quit. One app at a time, never by a list, never without the person's yes in the confirmation.

What belongs to the app (its "running set"), from one process snapshot of the person's processes:

1. Every process whose executable lies inside the app's bundle (the bundle path of the scan item).
2. Every process whose executable lies inside one of the app's parts in this plan (an updater in
   its support folder).
3. Every process that carries one of the app's owners by id (part 4 section 3: its bundle id and
   nested ids that no other bundle carries).
4. The jobs of the person's launchd domain `gui/<uid>` tied to the app by startup rules 1, 2 and 4
   (program inside the bundle, registered parent bundle id, exact id). Rule 3 (declared) is not
   enough to stop a job.

How each is stopped:

| Process | How | Rules |
|---|---|---|
| The app itself, and any app bundle nested inside it (a login helper app in `Contents/Library/LoginItems`) that the system reports as an application | The polite quit of memory (`NSRunningApplication terminate`), one request per application, with memory's identity check in the native call | Memory's rules, extended for this flow only to accessory apps (menu bar apps). Open point 2 |
| A launchd job of rule 4 | `launchctl bootout gui/<uid>/<label>`, as startup 5.2 step 3 runs it, only when launchd reports it loaded from inside the bundle or from the app's `launch-agent` part | Startup's label rule and locks |
| Any other process of the set (a child, an XPC service) | Nothing. It is expected to end with its app | If it is still there at the re-check, nothing is removed |

Never quit, and the whole app is then refused with `quit-refused` and the reason in words:

- the never list of memory (Finder, Dock, loginwindow and the others), and Preen's own bundle id;
- a bundle id that starts with `com.apple.` (such apps are not offered for uninstall anyway);
- an app of the protected-apps catalogue (password managers, VPN clients, security tools): "quit it
  yourself";
- any process of the set that is the engine or one of its ancestors, or lies in a bundle that holds
  one of their programs (the terminal that runs `preen`, Preen itself): `this-session`, "quit it
  yourself and run the uninstall from somewhere else";
- an ancestor chain that cannot be read in full: `quit-refused`, `unknown`;
- a process of the set owned by another user or by root: `quit-refused`, "it runs as another
  user";
- a process of the set that is neither an application, nor a job of rule 4, nor expected to end
  with its app: a process from inside a part whose main app does not run, or a background-only
  program. `quit-refused`, naming it. Preen sends no signal to a bare process.

The engine never runs as root for this. An engine that runs as root refuses every quit, as memory
does today.

### 4.2 The plan

- The `plan` request gains `quit_apps`: the app keys the person agreed to quit. The window fills
  it only for apps whose confirmation said "Quit and uninstall".
- For an item whose app key is in `quit_apps`, the owner checks (`Owners`, `RunningInside`) are
  made as today. When they find something running, the planner takes one fresh process snapshot
  and works out the app's running set (4.1). If every running process found by the checks belongs
  to that set and none is on a never rule, the item is accepted with a mark `needs_quit` instead of
  being refused. Otherwise it is refused as today (`owner-running`, naming what else runs) or as
  `quit-refused`.
- A shared part whose other app runs is refused as today. Quitting never reaches another app.
- `quit_apps` is accepted only together with the app's bundle in the same plan. A reset (no bundle)
  never quits anything: the person quits the app for a reset (open point 3).
- The plan stores, per app in `quit_apps`, what it saw: the bundle path and identity, the
  applications of the running set (pid, start time, executable, user), and the labels of rule 4.
  `plan_ready` returns `quits`: per app the name, what runs (names, not pids), what will be quit
  politely, the jobs that will be stopped, and `refused` with the reason when the app cannot be
  quit.
- An item marked `needs_quit` keeps every other check. The permanent-delete rules are unchanged.

### 4.3 The run: quit first

`execute` must restate `quit_apps`, equal to the plan's (same set; absent means empty). A difference
is refused with `quit-mismatch`, nothing runs, and the plan is spent, as `removal-mismatch` does. A
stale screen can never quit an app it did not show.

The executor runs a quit phase before the first item of the plan. For each app in the plan's
quits, in plan order:

1. Fresh process snapshot. Work out the running set again by the rules of 4.1. Apply every never
   rule again. A rule that now refuses: every item of that app is skipped as `quit-refused`.
2. Compare with the plan: an application of the set that the plan did not see (another pid or start
   time, for example the app was opened again) is still the same app at the same bundle path, which
   the person agreed to quit; it is quit only when its bundle path is the plan's bundle path or a
   bundle inside it, and the bundle's identity (device, inode, creation time) and bundle id are
   unchanged (`bundleRecheck`). Otherwise the app is skipped as `changed`.
3. Nothing of the set runs: nothing is asked; go on (`gone` in the quit result).
4. Write the "asked" line for the quit (section 10). If it cannot be written, nothing is asked and
   the run stops, as for any log failure.
5. Ask the main application to quit, then each nested application, through memory's call with its
   identity check. Wait for each, up to 10 seconds (memory's `quitWait`).
6. Stop each job of rule 4 that is still loaded: `launchctl bootout gui/<uid>/<label>`, with its
   own asked and outcome lines (`startup` record, action `stop`). A job is stopped only after its
   app's polite quit ended as `quit` or `gone`: an app that refused to quit keeps its helpers.
7. Re-check: poll the running set every 200 milliseconds for up to 5 seconds, with fresh reads of
   `RunningInside` for the bundle and each part and `Owners` for the app's ids, the way the
   executor checks owners before an item.
8. Nothing runs: the app is clear. Its items run in the plan's order with every existing check;
   each item still asks the owners fresh before it moves, as today.
9. Something still runs: no item of this app is touched. Go to 4.4.

Bound per app: 10 seconds per application asked, plus 5 seconds of re-check, plus the bootouts.
The quit phase of all apps ends before any item of the plan is touched, so a failed quit never
leaves an app half removed.

### 4.4 Still running, and Force Quit

When an app stays running after 4.3, the run does not end. It waits for the person's decision for
that app, up to two minutes (memory's `forceFor`):

- The engine sends `quit_pending`: the plan, the app key, what still runs (names), whether the main
  application is still running (only then is Force Quit possible), and the memory snapshot id and
  row of the app, kept by `memory.Keep` so that memory's force rules apply.
- Force Quit is offered only when the main application stayed running after a polite quit in this
  run. It is marked in memory's force table exactly as a "still running" result of the Memory
  module is, so memory's own check allows it.
- The person answers with `quit_decision`: `force` or `skip`. `force` carries the app key and the
  plan; the engine runs memory's force quit on the same row, waits 3 seconds (`forceWait`), and
  repeats steps 6 and 7. Only the main application is force quit, never a helper (memory's rule).
- `skip`, no answer within two minutes, a cancel, or anything still running after a force: every
  item of that app ends `skipped`, reason `owner-running`, detail naming what runs. Nothing of the
  app is removed. The other apps of the plan go on.
- On the command line the force yes is typed at the terminal; `--yes` never stands for it. Without
  a terminal the answer is `skip`.

One line why the run waits instead of ending: the brief asks for one flow with one plan identity,
and memory's force rule needs a "still running" result first; ending the run would spend the plan
before the person could answer.

### 4.5 Unsaved documents

What the polite quit does: it is the request the Dock's Quit sends. The app decides. An app with
unsaved changes may show its own "Do you want to save" dialog and wait; an app that saves by itself
(most apps since macOS 10.7) saves and quits; an app may refuse.

What the person sees:

- Before the run, in the confirmation: "<App> is running. Preen will ask it to quit, the way Quit
  in the Dock does. If it has unsaved work it may ask you to save it."
- If the app shows a dialog, Preen does not touch it. After 10 seconds the result is "still
  running". The window says: "<App> did not quit. It may be asking you to save. Switch to it,
  answer, then press Try Again. Or Force Quit: unsaved changes in <App> are lost." Try Again repeats
  steps 5 to 7 once, within the same two minutes. Force Quit has its own confirmation, with the
  arming delay, and Cancel as the default button.

### 4.6 Dry run

A dry run quits nothing and stops nothing. Each item of a running app is reported as it would be
after the quit, with detail "would first ask <App> to quit" and the list of what runs now and of
the jobs that would be stopped. A dry run spends the plan as today.

### 4.7 How the plan stays valid across the quit

- The plan is made once, before any quit, from the finished scan, and is taken once by `execute`.
  The quit happens inside that one run; no new plan is made between the quit and the removal.
- The plan's 15 minute life is checked when the run starts. A run that waits for a decision (4.4)
  goes on past it; the wait is bounded at two minutes per app.
- What the plan saw is not trusted at run time: the running set, the never rules, the bundle's
  identity and id, the owners of each item and every path check are read again.
- The person's yes covers: quit these named apps politely, stop their named jobs, then remove the
  named items. Force Quit is a second yes, inside the same run.

## 5. Permissions and settings: what can be read

### 5.1 The privacy databases

| | Person's database | System database |
|---|---|---|
| Path | `~/Library/Application Support/com.apple.TCC/TCC.db` (to be confirmed on macOS 27, H1) | `/Library/Application Support/com.apple.TCC/TCC.db` |
| Holds | Decisions of this person: camera, microphone, contacts, calendars, reminders, photos, Automation, Files and Folders, and others | Decisions for the whole Mac: Accessibility, Screen Recording, Full Disk Access, Input Monitoring, Developer Tools, App Management, and others. Which service sits where is read from the rows, not assumed |
| Read as the person | Only with Full Disk Access (the engine is covered by the app's grant) | Only with Full Disk Access; the file is expected to be readable by others once privacy protection allows it (H1) |
| Read as root | Not needed | Through the helper's read action `privacy-system` only if H1 shows the person cannot read it with Full Disk Access. The helper needs Full Disk Access too (root helper section 8) |

How it is read:

- With the macOS SQLite library through cgo (`/usr/lib/libsqlite3.dylib`). No new Go dependency.
- The folder is opened by handle along a path with no link in any component, as the path checks
  do. The database file is checked by `fstatat` with no follow: a regular file, owned by the person
  (person's database) or by root (system database), not writable by group or others. Its identity
  (device, inode) is recorded.
- Opened read only, with no follow, as a URI with `mode=ro`. Before the first query: `PRAGMA
  query_only = 1`. Only `SELECT` statements from a fixed list in Go are ever prepared. Nothing is
  written, nothing is copied, no temporary database is attached.
- Write-ahead log. A database in WAL mode lets a reader update the shared index file `-shm`. For
  the system database the person cannot write root's files, so the system enforces "never
  written". For the person's database the files are the person's own: Preen opens it with
  `immutable=1`, which takes no lock and touches neither `-wal` nor `-shm`. Changes still in the
  log are then not seen, so when a `TCC.db-wal` file exists and is not empty, the result says
  "may be a few minutes behind". The journal mode of both files is measured in H1; open point 4.
- After the read, the file's identity is compared again. A different file: the whole read is
  `unknown`.
- Bounds: at most 20,000 rows per database, 5 seconds, values over 1,024 bytes dropped. Beyond a
  bound: `unknown` for that database, with the bound named.
- `csreq`, `indirect_object_code_identity`, `pid`, `boot_uuid` and the other columns not listed in
  5.2 are never selected, logged or sent.

### 5.2 What is taken from a row, and when it is "unknown"

The schema check, before any row is read:

1. `SELECT value FROM admin WHERE key = 'version'` must give a version on Preen's tested list.
   Today the list is 37 (this Mac). An untested version: the database is `unknown`, with the note
   "macOS changed its privacy database; Preen cannot read it yet". No guess from the columns.
2. `PRAGMA table_info(access)` must list `service` (TEXT), `client` (TEXT), `client_type`
   (INTEGER), `auth_value` (INTEGER), `auth_reason` (INTEGER), `indirect_object_identifier` (TEXT),
   `flags` (INTEGER) and `last_modified` (INTEGER). A missing column or another type: `unknown`.

Then one query: `SELECT service, client, client_type, auth_value, auth_reason,
indirect_object_identifier, last_modified FROM access`.

| Column | Values Preen knows | Anything else |
|---|---|---|
| `client_type` | 0: bundle id; 1: absolute path | The row is listed as `unknown kind` and is never reset |
| `auth_value` | 0: denied; 2: allowed; 3: limited | `unknown`, shown as such |
| `service` | The names of the table in 5.3 | Shown by its raw name with "not described", never reset by Preen |
| `indirect_object_identifier` | `UNUSED`, or for `kTCCServiceAppleEvents` the bundle id of the app being controlled | Shown raw |
| `auth_reason` | Kept for the record only; shown as "set by you" for the user-set reasons once H1 confirms them, else not shown | |

A row whose `client` is a path is shown under the app whose bundle holds that path (by the outermost
bundle of the path), as "a program inside <app>". It cannot be reset with `tccutil` (section 3).

Neither database readable (no Full Disk Access): every app's permissions are `unknown`, with
"Give Preen Full Disk Access to see them" and the existing Full Disk Access button. Never "none".

### 5.3 Permissions inventory

"Read" says who can read it. "Remove" says whether macOS offers a supported way for another program
to remove it. "Pane" is where the button goes; anchors are not documented and each is tried by hand
(H8); an anchor that does not open its page falls back to the Privacy and Security page.

| Plain name in the window | Source | Read | Remove for one app | Pane |
|---|---|---|---|---|
| Camera | TCC `Camera` | person, Full Disk Access | `tccutil reset Camera <id>` | `Privacy_Camera` |
| Microphone | TCC `Microphone` | same | `tccutil reset Microphone <id>` | `Privacy_Microphone` |
| Screen and system audio recording | TCC `ScreenCapture`, `AudioCapture` | same; system database for `ScreenCapture` | `tccutil` (H3 decides whether the person's run reaches the system database) | `Privacy_ScreenCapture`, `Privacy_AudioCapture` |
| Accessibility | TCC `Accessibility` | system database | `tccutil` (H3) | `Privacy_Accessibility` |
| Input Monitoring | TCC `ListenEvent` | system database | `tccutil` (H3) | Privacy and Security page (no anchor found) |
| Send keystrokes | TCC `PostEvent` | system database | `tccutil` (H3) | `Privacy_Accessibility` |
| Full Disk Access | TCC `SystemPolicyAllFiles` | system database | `tccutil` (H3) | `Privacy_AllFiles` (in use today) |
| Developer Tools | TCC `DeveloperTool` | system database | `tccutil` (H3) | `Privacy_DevTools` |
| App Management | TCC `SystemPolicyAppBundles` | either | `tccutil` | Privacy and Security page |
| Data of other apps | TCC `SystemPolicyAppData` | either | `tccutil` | `Privacy_AppContainer` |
| Files and Folders: Desktop, Documents, Downloads, network volumes, removable volumes | TCC `SystemPolicyDesktopFolder`, `...DocumentsFolder`, `...DownloadsFolder`, `...NetworkVolumes`, `...RemovableVolumes` | person | `tccutil` | `Privacy_FilesAndFolders` |
| Administer this Mac | TCC `SystemPolicySysAdminFiles` | either | `tccutil` | Privacy and Security page |
| Automation: controls <other app> | TCC `AppleEvents`, one row per target app | person | `tccutil reset AppleEvents <id>` resets every target of this app at once | `Privacy_Automation` |
| Can be controlled by <other app> | TCC `AppleEvents` rows where this app is the target | person | Not by Preen: it is the other app's permission | `Privacy_Automation` |
| Contacts | TCC `AddressBook`, `ContactsFull`, `ContactsLimited` | person | `tccutil reset AddressBook <id>` | Privacy and Security page |
| Calendars, Reminders | TCC `Calendar`, `Reminders` | person | `tccutil` | `Privacy_Calendars`, Privacy and Security page |
| Photos | TCC `Photos`, `PhotosAdd` | person | `tccutil` | `Privacy_Photos` |
| Bluetooth | TCC `BluetoothAlways` | person | `tccutil` | Privacy and Security page |
| Speech Recognition, Media and Apple Music, Home, Motion, Focus, Passkeys, Personal Voice, Remote Desktop, Virtual machine networking, Files of file providers, the rest of Apple's list | The TCC services of Apple's `tccutil` page | either | `tccutil` with that page's name | Privacy and Security page |
| Any other TCC service | Raw `kTCCService` name | either | No: Preen resets only names on Apple's documented list | Privacy and Security page |
| Location Services | `/var/db/locationd/clients.plist`, private format | person on this Mac (mode 644); read only, strict: an entry counts only with a string `BundleId` and a boolean `Authorized`; any other shape is `unknown` | No supported way (Apple) | `Privacy_LocationServices` |
| Notifications | `~/Library/Preferences/com.apple.ncprefs.plist`, private format | person; strict: `apps` array of dictionaries with a string `bundle-id`; `auth` shown only as "has notification settings" | No supported way | Notifications page (H8) |
| Local Network | Not TCC; where it is kept is not public | No | No; macOS 27.2 removes an app from the list in System Settings | Privacy and Security, Local Network (H8) |
| Login items: launch agents of the app | Startup module, `~/Library/LaunchAgents` | person | Yes: stop with `launchctl bootout`, then the plist to the Trash (startup 5.4) | none needed |
| Login items: app services (`SMAppService`) and login helpers inside the bundle | Startup module | person | Stop with `launchctl bootout` (4.1); they cannot start once the bundle is gone. Their record in macOS's list has no supported removal | Login Items (`SMAppService.openSystemSettingsLoginItems()`) |
| Open at Login entry | Background task store, root and privacy protected | Not read (startup open question 2) | No supported way | Login Items |
| Launch daemons and privileged helpers of the app | `/Library/LaunchDaemons`, `/Library/PrivilegedHelperTools` | person | Part 5 and the helper: the bundle is `needs-admin`; unchanged | none |
| System extensions | `systemextensionsctl list` | person; strict parse of the table, `unknown` on any other text | Only the owning app, or macOS when the app is moved to the Trash in Finder. Part 4 already refuses such a bundle (`system-extension`) and says "remove it in Finder" | Login Items and Extensions (H8) |
| VPN configurations and network extensions | `scutil --nc list`, the bundle id in `[VPN:<id>]` | person; strict parse | No supported command for another app's configuration | VPN page (H8) |
| Content filters, DNS proxies | Keyed archive in `/Library/Preferences` | Not read (private archive format) | No | Network page |
| Configuration profiles | `profiles list` | person (own profiles); system profiles only as root | Not tied to an app: a profile names payloads, not bundle ids. Shown in a note only | Device Management (`com.apple.Profiles-Settings.extension`) |
| Kernel extensions | Not read | | | Known gap |

Tying a row to an app: exact only. A TCC `client` of type bundle id, a location `BundleId`, a
notification `bundle-id` or a VPN provider id is tied to an installed app when it equals the app's
bundle id or one of its nested ids that no other bundle carries (part 4 section 3). A path client is
tied by the outermost bundle of the path. Nothing else ties: no prefix, no name. An id that no
installed app carries is listed under "Apps no longer installed" only when the app index is complete
and Launch Services does not know the id (part 4 section 4); otherwise under "Not tied to an app".

### 5.4 The permissions snapshot

- Request `permissions` takes a snapshot: every readable source above, the app index, and the
  startup rows. Kept eight at most for 15 minutes, as startup snapshots are.
- Each row: source, service key, plain name, state (`allowed`, `denied`, `limited`, `has-settings`,
  `unknown`), the app tie (`app_key`, `app`, `match`), for Automation the target, last changed time
  when the source gives one, and `remove`: `tccutil`, `with-app` (stopped and moved with the app),
  or `settings` with the pane key.
- Each source: `ok`, `unknown` with the reason (no Full Disk Access, untested version, wrong
  columns, bound reached, changed during the read, not a regular file), and `may-be-behind`.

## 6. Removal rules

### 6.1 Which ids are reset

Only the app's own bundle id and those nested ids that have the shape of an id, are not generic, and
are carried by no other bundle (part 4 owner rule). Never an id that starts with `com.apple.`, never
Preen's own id, never a protected app's id (protected apps keep their permissions; the person
changes them in the tool), never an id a shared part names.

Only the services listed for that app in the plan or the action, each on Apple's documented list,
each written as Apple's short name (`Camera`, not `kTCCServiceCamera`). Never `All` without a bundle
id, and never a service without a bundle id.

For an uninstall: when the app's rows could be read, one `tccutil reset <Service> <id>` per service
found. When the source was `unknown` for that app, one `tccutil reset All <id>`, still scoped to
the one id, and the confirmation says "all permissions macOS holds for <id>" (open point 5).

What is built for that reset (`perms.ResetAllApp`):

- It takes the bundle path of the app, not a snapshot key. The path is only a lookup key. The
  installed apps are read again and must be complete. The path must be clean and absolute and
  match exactly one app, and that app must be one the scanner offers (`apps.App.Offered`).
  The id given to `tccutil` is the id of that fresh read. The plan's id is compared with it, and a
  difference is refused (`changed`, `changed-app` in the executor). No other installed app may
  list the id as its own or as a nested id.
- It keeps every id refusal of 6.1 and refuses as root.
- It reads both privacy databases itself. When both can be read it refuses with
  `databases-readable`: the precise reset per service is used, because it resets and checks only
  what the app holds. When Full Disk Access was granted between the plan and the run, the
  executor takes a fresh permissions snapshot and resets the services the app holds now, one by
  one. That is a subset of what the person confirmed.
- When it runs, the read back is not possible, so the line and the result say `verified=unknown`.
- It resets the main id only. The result and the settings report say that permissions of its
  helpers may remain, and point to Privacy and Security.
- A plan built by an engine that cannot read permissions at all plans no reset and lists
  Privacy and Security as left for the person.
- A dry run asks `perms` with `DryRun`, which only reads, and reports its answer, including its
  refusals.

### 6.2 Order in an uninstall

The brief says permissions are removed after the app's files are gone. `tccutil` cannot reset a
bundle id once the bundle is gone (section 3), and a permanent delete leaves no bundle in the Trash
either. So the order is:

1. Quit phase (4.3).
2. Every part of the app, as today.
3. Only when every part ended `trashed`, `deleted`, or `skipped` as `gone` or `ignored` (the rule
   that lets the bundle go): the bundle is checked without acting (`bundleRecheck`, the bundle's
   identity and id, nothing runs inside it). Then the app's settings: stop its remaining jobs, reset
   its permissions, read back.
4. The bundle.

If step 2 failed for any part, the settings are not touched (`skipped`, `app-incomplete`), as the
bundle is not. If the bundle then fails at step 4, its permissions are already reset; the report
says per app: "not uninstalled; its data is in the Trash and its permissions were reset; it will ask
again when opened". Hand test H4 measures whether `tccutil` still resolves an id whose bundle is in
the Trash; if it does, step 3 may move after the bundle for Trash runs (open point 1).

### 6.3 Running `tccutil`

- `/usr/bin/tccutil` by absolute path, as an owner command: the binary is vetted (regular file,
  owned by root, not writable by others, on the system volume), a fixed environment, no shell, a
  timeout of 10 seconds, output capped at 64 KiB.
- The argument list is built by the engine: `reset`, a service from the fixed table, a bundle id
  that passes the id shape rule and 6.1, re-read from the bundle right before (the bundle's
  `Info.plist` through its handle, as `bundleRecheck` does) or from a nested bundle found again by
  the bounded walk. No argument comes from a request.
- Exit status 0 is "macOS took the request", not success. Any other status: `failed`, the first
  line of its output as detail (for example "No such bundle identifier").
- As the person only. The engine refuses a reset when it runs as root.

### 6.4 Read back

After the resets of one app, the sources are read again (section 5.1). Per service:

- `gone`: no row of that service for that id remains in any readable database.
- `still-there`: a row remains. The result is `failed`, `reset-left`, with the pane to open. For a
  system database service this is where the root action of 6.5 may help.
- `unknown`: the database could not be read, or was `may-be-behind`. The result is `done` with
  detail "macOS took the reset; Preen could not check it".

### 6.5 Through the root helper

Only if hand test H3 shows that the person's `tccutil` run leaves rows of system database services.
A new typed action of the root engine, in the style of root helper section 10:

| Action | Arguments | What it does |
|---|---|---|
| `reset-permission` | `bundle_id`, `service` | `/usr/bin/tccutil reset <service> <bundle_id>` as root |

The root engine checks from scratch: the gate; the service is on a fixed list of system database
services (Accessibility, ScreenCapture, ListenEvent, PostEvent, SystemPolicyAllFiles,
DeveloperTool, SystemPolicySysAdminFiles); the id has the id shape, is not `com.apple.`, not Preen's,
not protected; an installed bundle with that id exists in an app root and is the bundle the request
names by its key, read through handles. The window shows its own confirmation ("Reset <permission>
of <app> for every user of this Mac?"). Without a ready helper the row says "remove it in System
Settings" with the button, and the command line prints the `sudo preen root reset-permission` line.

Root's `tccutil` resets the service for every user of the Mac. For the services above that is the
same thing, since they are kept once for the whole Mac. No other service is ever reset as root.

### 6.6 Login and background items in an uninstall

- Launch agents of the app in `~/Library/LaunchAgents` (the `launch-agent` part): the executor
  stops the job before the move when launchd reports it loaded from that plist (startup 5.4 steps 2
  and 3). A failed stop moves nothing. This fixes a gap of part 4 and applies to every uninstall,
  with or without "Permissions and settings".
  Job control is always wired, so this holds for every run that moves a launch-agent part: an
  older window that sends no `quit_apps`, a `--reset`, and a leftovers plan included. It is safer,
  because a loaded job would otherwise start its program again from a plist that is gone. A golden
  (`uninstall/job-oldclient`) covers the older window.
- App services and login helpers inside the bundle: stopped in the quit phase (4.3 step 6) or, if
  the app was not running, in step 3 of 6.2. They cannot start again once the bundle is gone. The
  record in macOS's Login Items list may remain; the Startup module will show it as broken ("its app
  is gone"). The result lists it with the Login Items button.
- Launch daemons and privileged helpers: unchanged; the bundle is `needs-admin` (part 5).
- No `launchctl disable` is written for an uninstall: the plist and the program are gone, and
  launchd overrides outlive their items (startup 5.4).

### 6.7 Left to System Settings

Each such row is listed in the confirmation under "Left for you in System Settings" and in the
result with a button. In an uninstall these are, when found: Location Services, Notifications,
Local Network (always listed as "check", since it cannot be read), the Open at Login entry, the
Login Items record, system extensions, VPN configurations, permissions whose client is a path,
"can be controlled by" Automation rows, and any TCC service that is not on Apple's documented list.

### 6.8 Reset permissions of an app that stays installed

Its own action, not part of a clean:

- Request `permissions_reset`: `snapshot`, `app` (the row's app key), `services` (keys from the
  snapshot's rows of that app), `dry_run` (required). Every check of 6.1 and 6.3 is made again on a
  fresh read; a service no longer present is `gone`; one not in the snapshot is refused.
- The app does not need to be quit. The confirmation says: "<App> will ask again the next time it
  needs these. Until you allow them again, it may not work fully."
- Result per service as in 6.4, event `permissions_reset_done`.
- One app per action. No "reset all apps", no reset by service across apps (open point 6).

### 6.9 What never happens

- A privacy database, `clients.plist`, `ncprefs.plist`, launchd's files or the background task store
  is never written, copied, moved or replaced. `sfltool resetbtm` only as the confirmed Startup reset of the phase 1 design (`2026-12-03-phase1-trust.md`,
  section 2), never `sfltool clear` or `resetlist`, no `tccutil reset` without a
  bundle id, no `systemextensionsctl uninstall`, no `profiles remove`.
- No reset for an id that is not the app's own (6.1), and none for an app the person did not name.
- Root never reads or resets a person's database.

## 7. Protocol (additive, version stays 1)

- `hello`: capabilities `quit-to-uninstall` and `permissions`. Without them the window keeps
  today's behaviour.
- `plan` request: `quit_apps` (app keys), `settings_apps` (app keys whose "Permissions and
  settings" part is ticked; an app key here needs its bundle in the plan).
- `plan_ready`: `quits` (per app: name, what runs, applications to quit, jobs to stop, `refused`
  and reason); `settings` (per app: `reset` entries with plain name and service key, `stop` entries
  with label, `left` entries with plain name and pane key). An accepted item may carry
  `needs_quit: true`.
- `execute` request: `quit_apps` and `settings_apps`, equal to the plan's. New error codes
  `quit-mismatch`, `settings-mismatch`; both spend the plan.
- Events during a run: `quit_done` (the existing body plus `plan` and `app_key`), `quit_pending`
  (4.4), `settings_done` (per app: each reset with `gone`, `still-there` or `unknown`, each stop,
  and the `left` rows with pane keys).
- `quit_pending` carries `pending`, a number that grows with each question of the engine, and
  `expires_in_seconds`, the time left of the window (a Try Again does not renew it).
- Request `quit_decision`: `plan`, `app_key`, `pending`, `decision` (`force`, `try-again`, `skip`).
  An answer without `pending`, or with a number that is not the waiting question's, is refused as
  `no-pending-quit`, so a late or repeated answer to the first question never decides the second.
- New result reasons: `quit-refused`, `this-session`, `changed` (already used), `reset-left`.
- Requests `permissions` and `permissions_reset`; events `permissions` and
  `permissions_reset_done`.
- Pane keys are words (`camera`, `screen-recording`, `login-items`, ...). The app maps them to its
  own fixed URLs (section 9). The engine never sends a URL.

## 8. Command line

| Command | What it does |
|---|---|
| `preen permissions` | Per app: each permission and setting, its state and how it is removed. `--by-service` lists by permission ("which apps can record the screen"). `--app NAME`, `--service NAME`, `--json` |
| `preen permissions reset NAME` | Dry run: what would be reset for that app, each with its `tccutil` line |
| `preen permissions reset NAME --apply` | Asks yes at the terminal; `--yes` stands for it (the app asks again next time; nothing is deleted) |
| `preen clean applications --app NAME` | As today; when the app runs, the dry run says what would be quit and stopped |
| `... --app NAME --apply` while it runs | Refused with exit 2 and "NAME is running; add --quit to quit it first" |
| `... --app NAME --apply --quit` | The confirmation adds "NAME will be asked to quit". `--yes` stands for the polite quit, as for `preen memory quit`. A still-running app asks at the terminal: Force Quit, Try Again or Skip; Force Quit is typed, never `--yes`. Without a terminal it is Skip |
| `... --keep-settings` | Leaves permissions and settings; default is to remove them with the app |
| `... --yes` | Only with `--apply --quit`; otherwise a usage error |

The yes to quit also names the reset ("It will also reset the permissions of ..."); a run that asks
no yes prints the same line on stderr. A never-auto item of an app that `--quit` will quit is
asked about one at a time, like any other. The question about an app that stayed has a window of
two minutes, says so, and ends with "no answer in 2 minutes: <app> skipped". With `--json` every
decline goes to stderr.

## 9. Window

### 9.1 Permissions in the Applications module

- The opened row of an app gets a section "Permissions and settings": each row with its plain name,
  state (Allowed, Denied, Limited, Has settings, Unknown), and either "Removed with the app" or a
  button "Open in System Settings". A button "Reset Permissions…" opens the action of 6.8.
- A filter "Permissions" next to All, Unused, App Store, Leftovers: a list sorted by permission.
  One section per permission ("Screen Recording: 4 apps"), the apps in it by name, each with its
  state. Sections "Apps no longer installed" and "Not tied to an app". A permission whose source is
  unknown shows its section with the reason, never an empty list.
- No Full Disk Access: a banner with the reason and the existing button.

### 9.2 Uninstall of a running app

- The uninstall tick of an app whose bundle is blocked `owner-running` is no longer disabled when
  the engine has `quit-to-uninstall`. It shows a "Running" chip and "will be quit first". The plan
  decides; if it refuses (`quit-refused`, `this-session`, another app runs), the tick shows that
  reason, as today.
- Ticking an app also ticks "Permissions and settings" under it. It can be unticked.
- Confirmation, for each app that runs: title "Quit and uninstall <App>?" when one app, or the
  existing title with a line per app. Lines: "<App> is running. Preen will ask it to quit, the way
  Quit in the Dock does. If it has unsaved work it may ask you to save it." Then what will be
  stopped: "Its login item <label> will be stopped." The main button reads "Quit and Uninstall"
  (or, for a permanent run, the permanent-delete button text with "Quit and" before it).
- The part "Permissions and settings" in the confirmation: "Reset: Camera, Screen Recording,
  Accessibility" and "Left for you in System Settings: Location Services, Notifications".
- During the run: "Asking <App> to quit…". On `quit_pending`: the card of 4.5 with Try Again, Force
  Quit… and Skip <App>. Force Quit… opens its own confirmation.
- Done: per app as today, plus "Permissions reset: …", "Could not be checked: …" and the left rows
  with their buttons.

### 9.3 Opening System Settings

One file, `PreenUI/PrivacySettings.swift`, holds a fixed table from pane key to URL constant, and the
one call `NSWorkspace.shared.open(url)` on a value of that table. Login Items keeps
`SMAppService.openSystemSettingsLoginItems()` in its file. `check-sources.sh` allows the call there
and nowhere else, and refuses any URL in that file that does not start with
`x-apple.systempreferences:`. A key the table does not know opens the Privacy and Security page.

## 10. Records

- Quit: the existing `quit` record gains `plan` and `app_key` (left out when empty) and `via`
  (`memory` or `uninstall`). Asked line before each request, outcome after, as today.
- Job stop: the existing `startup` record, action `stop`, with `plan`.
- New kind `permission`: time, `plan` or `snapshot`, action `reset`, app name, `app_key`, bundle id,
  service, `via` (`person` or `root`), the argument list run, exit status, `verified` (`gone`,
  `still-there`, `unknown`), state (`asked`, `done`, `failed`, `refused`, `skipped`), reason, detail.
  Asked line before each `tccutil` run; if it cannot be written, nothing runs and the run stops.
- The run line gains `quits` and `settings` counts.
- A dry run writes no asked line.
- `preen log` shows the new kind and fields; old lines still read.

## 11. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| A running app during removal | Guides say it may ask to quit apps during cleaning and warn about unsaved files; the uninstaller's page does not document it | Quit and uninstall in one confirmation; polite first; Force Quit as a second yes | https://setapp.com/how-to/completely-uninstall-annoying-macos-apps ; https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Helpers that start again | Its own helpers restart when force quit (user reports) | Launch agents of the app are stopped through launchd, not quit, so they do not come back | https://forums.macrumors.com/threads/cannot-kill-cleanmymac-x.2340857 |
| Where permissions are shown | Protection, then Application Permissions: groups by permission, each with its count of apps; urgent ones (camera, microphone, recent) as tiles | A Permissions filter in Applications, sections by permission with counts; also per app in its row | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Removing a permission | Select one or all, Revoke; how is not documented | One app at a time, reset with `tccutil`, read back; what cannot be reset opens System Settings. No "all" | same |
| Permissions on uninstall | Not documented | Removed with the app by default, as the owner asked; listed in the confirmation | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| App Store edition | Cannot manage app permissions | Not applicable | https://macpaw.com/support/cleanmymac-x/knowledgebase/privacy |

These rows move into foundation section 17 when the work is built.

## 12. Safety summary

- Preen quits an app only inside an uninstall the person confirmed for that named app, polite first,
  and never an app on the never list, Apple's, Preen's, a protected app, or anything above the
  engine.
- Nothing of an app is removed while anything of it runs. A failed quit removes nothing.
- One plan, run once; the quit and settings choices are restated by `execute`; a mismatch spends the
  plan.
- Privacy databases are read only, by a checked file, with a fixed list of queries; an untested
  schema is `unknown`.
- Permissions are reset only through `tccutil`, only for the app's own ids, only for named services,
  and checked afterwards.
- Every quit, stop and reset is in the operations log, asked before and outcome after.
- Every existing rule of parts 4 and 5, memory, startup and permanent delete holds.

## 13. Tests

No test reads a real privacy database, `clients.plist` or `ncprefs.plist`, runs `tccutil`,
`launchctl`, `systemextensionsctl` or `scutil`, or quits a real app.

- Reader: test databases built by the test in a temporary folder with the version 37 schema, and
  variants: version 36 and 38, a missing column, a column of another type, unknown `auth_value`,
  `client_type` 1, Automation targets, 20,001 rows, a link instead of the file, a file owned by
  another user (seam), a file replaced during the read (seam), a `-wal` file present, not a
  database. Each gives the expected rows or `unknown` with its reason. A test proves the reader
  prepares only the fixed statements and opens read only (a write attempt through the handle
  fails).
- Plists and command output: hand-written fixtures in the shapes of section 3, and for each a
  broken form that must give `unknown`. Nothing is pasted from a real Mac.
- Tie rules: exact ids, nested ids, shared nested ids, path clients, gone apps with a complete and an
  incomplete index.
- `tccutil` runner behind a seam: the exact argument lists, exit statuses, the failure text, the
  timeout, refusal of `All` without an id, of `com.apple.`, of Preen's and protected ids, of
  unknown services, as root.
- Quit phase, on memory's and procs' seams: the running set rules; each never rule; ancestors;
  accessory apps; nested apps; the order (asked, quit, stop, re-check); `gone`; still running then
  `force`, `try-again`, `skip`, timeout; force only after still running; changed pid; reopened app;
  a helper that stays; another app running from a shared part; no item touched before the phase
  ends; dry run quits nothing.
- Plan: `needs_quit` marking; `quit_apps` without the bundle refused; mismatch errors spend the plan;
  a `trash` plan without the new fields is identical to today's (golden).
- Executor order of 6.2, including a failed part (no reset), a failed bundle after the reset, a
  permanent run, and the launch-agent stop before the move.
- Read back: `gone`, `still-there`, `unknown`.
- Root action: as part 5, with the effective user behind a seam.
- Protocol goldens, command line goldens, window tests against recorded streams, and
  `check-sources-test.sh` cases for the settings file.

## 14. Hand tests that need the owner

Each changes something on the reference Mac or needs Preen with Full Disk Access. Until run, the
feature is "built, not run".

| # | Test | Command or steps | Pass |
|---|---|---|---|
| H1 | Read the databases | Preen.app with Full Disk Access; `preen permissions --json` through the app's engine, or the window's Permissions filter | Both databases `ok`, version 37, rows match System Settings by eye; journal modes noted; the person's database path confirmed |
| H2 | Reset a person's database service | A test app built by the check asks for Camera; the owner allows it; `preen permissions reset <test app> --apply` | Read back `gone`; System Settings no longer lists it |
| H3 | Reset a system database service as the person | The same test app gets Screen Recording from the owner; reset as in H2 | Decides whether 6.5 is needed |
| H4 | Reset after the bundle is in the Trash | Move the test app to the Trash by hand, then `tccutil reset Camera <test id>` | Decides open point 1 |
| H5 | Quit and uninstall with unsaved work | A test document app with an unsaved document; `preen clean applications --app <test app> --apply --quit` | Still running, Try Again after saving, then uninstalled; four quit lines in the log |
| H6 | Force Quit path | The test app ignores the quit request | `quit_pending`, typed force, then uninstalled |
| H7 | A kept-alive agent | The test app installs a `KeepAlive` agent in `~/Library/LaunchAgents` | Stopped before the move, does not come back |
| H8 | System Settings pages | Each button of 9.3 | Each opens its page on macOS 27, or the fallback |
| H9 | A menu bar app | Uninstall of a small menu bar app the owner names | Accessory app quit politely; open point 2 |
| H10 | The engine's own terminal | From a shell inside the terminal app, `preen clean applications --app <that terminal app> --quit` (dry run) | `quit-refused`: the engine's own ancestor is never quit |

## 15. Known gaps

1. Local Network permissions cannot be read; only a "check" row and the button.
2. Location Services and Notifications are read from private files and cannot be removed by Preen.
3. Open at Login entries and Login Items records of gone apps stay until removed in System Settings.
4. Path clients (command line tools) and "can be controlled by" Automation rows are not reset.
5. Content filters, DNS proxies, kernel extensions and profiles are not tied to apps.
6. Permissions of apps that are already gone cannot be reset with `tccutil`; they are listed with a
   button.
7. The Screen Recording approvals in `group.com.apple.replayd` are not read.
8. A helper process that is neither an application nor a launchd job and does not end with its app
   blocks the uninstall; Preen sends it no signal.
9. A person's database read with `immutable=1` may lag a few minutes when its log is not empty.
10. Each new macOS version needs its schema version added to the tested list before permissions show.

## 16. Open points

1. Order of the reset. The brief says after the app's files are gone; `tccutil` needs the bundle on
   disk. Recommendation: reset after the parts and right before the bundle (6.2). Move it after the
   bundle for Trash runs only if H4 shows it works there.
2. Accessory apps. Memory quits only regular apps. Many apps people uninstall live in the menu bar.
   Recommendation: allow accessory apps in the uninstall flow only, with the same identity checks.
3. Reset (keep the app) of a running app. Recommendation: no quit; the person quits it, as today. A
   reset leaves the app, so the app may write its data again at once.
4. Journal mode of the person's database. Recommendation: `immutable=1` and "may be a few minutes
   behind" as designed; if H1 shows the database is not in WAL mode, plain `mode=ro`.
5. `tccutil reset All <id>` when the app's rows could not be read. Recommendation: yes, still scoped
   to the one id, and said in the confirmation.
6. Reset of one permission across many apps from the Permissions list (CleanMyMac's "select all").
   Recommendation: not in this version; one app per action.
7. Root reset (6.5). Recommendation: build it only if H3 shows rows left behind.
8. Untested schema versions. Recommendation: show `unknown` until a version is tested, even when the
   columns match.

## 17. Sources

Read on 2026-11-15.

- Apple, Resetting access to protected resources in macOS:
  https://developer.apple.com/documentation/xcode/resetting-access-to-protected-resources-in-macos
  (service names; one bundle id; `sudo` for all users).
- `tccutil(1)` and `tccd` on the reference Mac (sections 3 and 5).
- Apple forum, `tccutil` reset does not remove items, "No such bundle identifier":
  https://developer.apple.com/forums/thread/724635
- Apple forum, no supported reset for Location (Apple's engineer):
  https://developer.apple.com/forums/thread/757858
- Apple forum, Local Network privacy is not TCC: https://developer.apple.com/forums/thread/766270
- Eclectic Light, Privacy: what TCC does and doesn't:
  https://eclecticlight.co/2023/02/10/privacy-what-tcc-does-and-doesnt/
- Eclectic Light, Local network privacy is getting better (macOS 27.2):
  https://eclecticlight.co/2026/10/22/local-network-privacy-is-getting-better/
- MacPaw, Manage app permissions: https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions
- MacPaw, Uninstaller: https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller

## Rulings on the open points

The lead settled the open points on 2026-11-15, each as recommended:

1. The reset runs after the app's data is removed and just before the bundle goes. It moves after
   the bundle for Trash runs only if hand test H4 shows `tccutil` still works then.
2. Menu bar apps may be quit in the uninstall flow only, with the same identity checks.
3. A reset of a running app (data only, the app stays) does not quit it. The person quits it.
4. The person's database is opened so that nothing is written, and the window says the list may be
   a few minutes behind.
5. An app whose permissions cannot be read gets `tccutil reset All <id>` for that one id, and the
   confirmation says so.
6. Resetting one permission across many apps is not in this version.
7. The root reset is built only if hand test H3 shows entries left behind.
8. A layout version that was not tested shows "unknown", even when the columns match.

## Status

Written 2026-11-16.

Built and committed: U1 to U11 of [the plan](../plans/2026-11-15-uninstall-and-permissions.md): the
privacy databases and the other sources, the quit for an uninstall, stopping an app's jobs, the
records, the reset, the plan and the executor, the engine and the protocol, the command line, the
Permissions list and the Quit and Uninstall flow of the window, and the papers (README and the
foundation's section 17). The pictures of U9 and U10 come from `make screens` (the tests in
`UninstallScreenTests.swift`, named `u9-*` and `u10-*`).

Not built: U12, the root reset. It is built only if H3 shows entries left behind. U13, the check on
the reference Mac, is open.

The hand tests of section 14 are all "built, not run". Each needs the owner, or Preen with Full Disk
Access, and changes something on the reference Mac. `TESTAPP` stands for a small test app that
asks for the permission named in the row; the owner names it when he runs the test.

| # | Exact command or steps | Status |
|---|---|---|
| H1 | `preen permissions --json` through the engine of Preen.app with Full Disk Access, or the Permissions filter of the window | built, not run |
| H2 | `preen permissions reset TESTAPP --apply` after the owner allowed Camera for TESTAPP | built, not run |
| H3 | `preen permissions reset TESTAPP --apply` after the owner allowed Screen Recording for TESTAPP, run as the person | built, not run |
| H4 | Move TESTAPP to the Trash by hand, then `tccutil reset Camera TESTAPP-BUNDLE-ID` | built, not run |
| H5 | `preen clean applications --app TESTAPP --apply --quit`, with TESTAPP holding an unsaved document | built, not run |
| H6 | `preen clean applications --app TESTAPP --apply --quit`, with TESTAPP ignoring the quit request; type the Force Quit answer | built, not run |
| H7 | `preen clean applications --app TESTAPP --apply --quit`, with TESTAPP having put a `KeepAlive` agent in `~/Library/LaunchAgents` | built, not run |
| H8 | Press each "Open in System Settings" button of section 9.3 in the window | built, not run |
| H9 | `preen clean applications --app MENUBARAPP --apply --quit`, with MENUBARAPP a small menu bar app the owner names | built, not run |
| H10 | From a shell inside the terminal app: `preen clean applications --app TERMINALAPP --quit` (dry run, no `--apply`) | built, not run |

Every command above is a dry run or a read, except H2 to H7, H9 and the `tccutil` line of H4. Those
change the Mac and need the owner's yes. A command with `--apply` is run by the owner only.
