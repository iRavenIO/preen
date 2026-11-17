# Part 8 design: the permissions of every app, Startup extended, and uninstalling every app

Date: 2026-11-17
Status: design, nothing built
Builds on: [uninstall and permissions](2026-11-15-uninstall-and-permissions.md) sections 4 to 10,
[root helper](2026-11-15-root-helper.md) sections 5, 6, 9, 10, 11 and 16, "R6 and R7 as built",
[root relay](2026-11-17-root-relay.md), [startup](2026-11-15-part6-startup.md),
[part 4](2026-11-14-part4-applications.md) sections 4 to 6, [part 5](2026-11-14-part5-root.md) sections 3 to 5
Plan: [../plans/2026-11-17-part8.md](../plans/2026-11-17-part8.md)

## 1. Goal

The owner asked for three things (his words, translated):

1. "I want Preen to find the permissions of every single app on the Mac, and to remove them automatically from
   Settings when we uninstall. Have all permissions."
2. "Extend the Startup section and add all these features."
3. "Some applications cannot be uninstalled. Why? If it can be done, fix that too, so that we can remove all apps."

In short:

- **A. Permissions.** Preen reads every privacy grant it can read: the person's grants (now found again on macOS
  27, section 3.1), the system's grants, and the other per-app settings the uninstall design reads. It shows them
  per app and in a new group "Leftover permissions" for apps and tools that are gone. It removes them only with
  `tccutil reset <service> <bundle id>`, Apple's supported tool, one app at a time.
- **B. Startup.** The launch daemons and agents in `/Library` become things the person can switch off, switch on
  and, when broken, remove, through the helper and part 5's root actions. Each row says who signed its program and
  what the program or its app may do ("starts at login and has Full Disk Access"). The background items as macOS
  lists them are shown read only, in a later version.
- **C. Uninstall.** Every app that macOS lets an administrator remove can be uninstalled from Preen: root-owned
  bundles, apps with launch daemons and privileged helper tools, iPhone and iPad apps. Apps macOS itself keeps
  (Safari, the apps in `/System/Applications`) are listed with a plain reason and never offered. Apps with a
  system extension get clear steps, because macOS offers no supported way for another program to remove one.

Every rule of the existing designs holds. Where this document widens Preen's reach, section 6.4 and section 8 say
why it stays safe.

## 2. What exists

| Area | Today | Where |
|---|---|---|
| Privacy reader | Reads the person's database at `~/Library/Application Support/com.apple.TCC/TCC.db` and the system database, read only, schema version 37 only, fixed queries | `core/perms/tcc.go`, `sqlite.go` |
| Other sources | Location Services (`clients.plist`), Notifications (`ncprefs.plist`), system extensions (`systemextensionsctl list`), VPN (`scutil --nc list`), profiles, startup rows | `core/perms/sources.go`, `plists.go`, `cmdtext.go` |
| Ties | Sections `app`, `gone` ("Apps no longer installed"), `untied`; path clients tied by the outermost bundle | `core/perms/tie.go` |
| Reset | `tccutil reset <Service> <id>` as the person, per service; `reset All <id>` when rows cannot be read; read back | `core/perms/reset.go`, `resetall.go` |
| Startup | Rows of `~/Library/LaunchAgents`, `/Library/LaunchAgents`, `/Library/LaunchDaemons`, app services, login helpers; person actions disable, enable, remove for the person's own agents | `core/startup` |
| Root actions | `stop-daemon`, `disable-daemon`, `enable-daemon`, `remove-system-file`, `free`; the root mover and Restore | `core/root` |
| Helper | Ops `hello`, `scan`, `plan`, `execute`, `cancel`, `moves`, `restore`, `finish`, `free`, `exit`. Ops `startup`, `startup_change`, `read` are decoded and answer `unsupported` | `core/helper/proto.go`, `handler.go` |
| Relay | `root_call`, `root_event`, `root_reply`; ops scan, plan, execute, cancel, free, moves, restore | `core/serve`, design root relay |
| Root entries | Cleanup only: system caches, system logs, system crash reports | `core/catalogue/entries/system-places.yaml` |
| Allow-list | Already holds `/Applications` (depth 1 to 2, shape app), the four folders of part 5, the system privacy database (read only), the receipts (read only) | `core/paths/rootlists.go` |
| Bundle refusals | `no-id`, `apple`, `protected`, `needs-admin` (not owned by the person, folder not writable, holds a launch daemon or privileged helper), `system-extension`, `other-device`, `owner-running` (now quit first) | `core/scanner/apps.go`, `core/plan/bundle.go` |
| Root-owned bundle without daemon or extension | Through the Finder (`Recycle`), built, not run | part 5 section 3 |

R5 of the root helper plan is not built: no root entry of the Applications module, no root startup snapshot.

## 3. Findings on this Mac (read only, 2026-11-16)

macOS 27.2.1 (26B131). Read from a session without Full Disk Access, as the person. Nothing was changed. No
`sudo`. The only `sfltool` run was the bare command, which prints its usage.

### 3.1 Where the person's privacy grants are on macOS 27

Found. The person's `tccd` (`/System/Library/PrivateFrameworks/TCC.framework/Support/tccd`, started with no
argument, owned by the person) holds one database open, as file descriptor 3:

```
/private/var/containers/Data/ProtectedSystem/<UUID>/Data/Library/Application Support/com.apple.TCC/TCC.db
```

| Fact | Seen |
|---|---|
| How it was found | `lsof -p <pid of the person's tccd>`, as the person. No root needed |
| `<UUID>` | One per person and Mac, upper-case 8-4-4-4-12 form. The folders were made on 2026-11-14 14:27, the time of the macOS 27 upgrade |
| `/private/var/containers`, `Data`, `ProtectedSystem` | Owned by root, mode `drwxr-xr-x` |
| `<UUID>` and every folder below it | Owned by the person, mode `drwx------` |
| `TCC.db` | Owned by the person, `-rw-r--r--`, 262,144 bytes, changed the same minute as the system database |
| `TCC.db-wal`, `TCC.db-shm` | Not there, for either database. The databases are most likely not in write-ahead log mode (not verified: a `-journal` file may come and go) |
| `<UUID>/.com.apple.containermanagerd.metadata.plist` | Owned by root, mode `-rw-------`: the person cannot read which container this is |
| Listing `ProtectedSystem` or any folder below it | "Operation not permitted" without Full Disk Access |
| Opening `TCC.db` for reading | "Operation not permitted" without Full Disk Access. With Full Disk Access: not verified (hand test H-A1) |
| `stat` of the known path | Works without Full Disk Access (owner, mode, size, time) |
| Strings in `tccd` | "Failed to migrate", "Failed to remove legacy directory", "container identifier is", `checkTccPathDataVaulted`, `checkDataVaultRequired`. `tccd` moves the old folder into a container managed by the system and removes the old one. Whether the container is a data vault (which Full Disk Access does not open) is not verified |
| A trap | A second process named `tccd`, owned by the person, runs from the iOS simulator runtime (`/Library/Developer/CoreSimulator/.../RuntimeRoot/System/Library/PrivateFrameworks/TCC.framework/Support/tccd`). Finding `tccd` by name would pick the wrong one |

So the reader can find the person's database without root, by the open files of the person's own `tccd`.
Whether Full Disk Access is enough to read it is the one open fact (H-A1). If it is not, the window says "not
readable on this macOS" (section 4.2).

### 3.2 The system database

`/Library/Application Support/com.apple.TCC/TCC.db` is still there: root, `-rw-r--r--`, 151,552 bytes, changed
at the same minute as the person's database, so it is live. `REG.db` sits next to it. The root `tccd` runs as
`tccd system`; its open files need root to list (H-A0 confirms the path). The helper's `hello` says it can open
the folder (root helper T2).

### 3.3 Background items: the store and `sfltool`

| Fact | Seen |
|---|---|
| Store folder | `/private/var/db/com.apple.backgroundtaskmanagement`, root, `drwxr-xr-x`; listing and reading: "Operation not permitted" |
| Store files (found by `stat` of guessed names) | `BackgroundItems-v9.btm` (2024), `-v13.btm` (2025), `-v16.btm` (last changed 2026-11-14, before the upgrade), `-v18.btm` (859 bytes, changed now). Four layout versions on one Mac in two years; on macOS 27 the live file is tiny, so the data may have moved again (not verified) |
| `sfltool` usage | `sfltool csinfo|dumpbtm|archive|clear|resetbtm|resetlist|list|list-info [options]`. Its manual page (2012) documents only `archive` |
| `sfltool dumpbtm` | Needs root (not run). Its text form is not documented by Apple; public reports show records per user id with Name, Developer Name, Type, Flags, Disposition, Identifier, URL, Executable Path, Bundle Identifier, Parent Identifier and associated bundle ids (not verified on macOS 27: H-B2) |
| Destructive verbs | `clear`, `resetbtm`, `resetlist` reset macOS's whole list. Never run |

### 3.4 launchd and the folders under `/Library`

| Fact | Seen |
|---|---|
| `/Library/LaunchAgents` | Empty |
| `/Library/LaunchDaemons` | One plist, of a command line tool with no app |
| `/Library/PrivilegedHelperTools` | Three tools, all root, `-r-xr--r--`. Two belong to apps no longer installed; one belongs to an installed app (zoom) and has no plist in `/Library/LaunchDaemons` and no job in `system` |
| `launchctl print system` (works as the person) | Non-Apple jobs: Preen's helper, the command line tool's daemon, and three jobs of Karabiner-Elements. Karabiner's daemons are app services registered from a bundle inside `/Library/Application Support/org.pqrs/...`, not from `/Library/LaunchDaemons` |
| Overrides in `system` | 17 labels, most of apps that are gone |

### 3.5 Five root-owned apps of different kinds

`/Applications` holds 54 apps: 35 owned by root, 19 by the person. `/Applications` itself is
`drwxrwxr-x root admin`. Moving a folder to another parent needs write access to the folder itself, so the
person, though an administrator, cannot move a root-owned bundle. Of the 35, about 19 are iPhone and iPad apps
(the `Wrapper` form, no `Contents/Info.plist`), most others carry an App Store receipt, a few came from an
installer package.

| Kind | Example | Outside the bundle | What part 8 must do |
|---|---|---|---|
| Launch daemons | Karabiner-Elements (installer package) | Its receipt lists 233 files in `/Library/Application Support/org.pqrs` (a two-part vendor name) and a hidden app `/Applications/.Karabiner-VirtualHIDDevice-Manager.app`; three jobs run as root from bundles inside that folder | Stop jobs tied by exact rules; the vendor folder is not tied by id (part 5's id rule needs three parts), so it is listed and stays (known gap, later the receipt rule of 6.4.4) |
| Privileged helper tool | zoom.us | `/Library/PrivilegedHelperTools/us.zoom.ZoomDaemon`, named by the app's `SMPrivilegedExecutables`; no plist, no job; not in any receipt | Moved with the app by the id rule |
| System extension | The hidden manager app of Karabiner | `org.pqrs.Karabiner-DriverKit-VirtualHIDDevice.dext`, activated and enabled | Refused with steps (6.6) |
| Plain | An app installed by a package, with a login helper inside the bundle | Only its receipt | Root moves the bundle |
| App Store | Tailscale | A network extension inside the bundle (`IPNExtension.appex`, not a system extension) and a VPN configuration (`scutil --nc list` shows `[VPN:io.tailscale.ipn.macos]`) | Root moves the bundle; the VPN configuration is "left for you in System Settings" |

`systemextensionsctl list` shows 5 extensions. 4 of them belong to apps that are no longer installed and are still
activated.

### 3.6 Apps macOS itself protects

| Sign | Seen | Reliable |
|---|---|---|
| Path | `/System/Applications/*` and `/System/Applications/Utilities/*` on the sealed system volume | Yes |
| Link | `/Applications/Safari.app` is a link to `../System/Cryptexes/App/System/Applications/Safari.app` (the link's own flags `0x88000`) | Yes: a link in an app root is never an app item |
| `restricted` flag (`SF_RESTRICTED`, `0x80000`, read by `stat` with no follow, no `csrutil` needed) | On `/System/Applications/Calculator.app`, `/System/Applications/Utilities/Terminal.app` and the cryptex Safari; not on `/Applications/Xcode.app`, `Numbers.app`, `Tailscale.app` | Yes, set by the system, cannot be set by an administrator while System Integrity Protection is on |
| Volume (`statfs`) | System apps sit on `/` (`sealed, read-only`) or on the Preboot volume (the cryptex); every removable app sits on `/System/Volumes/Data` | Yes |
| Apple apps on the Data volume | Numbers, Pages, Xcode: root-owned, App Store receipt, no flag. macOS lets an administrator remove them | Today refused as `apple` |

### 3.7 Other sources

| Source | Seen |
|---|---|
| Location Services `/var/db/locationd/clients.plist` | Still there, `_locationd`, `-rw-r--r--`, valid plist, changed now |
| Notifications `~/Library/Preferences/com.apple.ncprefs.plist` | Last changed in October 2025: no longer the live store on macOS 27. Reading it shows stale settings |
| Full Disk Access list | Holds apps and command line tools with no bundle id (`node`, `python3.11`, `skhd`, `netmap`), many of them gone |

### 3.8 Installer receipts

`pkgutil --pkgs` lists 94 receipts of Apple and about 70 others, many of apps that are gone. `pkgutil --forget`
deletes the receipt's files as root.

## 4. Part A: the permissions of every app

### 4.1 One model of a grant

Every source becomes rows of one shape, `perms.Grant`. The existing `TCCRow` and `ListedApp` are mapped into it.

| Field | Meaning |
|---|---|
| `service` | Raw name (`kTCCServiceSystemPolicyAllFiles`, `location`, `notifications`, `system-extension`, `vpn`) |
| `service_key` | Apple's short name when it is on Apple's documented `tccutil` list (`SystemPolicyAllFiles`); empty otherwise |
| `name` | Plain name in the window ("Full Disk Access") |
| `client` | A bundle id or an absolute path |
| `client_kind` | `bundle`, `path` or `unknown-kind` |
| `tool` | For a path client: `present`, `missing` or `unknown`, by startup's `programPresent` rule (missing only when an absolute path leads to nothing on the system's own volumes) |
| `state` | `allowed`, `denied`, `limited`, `has-settings` or `unknown` |
| `changed` | Last change, when the source gives one |
| `db` | `person`, `system`, `location`, `notifications`, `extensions`, `vpn` |
| `read_by` | `person` or `administrator` (read through the helper, 4.4) |
| `target` | For Automation: the controlled app's bundle id |
| `tie` | Section (`app`, `gone`, `untied`), `app_key`, match, as built |
| `remove` | `tccutil`, `tccutil-admin` (4.7.4), `with-app`, `settings` with a pane key, or `none` with the reason |

Never selected, logged or sent: `csreq`, `indirect_object_code_identity`, `pid`, `boot_uuid`, `policy_id`, and
any column not named in the uninstall design's 5.2.

### 4.2 The person's database on macOS 27

`perms` gets a locator, `personPlace`, used before the reader opens anything:

1. Find the person's `tccd`: among the processes of the engine's real user id, the one whose executable path
   (`proc_pidpath`) is exactly `/System/Library/PrivateFrameworks/TCC.framework/Support/tccd` and whose parent is
   launchd (pid 1). The simulator's `tccd` has another path and never counts. None: the source is `unknown`,
   reason `not-found`. More than one: `unknown`, reason `ambiguous`.
2. List its open files (`proc_pidinfo` with `PROC_PIDLISTFDS`, then `proc_pidfdinfo` with
   `PROC_PIDFDVNODEPATHINFO`, as `lsof` does as the person). Keep only regular files whose path is exactly one of:
   - the old form: `<home>/Library/Application Support/com.apple.TCC/TCC.db`, where `<home>` is the person's
     home from the user database;
   - the new form: `/private/var/containers/Data/ProtectedSystem/<UUID>/Data/Library/Application Support/com.apple.TCC/TCC.db`,
     `<UUID>` 36 characters, upper-case hexadecimal and hyphens at positions 9, 14, 19 and 24.
   Exactly one such path, or the source is `unknown` (`not-found` when none, `ambiguous` when several). Any other
   path `tccd` holds is ignored and never logged.
3. The path is only a name to open. The reader opens it the way it opens the old path today: from `/` by handles,
   no link in any component (`/private/var`, never `/var`), then:
   - `/private/var/containers/Data/ProtectedSystem`: a folder owned by root, not writable by group or others;
   - `<UUID>` and every folder below it: owned by the person, not writable by group or others;
   - every folder on the device of `/System/Volumes/Data`;
   - `TCC.db`: the existing checks (regular file, owned by the person, not writable by others, identity recorded).
4. The read itself is unchanged: `mode=ro`, `immutable=1`, `PRAGMA query_only`, the fixed statements, the bounds,
   the identity compared after the read (a changed file is `changed`). With no `-wal` file, nothing is behind.
5. The schema version must be on the tested list. Today it is 37. If macOS 27's person database has another
   version, the source is `unknown`, `untested-version`, until a test with that version is added after H-A1.

New reasons and their sentences:

| Reason | Sentence in the window |
|---|---|
| `not-found` (new text) | "macOS keeps your privacy choices in a place Preen could not find just now." |
| `ambiguous` | "macOS showed more than one place for your privacy choices, so Preen does not read any." |
| `no-access` (as today) | "Give Preen Full Disk Access to see them." |
| `vault` | "macOS 27 does not let other apps read your privacy choices. Preen shows what macOS lets it read." Set when Full Disk Access is on (the access probe says granted) and the open still fails with "Operation not permitted" |

The source carries `place`: `legacy` or `container`, so a report says which was read.

The root engine never reads the person's database. The helper has no op for it.

The access probe (`core/access`) may add the container path as one more Full Disk Access probe once H-A1 shows
Full Disk Access opens it.

### 4.3 The system database, as the person

The person's engine reads `/Library/Application Support/com.apple.TCC/TCC.db` itself, as built, when Preen has
Full Disk Access: the file is readable by others and the folder is `drwxr-xr-x`, so privacy protection is the only
gate. Whether that holds on macOS 27 is part of H-A1. If H-A1 shows the person's engine cannot open it while the
helper can, the read moves to the helper (4.4). Until then 4.4 is designed and not built.

### 4.4 Through the helper: `read` with `privacy-system`

Built only if H-A1 shows it is needed (step A5).

- Request: `{"op":"read","read":"privacy-system","apps":["<bundle id>", ...],"gone":true}`. `apps`: at most 200
  ids, each passes `root.CheckID`. `gone`: also the rows for the leftovers view. No path, no service filter.
- The root engine opens the database through its folder's handle with no link, checks it as the uninstall design
  5.1 says (owner root, not writable by others), caps it at 64 MiB, opens it with SQLite read only and
  `immutable=1`, checks the schema version against the tested list and the columns, runs the one fixed `SELECT`,
  compares the identity after the read. It never writes, copies or attaches.
- What leaves the helper: rows whose client is a bundle id in `apps`; rows whose client is a path inside a bundle
  the root engine's own index ties to an id in `apps`; and, with `gone`, rows whose bundle client the root
  engine's own index does not carry and Launch Services does not know (index complete), and rows whose path client
  is `missing`. Nothing else, so the full list of the Mac's grants never crosses the connection.
- Reply `privacy_rows`: `source` (`state`, `reason`, `version`), `rows` (the fields of 4.1 that a database gives),
  at most 2,000 rows (`too-large` beyond).
- `read_by` is `administrator` on these rows.

### 4.5 The other sources

| Source | Change in part 8 |
|---|---|
| Location Services | None. Read only, strict, no supported removal |
| Notifications | On macOS 27 and later the `ncprefs.plist` source is `unknown`, reason `moved`: "macOS 27 keeps notification settings where Preen cannot read them." The pane button stays. Before macOS 27, as built |
| System extensions | Each row also gets `tie`; an extension whose app is gone is a leftover (4.6) |
| VPN | As built; tied by the provider id in brackets |
| Startup | Startup rows keep their own tie (section 5.4 joins the other way) |

### 4.6 Leftover permissions

A new group, shown in the Applications module's Permissions filter and as a section of its Leftovers filter:
"Leftover permissions: grants of apps and tools that are no longer on this Mac."

A row is a leftover when one of these holds:

1. Bundle client in section `gone`: no installed app carries the id, no installed app's id owns it by part 5's
   prefix rule (a helper `com.example.app.helper` of an installed `com.example.app` is not gone), Launch Services
   does not know it, the index is complete (part 4 section 4). With an incomplete index the group shows nothing
   but the reason.
2. Path client with `tool: missing`. A path client whose tool is present but outside every app ("a command line
   tool") is listed in the same group under "Command line tools", not as a leftover.
3. A system extension or VPN configuration whose provider id is in section `gone`.

Apple's ids (`com.apple.`) are never leftovers. Rows with state `denied` are leftovers too: a denial of a gone app
is clutter as well.

### 4.7 Removing

#### 4.7.1 What is removed and how

| Row | How | Where |
|---|---|---|
| Installed app, bundle client | `tccutil reset <Service> <id>` as the person, per service, read back (built) | at uninstall (built), Permissions screen, one app (built) |
| Leftover, bundle client | `tccutil reset <Service> <id>` as the person, if H-A2 shows `tccutil` accepts an id that no installed app carries; otherwise the pane button only | the new action "Reset Leftover Permissions" (4.7.2) |
| Path client, present or missing | Not by Preen. `tccutil` takes a bundle id only. The row opens the right pane | everywhere |
| Leftover system extension | Not by Preen (6.6). The row opens Login Items and Extensions with steps | Leftovers |
| Leftover VPN configuration | Not by Preen. The row opens the VPN pane | Leftovers |
| Location, Notifications, Local Network | As built: the pane | everywhere |

For a path client the window says: "<tool> is a command line tool, so macOS gives no way for Preen to remove it.
Open <Full Disk Access>, select <tool> in the list and press the minus button." The tool's name is the last part
of its path, in the window's text only.

#### 4.7.2 Reset Leftover Permissions

Built only after H-A2 passes. Until then the group is read only with pane buttons.

- Request `permissions_reset_leftovers`: `snapshot`, `ids` (bundle ids from the snapshot's leftover rows), `dry_run`
  (required). At most 50 ids per action.
- Fresh checks per id: the app index is read again and must be complete; no installed app carries the id as its own
  or nested id, or owns it by part 5's prefix rule; Launch Services does not know it; the id passes `CheckID`, is not `com.apple.`, is not Preen's. A
  protected kind's id is allowed here: the tool is gone, nothing of it runs, and the protected rule exists so that a
  running security tool is not weakened.
- Per id, one `tccutil reset <Service> <id>` per service the fresh read still shows; never `All`, since the rows
  could be read (that is how the id became a leftover). Read back per service as in the uninstall design 6.4.
- One confirmation for the action: "Reset leftover permissions of <n> apps that are no longer on this Mac?" with
  each id and its services under a disclosure, and "This cannot be undone. If one of these apps is installed again,
  it will ask again." Button: Reset.
- This is not "one permission across many apps" (ruling 6 of the uninstall design): each id is reset only for its
  own services, and only ids of apps that are gone.
- Records: the existing `permission` kind, action `reset`, `via: person`, with `leftover: true`.

#### 4.7.3 At uninstall

Unchanged (uninstall design 6.2): the reset runs after the app's parts and right before the bundle. Section 6.3 says
where that is when the bundle is root's.

#### 4.7.4 Does any reset need root?

Hand test H3 of the uninstall design decides it, and it is still not run. The rule stays: if H3 shows rows of system
database services left after the person's `tccutil`, the root action `reset-permission` of the uninstall design 6.5
is built (step A6), reached through the helper as a new op `permission_reset` with `app` (an id from the root
engine's own index of that session) and `service` (one of the fixed list of seven system services). Root's `tccutil`
resets the service for every user, which for those seven is the same thing. The window shows its own line in the
confirmation: "As administrator: reset <permission> of <App>." Without a ready helper the row says "remove it in
System Settings" with the pane button. Proof: H3, then H-A3.

### 4.8 What is never done

- Writing, copying, moving or replacing any privacy database, `clients.plist`, `ncprefs.plist` or the background
  items store.
- Granting anything, or opening a pane in a way that grants.
- `tccutil reset <Service>` without a bundle id, or `tccutil reset All` without one. A whole service is never reset
  for everyone.
- Resetting an id that starts with `com.apple.`, or an Automation row where the app is the controlled target.
- Root reading the person's database.
- Any reset as root other than 4.7.4's seven services.

### 4.9 Protocol (additive)

- `hello` capabilities: `permissions-leftovers` (the group), `permissions-leftovers-reset` (only once 4.7.2 is
  built).
- Event `permissions`: each row gains the fields of 4.1 that it did not carry (`client_kind`, `tool`, `db`,
  `read_by`); each source gains `place` (person database only) and the new reasons. A section `leftovers` lists
  row ids.
- Request `permissions_reset_leftovers`, event `permissions_reset_done` (as built, with `leftover: true`).
- New pane keys: `app-management`, `extensions`, `vpn` (if not there), `login-items`.

### 4.10 Window and command line

- Applications, Permissions filter: a section "Leftover permissions" with counts per permission, then "Command line
  tools". A source that is `unknown` shows its sentence, never an empty list.
- Each row: plain name, client (app name, or the tool's name with its path in small text), state, and the button
  of 4.7.1.
- `preen permissions --leftovers` lists the group; `preen permissions reset-leftovers` is a dry run;
  `--apply` asks at the terminal (`--yes` stands for it, as for `permissions reset`).

## 5. Part B: Startup, extended

### 5.1 Who lists what

| Rows | Without a ready helper | With a ready helper |
|---|---|---|
| `~/Library/LaunchAgents`, app services and login helpers of the person | The person's engine (as built) | The same |
| `/Library/LaunchDaemons`, `/Library/LaunchAgents` | The person's engine lists them (they are readable), `change: administrator`, the `sudo preen root` line and Set Up | The root engine's snapshot replaces these rows (`by: administrator`); actions run as root |
| App services in the `system` domain (an app's daemon registered by `SMAppService`) | The person's engine (as built) | The same rows, plus the root facts of 5.3 |
| Background items as macOS lists them | Not listed; a note and the Login Items button | Read only, from the helper (5.5), in a later version |

One line why the person's engine keeps listing `/Library` rows: the folders and `launchctl print system` are
readable by everyone, so the person sees the same list with or without the helper; only the actions need root.

### 5.2 Root rows through the helper

The root engine builds its snapshot with the same `core/startup` code, in a mode for the two folders only:

- `startup.SystemRows(ctx, person)`: the plists directly in `/Library/LaunchDaemons` and `/Library/LaunchAgents`,
  read as root (a plist the person cannot read is read too), with the parse, the secret-dropping rule, the app tie
  rules 3.3 (from the root engine's own app index), the locks of startup section 6, and launchd state from the
  fixed forms. For an agent of `/Library/LaunchAgents`, the domain is `gui/<uid>` with `<uid>` the person's user
  id from `root.Person`, never from a request.
- Fields per row: those of `startup.Row`, plus `signed_by` and `signature` (5.3) and `actions` (5.6).
- Snapshots: at most eight per person, 15 minutes, ids made by the root engine and bound to the person, as sessions
  are.
- The helper answers op `startup` with `startup_rows`. Bounds: at most 1,000 rows; a row's strings within the
  helper's bounds.

### 5.3 Signed by

A new package `core/codesig`, used by `startup` and later by Restore (6.8):

- `codesig.Program(path)`: opens the program file with no link, checks it is a regular file, and asks the Security
  framework for the static code's signing information without validating resources
  (`SecStaticCodeCreateWithPath`, `SecStaticCodeCheckValidity` with `kSecCSDoNotValidateResources`,
  `SecCodeCopySigningInformation`).
- It returns `signature`: `apple` (an Apple anchor), `developer-id`, `app-store`, `ad-hoc`, `unsigned`, `broken`,
  `unknown`; and `signed_by`: the organisation of the leaf certificate, the same developer name System Settings
  shows in Login Items. The team id is not shown in the window and is not logged.
- Bounds: one program at a time, 2 seconds per program, 200 programs per snapshot (then `unknown`).
- A program inside an app bundle is checked as part of its bundle (`SecStaticCodeCreateWithPath` on the bundle,
  resources not validated).
- It only reads. It never changes a signature, an attribute or a quarantine flag.

`apple` adds the lock `apple` to a row whose label is not Apple's but whose program is Apple's.

### 5.4 What an item can do

Each row shows the privacy grants of its program and of its app, from part A:

- `program`: grants whose path client equals the row's program (or script, for an interpreter);
- `app`: grants whose bundle client is the row's app id (rules 1 to 4 of startup 3.3 tied it).

The join is made in `core/engine`, from the startup snapshot and a permissions snapshot taken in the same request,
by exact equality only. Shown first: Full Disk Access, Accessibility, Input Monitoring, Screen Recording, App
Management, Developer Tools, Camera, Microphone. The row reads, for example: "Starts at login. Its program has Full
Disk Access." or "Runs as administrator. Its app has Accessibility." When the permissions source is `unknown`, the
row says "What it may do: unknown (Give Preen Full Disk Access)". Grants are shown, never changed from the Startup
screen; the row links to the app's Permissions.

### 5.5 Background items as macOS lists them (later version)

- The helper runs `/usr/bin/sfltool dumpbtm` as root: absolute path, the binary vetted (regular, root, not writable
  by others, on the sealed volume, carries the `restricted` flag), argument list exactly `["dumpbtm"]`, fixed empty
  environment, no shell, 10 seconds, output capped at 4 MiB. It becomes the fourth program the root engine may start
  (root helper 6.6 lists `launchctl`, `purge`, `tccutil`).
- A strict parser keeps only the records of the person's user id and of the system section; other users' records are
  dropped inside the helper, before anything is kept. Per record: name, developer name, type (one word of a fixed
  table: app, login item, agent, daemon, legacy agent, legacy daemon, developer, spotlight, quicklook; anything else
  `unknown`), disposition (`enabled`, `allowed`, `visible`, `notified` as yes or no), identifier, bundle id, parent
  id, associated bundle ids, the program path, and `managed` when the flags say an organisation manages it. Never the
  UUID, never an argument.
- Any line the parser does not know makes the whole source `unknown`, never partial rows. The fixtures come from the
  shape the owner pastes in H-B2, values masked.
- Shown read only, as a fourth section "As macOS lists them", each with "Open Login Items". Items whose program is
  missing are marked broken; macOS removes a legacy item's record when its plist goes (not verified on macOS 27).
- Never `sfltool clear`, `resetbtm`, `resetlist`, `archive`, and nothing writes the store.
- Format stability: poor. The store's layout went through versions 9, 13, 16 and 18 on this Mac in two years, and
  the text form is not documented. The parser is tied to tested macOS versions, like the privacy schema.

### 5.6 Actions

Every action keeps startup section 6: a snapshot and a row id, every check again right before, a dry run, a
confirmation, an asked line before and an outcome line after, `changed` when anything differs.

| Row | Switch off | Switch on | Remove |
|---|---|---|---|
| Daemon, `/Library/LaunchDaemons`, not locked | root: `disable-daemon` (part 5, built) | root: `enable-daemon` (built) | root, only when broken (below) |
| Agent, `/Library/LaunchAgents`, not locked | the person, for themselves (built) | the person (built) | root, only when broken |
| App service in `system` | System Settings (as built) | System Settings | goes with its app (section 6) |
| Background item (5.5) | System Settings | System Settings | none |
| Locked (`apple`, `preen`, `protected`, `this-session`, `managed`, `state-unknown`, `index-unsure`, `loaded-elsewhere`) | none | none | none |

Remove of a root row, as root, is allowed only when one of these holds, checked fresh:

1. Its program is `missing` (part 5's `program-present` rule then passes).
2. Its app is gone (index complete, Launch Services does not know the id) and its program is an entry of
   `/Library/PrivilegedHelperTools` named by the same id. Then the helper tool goes in the same root plan, after the
   plist, and the confirmation names both.

Otherwise the row says "goes with its app" or gives the refusal ("its program is still there: switch it off, or
uninstall its app").

The order of a removal: stop (`bootout system/<label>`, or for an agent `bootout gui/<uid>/<label>` with the
person's uid, a new fixed form of the root engine), then the plist to the person's Trash by the root mover, then the
helper tool. A failed stop moves nothing. Restore is offered for each moved file (root helper 6.5); after a Restore
the file is back in its folder and macOS loads it again at the next restart (an agent at the next login). The
result says so.

A daemon whose file name is not its label stays listed with no action (part 5 rule).

### 5.7 How the relay carries it

All additive, in the style of the root relay design.

**`hello`** gains `startup-root`.

**`root_call` op `startup`** (serve to app), sent when the window asks `startup` and the helper is `ready`:

```json
{"call":"c1","op":"startup","request_id":"s1","type":"root_call"}
```

**Helper reply** (as `root_reply`):

```json
{"id":"c1","type":"startup_rows","snapshot":"RS1","rows":[{"actions":["disable"],"app":"com.example.app","app_name":"Example","broken":false,"change":"administrator","enabled":"on","id":"d1","kind":"daemon","label":"com.example.app.helper","loaded":"yes","match":"id","pid":914,"plist":"/Library/LaunchDaemons/com.example.app.helper.plist","program":"/Library/PrivilegedHelperTools/com.example.app.helper","program_state":"present","running":"yes","scope":"system","signature":"developer-id","signed_by":"Example Ltd","state":"ok"}],"notes":[]}
```

Serve decodes it into fixed shapes (the relay's rules: unknown field refused, strings at most 4,096 bytes, at most
1,000 rows, no NUL), drops its own rows of the two folders, and sends one `startup` event to the window with the root
rows under ids it makes (`r1`, `r2`, ...) and `"by":"administrator"`. Each row may carry `grants` (5.4):

```json
{"grants":[{"from":"program","name":"Full Disk Access","state":"allowed"}],"grants_state":"ok"}
```

When the helper fails, the person's own rows of the two folders stay, and a note says why
(`"reason":"busy"`). Without a ready helper, nothing changes from today.

**`startup_change` of an `r` row** (window to serve, as today):

```json
{"type":"startup_change","request_id":"x1","snapshot":"S3","row":"r1","action":"disable","dry_run":false}
```

Serve sends:

```json
{"action":"disable","call":"c2","confirm":"RS1/d1","dry_run":false,"op":"startup_change","request_id":"x1","row":"d1","snapshot":"RS1","type":"root_call"}
```

`confirm` is required when `dry_run` is false and must equal `<snapshot>/<row>`: it ties the run to the row the person
saw (a confirmation, not an authorization, as the digest of `execute`). The helper's decoder gains `confirm` as an
optional field of `startup_change`.

**Helper reply** `startup_done`:

```json
{"id":"c2","type":"startup_done","action":"disable","state":"done","reason":"","detail":"","row":{"enabled":"off","loaded":"no","running":"no"},"records":["m-7"],"restore":{"available":true,"bytes":1004,"entries":1}}
```

`records` and `restore` only for a removal. Serve sends the window's `startup_done` with `"by":"administrator"` and the
`record` ids for Restore. A reply for another row or another `dry_run` is `bad-reply`. Time limit: 2 minutes.

**Overview.** A broken root row whose app is gone is also an Applications leftover of the root scan (6.4). The
Overview's plan takes it from there, in the root plan, and leaves the startup row out, so one file is never named
twice.

### 5.8 Window and command line

- Startup screen: the three sections as built; root rows show a small "Administrator" chip, the switch or Remove
  where 5.6 allows, and "Signed by <name>" or "Not signed". The confirmation names the item, its app, the program that
  stops, "for every user of this Mac" for a daemon, and for a removal "It goes to your Trash; Preen can restore it."
- `preen startup` gains `signed_by` and `grants` in `--json`; the human list shows "signed by". Root rows keep their
  `sudo preen root ...` lines on the command line.

## 6. Part C: uninstall every app macOS lets anyone remove

### 6.1 Every reason an app cannot be uninstalled today, and what part 8 does

| Reason today | How common here | Part 8 | Version |
|---|---|---|---|
| `needs-admin`: owned by root or another user, or its folder not writable | 35 of 54 apps | The helper moves the bundle into the person's Trash (root mover), gives it to the person, Restore offered within its bounds (6.8). Without a ready helper: the Finder route of part 5 (built, not run), else "Set up the helper" | 0.2.0 |
| iPhone and iPad apps (`Wrapper` form, root-owned, App Store) | about 19 | The same root move; the outer `.app` folder is the bundle; the inner `WrappedBundle` link is recorded by the survey and remade by Restore | 0.2.0 |
| `needs-admin`: holds a launch daemon or a privileged helper (also when the person owns the bundle) | zoom here | The whole app goes to the root engine: its jobs are stopped, its bundle and its id-tied files under `/Library` are moved (6.2, 6.3) | 0.2.0 |
| Files under `/Library` named by the app's id (daemon and agent plists, helper tools, support folders) | 1 helper tool of an installed app, 2 of gone apps | `scope: root` entries tied to the app by part 5's id rule; moved after the bundle, once the app is gone (6.3) | 0.2.0 |
| Files under `/Library` of a vendor folder not named by an id (`org.pqrs`, `Google`) | Karabiner here | Listed under the app as "stays: not tied by id" in 0.2.0; later tied by the receipt rule (6.4.4) | later |
| Jobs registered by `SMAppService` from inside the bundle | Karabiner, Preen | Not stopped by root in 0.2.0 (ruling 25): such jobs are not in the system rows. If one still runs, the bundle is refused with `owner-running` and the steps to switch the app off in Login Items and Extensions. Stopping them as root (`bootout system/<label>`) comes later | later |
| `system-extension` | the hidden manager app here | Refused with steps (6.6). Its home parts can still be reset | 0.2.0 (steps) |
| A network extension inside the bundle (`.appex`) | Tailscale | Not a refusal: it goes with the bundle. The VPN configuration is "left for you in System Settings" | 0.2.0 |
| Installer receipts | about 70 | Read only, to say "installed by a package". `pkgutil --forget` is never run: it deletes as root, which the owner's rules forbid | never |
| App Management (macOS asks before one app changes or removes another) | not measured | If the root move fails with "Operation not permitted" on a bundle while Full Disk Access is on, the item fails as `app-management`: "macOS did not let Preen remove apps. Open Privacy and Security, App Management, and switch Preen on." Nothing moved. The responsible app of the helper is Preen.app, so the grant is Preen's (T9, H-C1 decide whether it is needed at all) | 0.2.0 |
| `owner-running` | any | Quit and uninstall (built). Root processes of the app that are its own launch daemons are stopped by root (6.5) | 0.2.0 |
| A process of the app runs as root and is not a job tied to it | rare | `quit-refused`, "it runs as administrator and is not one of its startup items" (as built) | as built |
| Apps macOS protects (`/System/Applications`, the cryptex Safari, any bundle with the `restricted` flag or on the sealed volume) | 2 seen, more in `/System` | Never offered; reason `macos`: "macOS keeps this app. It cannot be removed." (6.7) | 0.2.0 |
| `apple`: Apple's App Store apps on the Data volume (Numbers, Pages, Xcode) | 3 | Decision for the lead (open point 2). Recommended later: a fixed catalogue list of Apple ids that macOS lets an administrator remove; bundle and container only; no permission reset (Apple ids keep that rule) | later |
| `protected`: Preen itself, the bundle that holds the running engine | 1 | "Remove Preen" in Settings (6.9) | later |
| A set-id program or a hard link inside a root-owned bundle | not measured | The root survey refuses the whole item (`setid`, link count). Reason in words: "it holds a program that runs with special rights; remove it in Finder" | as built |
| `no-id` | 0 here | Unchanged: "move it to the Trash in Finder" | as built |
| `other-device` | 0 here | Unchanged; root never acts on another volume | as built |
| Another person's app (owner user id 501 or more, not the person) | 0 here | Refused, `other-person`: "it belongs to another account" | as built |
| Managed by an organisation (MDM) | not enrolled here | Not refused. The confirmation adds "This Mac is managed; your organisation may install it again" when `profiles status -type enrollment` says enrolled. A background item that 5.5 marks `managed` is locked | 0.2.0 note, later lock |
| The app has its own uninstaller | Karabiner ships one | Preen never runs another vendor's program. Later: a note "It came with its own uninstaller" when a bundle named `Uninstall*.app` sits next to it or inside its `Contents/Resources`, by exact names | later |

### 6.2 The root uninstall: who moves what

Rule: **an app with any part that needs root is moved by the root engine.** That is a root-owned bundle, a bundle
whose folder the person cannot write, or a bundle with a launch daemon, a privileged helper or an id-tied file under
`/Library`. Its parts in the home stay with the person's engine. A person-owned bundle moved by root is given back to
the person in the Trash, as every root move is; nothing is gained by anyone.

| Part | Engine | When |
|---|---|---|
| Home parts (support, caches, container, preferences, ...) | person | first, as built |
| Quit phase | person | before everything, as built |
| Jobs in `gui/<uid>` tied to the app | person | quit phase, as built |
| Permission reset | person | after the home parts, before the root plan (6.3) |
| Jobs in `system` tied to the app, and agents of `/Library/LaunchAgents` loaded for the person | root | first in the root plan |
| The bundle | root | after the stops |
| Daemon and agent plists, helper tools, support folders tied by id | root | after the bundle, with part 5's check that the app is gone now |

When the helper is not ready, such an app is listed with `needs-admin`, the Finder route where part 5 allows it, and
Set Up.

The person's engine links the root engine's items to its own app row by the bundle path and its identity (device,
inode, creation time). If they disagree, the root items of that app are not shown under it and a note says why.

### 6.3 The order of one uninstall across both engines

`execute` of the one plan runs, as the root relay does, the person's part, then the root plan `Q`. Within them:

1. Person: quit phase (uninstall design 4.3).
2. Person: the home parts of every app.
3. Person: for each app whose home parts all ended well (the rule that lets a bundle go), the settings step: its
   remaining `gui` jobs stopped, its permissions reset and read back. The bundle is still on disk, so `tccutil` can
   resolve the id. If the bundle is the person's and needs no root, the bundle goes now, as built.
4. Root, per app in plan order: stop each `system` job and each `/Library/LaunchAgents` job tied to it; a failed stop
   skips the rest of that app (`stop-failed`).
5. Root: the bundle, with every check of part 4 section 6 made by the root engine itself (id read again, nothing of
   the app runs, as root sees every process; identity; no system extension).
6. Root: the files under `/Library` tied by id, each with part 5's evidence rule checked fresh, which now passes
   because the bundle is gone. If the bundle did not move, they are skipped (`app-incomplete`).

If step 4 or 5 fails, the report says per app: "not uninstalled; its files are in the Trash and its permissions were
reset; it will ask again when opened", as the uninstall design 6.2 says. This keeps "parts before the bundle" and
"files under `/Library` only once the app is gone" true across both engines. It changes root helper 5.4's order
inside `Q` from "bundles, then daemons stopped" to "daemons stopped, then bundles": a daemon whose program is inside
the bundle must stop before the bundle moves.

### 6.4 Root entries, the allow-list, the protected list and the shapes

#### 6.4.1 Catalogue entries (new file `core/catalogue/entries/system-apps.yaml`)

| Entry | Paths | Expected owners | Tie |
|---|---|---|---|
| `apps.system-bundle` | `/Applications/*.app`, `/Applications/*/*.app` | `any` | `app-bundle` |
| `apps.system-part.daemon` | `/Library/LaunchDaemons/*.plist` | `root` | `app-id` |
| `apps.system-part.agent` | `/Library/LaunchAgents/*.plist` | `root` | `app-id` |
| `apps.system-part.helper` | `/Library/PrivilegedHelperTools/*` | `root` | `app-id` |
| `apps.system-part.support` | `/Library/Application Support/*` | `any` | `app-id` |
| `apps.system-leftover.*` (four, one per folder) | as above | as above | `gone-id` |

All `scope: root`, `module: applications`, `remove: trash`, `risk: review` for bundles and parts, `never-auto` for
leftovers. None is preselected by a scan.

#### 6.4.2 What the patterns may reach, and why each is narrow

A pattern here names a place, not an item. The root scanner offers an entry only when code ties it, so the patterns
are narrowed by these rules, all of them checked by the root engine itself:

- A new load field `tie` is required for every root entry of the Applications module, with one of `app-bundle`,
  `app-id`, `gone-id`. A root entry of that module without it is refused at load, and a `tie` entry outside that
  module is refused.
- `app-bundle`: the entry is a bundle of the root engine's own app index, at depth 1 or 2 (the allow-list's depth),
  with an id, not Apple's, not Preen's, not `restricted`, on the Data volume, not a link.
- `app-id`: the name is one of part 5's forms for an id that exactly one installed app carries (its own id, a nested
  id, a `SMPrivilegedExecutables` key, a job label of its bundle). A shared id (two apps) is never a part.
- `gone-id`: part 5's leftover rules (three parts, no installed app, Launch Services does not know it, program gone,
  30 days, complete index).
- Tied to an app the person chose: the root planner accepts an `app-id` part only when the plan also holds that app's
  bundle; at run time it moves it only when the app is gone by then (6.3 step 6).
- Every root rule stays: hard links refused (link count above 1), another device refused, the `restricted` flag on the
  item or a folder above it refused, `expected_owners` (an item of another person's account refused), at most 300
  items and 64 GB per root plan, the dry run shown in the one confirmation and compared at run time.

#### 6.4.3 Changes to `core/paths/rootlists.go`

The allow-list needs no new place for 0.2.0. Protected rows added, each a defence that the code already gives in
another way:

| Row | Why |
|---|---|
| `/Library/Application Support/com.apple.` (prefix) | Apple's support folders; the id shape already refuses them |
| `/Library/LaunchDaemons/com.apple.`, `/Library/LaunchAgents/com.apple.`, `/Library/PrivilegedHelperTools/com.apple.` (prefix) | The same for launch items and tools |
| `/Library/Application Support/Apple` | Apple's folder under a plain name |
| `/Library/Application Support/com.apple.TCC` | The system privacy folder: read only through the reader, never an item |
| `/Applications/Safari.app` | The cryptex link; links are never items, named for clarity |

Each row comes with the test that holds the whole list (root helper 6.3).

#### 6.4.4 Later: the receipt rule

For vendor folders such as `/Library/Application Support/org.pqrs`: an entry of `/Library/Application Support` is tied
to an app when every receipt that lists anything inside the entry also lists that app's bundle path, no receipt that
lists another installed app lists it, and the receipts are read from `/private/var/db/receipts` (read only, already
in the allow-list). This needs a new shape `receipt` for that one place and a reader of the receipt's file list
(`.bom`). Not in 0.2.0, an independent review, its own hand test.

#### 6.4.5 Shapes in `core/catalogue/root.go`

`checkRootEntry` gains: the `tie` field rules above; `remove: trash` only (as built); `expected_owners` required (as
built); for `tie: app-bundle` the patterns must be inside `/Applications` and end in `.app`; for `app-id` and
`gone-id` the patterns must be inside one of the four folders, at depth 1. `checkRootPattern` is unchanged.

### 6.5 Running apps with root processes

The quit phase of the uninstall design refuses an app when a process of its running set belongs to root. Part 8 lets
such a process pass the person's check when all of these hold: the helper is ready, the process is the running
program of a `system` job that the root plan will stop (startup rules 1, 2 or 4 tie it to this app), and the plan's
`administrator.stops` names that label. The person's re-check (uninstall design 4.3 step 7) leaves those processes
out. The root engine then stops the job (6.3 step 4) and checks, as root, that nothing of the app runs before the
bundle moves (step 5). Any other root process keeps today's refusal.

### 6.6 System extensions and network extensions

What is supported:

- Apple (DTS): "The only supported way to uninstall a system extension is to drag the container app to the trash"
  (Finder). An app can also ask macOS to deactivate its own extension.
- Reports show that on macOS 26 a Finder removal does not always remove a network extension. System Settings,
  General, Login Items and Extensions, by category, offers "Delete Extension" for network extensions.
- `systemextensionsctl uninstall` is for developers; `reset` removes every extension. Neither is run by Preen.

What Preen does:

- An app with an extension stays refused (`system-extension`), in both engines. The row says: "<App> holds a system
  extension. macOS removes it only when you drag <App> to the Trash in the Finder. Then check Login Items and
  Extensions in System Settings." Buttons: "Show in Finder" (one new allowed call,
  `NSWorkspace.activateFileViewerSelecting` on the bundle's URL, in one file, held by the source check) and "Open Login
  Items and Extensions" (pane key `extensions`).
- Its home parts can be removed (a reset). After the Finder removal, the next scan offers its leftovers.
- A leftover system extension (its app gone) is listed in Leftovers with the same pane button and "Choose By Category,
  press the info button next to <category>, then Delete Extension where macOS offers it."
- A network extension inside the bundle (`.appex`) is not a system extension; it goes with the bundle. The VPN
  configuration is "left for you in System Settings" (as built).

### 6.7 Apps macOS protects

A bundle is `macos` when any one of these holds, read without following links and without `csrutil`:

1. Its path, or the target of a link in an app root, lies under `/System`.
2. It, or any folder from `/` down to it, carries `SF_RESTRICTED`.
3. `statfs` of the bundle names a volume macOS keeps: the volume of `/` (the sealed system volume) or a volume
   mounted below `/System/` other than `/System/Volumes/Data` (the Preboot volume of the cryptex). Any other volume
   (an external disk, a disk image, a network volume) is not `macos`; such an app keeps the reason `other-device`.
   A volume that cannot be read counts as protected.

Such a bundle is listed (nothing found is hidden), with "macOS keeps this app. It cannot be removed." It is never
offered, its parts are never offered (as built for Apple's apps), and no root entry can name it (protected rows and
the `restricted` check). Tests use a seam for the flag and the volume.

### 6.8 Restore of a bundle

The root mover and Restore exist (root helper 6.5). For bundles part 8 adds:

- The `pre` record keeps the bundle's signing facts from `codesig` (kind, identifier, the code directory hash).
  The team id is kept in root's record only, never in the person's log or the window.
- After Restore, `codesig` checks the restored bundle. Same identifier and hash, valid: "Restored. Its signature
  checks out." Otherwise: "Restored, but its signature does not check out. Install it again from its maker."
- Restore's bounds stay: 100,000 entries and 256 MB. Most apps are larger, so for them the confirmation says "Restore:
  not available (larger than 256 MB). It stays in your Trash, owned by you." The person can drag it back.
- Extended attributes are not put back (as built). An app whose files carry signatures in attributes will not check
  out after a Restore; the confirmation says so when the survey found attributes.
- Set-id bits are put back only after the last rename (todo list, root helper "R5 must not forget").

### 6.9 Later: Remove Preen

Settings, "Remove Preen…": one confirmation that lists, in order: remove the helper (`unregister`, as built); reset
Preen's own permissions (`tccutil reset All <Preen's id>`, the one place Preen's own id is reset, as the person); move
Preen's own files in the home to the Trash; then "Quit Preen and drag it to the Trash" (the bundle holds the running
app and is never moved by itself), with Show in Finder. Root's log and floor stay; the result gives
`sudo preen root forget-helper-floor` with Copy. Not in 0.2.0.

### 6.10 The confirmation

One confirmation for the whole uninstall, as the root helper's 5.3 says. For one app:

```
Uninstall zoom.us?

zoom.us is running. Preen will ask it to quit, the way Quit in the Dock does.

Your files: 6 items, 210 MB, to your Trash.
As administrator: the app (1.1 GB) and 1 helper tool, to your Trash.
  Stopped first, as administrator: us.zoom.ZoomDaemon.
  Restore: not available for the app (larger than 256 MB); available for the helper tool.
Permissions reset: Camera, Microphone, Screen Recording.
Left for you in System Settings: Notifications, Local Network (check).

The permission reset cannot be undone: zoom.us will ask again if you install it again.

[Cancel]  [Quit and Uninstall]
```

The parts of the one plan that the dry run of `Q` gave are under the disclosure "What will happen". A permanent run
(Delete permanently) keeps every root item in the Trash, as the permanent-delete design says. Several apps get one
line block each, with the totals at the top.

### 6.11 Protocol (additive)

- Root scan items of the Applications module carry `app` (id), `app_path`, `part` (`bundle`, `system`), `match`,
  and on a bundle `stops` (labels to stop) and `signature`.
- `plan_ready.administrator` gains `stops` (per app: labels) and per bundle `restore` (as built).
- New result reasons: `app-management`, `macos`, `stop-failed` (root stop of an uninstall).
- `hello`: capability `uninstall-root`. Without it the window keeps `needs-admin` and the Finder route.

## 7. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Permissions view | Protection, Application Permissions: groups by permission with counts; select one or all, Revoke | Groups by permission (built) plus "Leftover permissions"; one app per reset, and one action for leftovers (gone apps only) | https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions |
| Permissions of gone apps | Not documented | Listed as leftovers; reset only if `tccutil` accepts the id (H-A2) | same |
| Background items | One list, Select All, Remove; "Some apps need their background items to work properly" | Rows per kind with a switch; root rows through the helper; one row per action; the same warning | https://macpaw.com/support/cleanmymac/knowledgebase/manage-background-items |
| System apps | Cannot be removed because of macOS; on the ignore list, hidden | Listed with "macOS keeps this app", never offered | https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller |
| Files outside Applications | Removed with the app | Removed with the app when tied by id; vendor folders later by receipt | same |
| Root-owned apps | Its helper removes them after one administrator approval | The helper moves them to the person's Trash, Restore within bounds | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| System extensions | Not documented | Refused with steps; Apple's supported way is the Finder | https://developer.apple.com/forums/thread/132992 |

These rows move into foundation section 17 when the work is built.

## 8. Threats

| # | Threat | What stops it | What is left |
|---|---|---|---|
| 1 | A process of the person runs a fake `tccd` to point Preen at a database it wrote | Exact executable path from `proc_pidpath`, parent launchd, exact path shape, folder owners, file checks, read only | A fake list can only show wrong rows; a reset still re-checks each id against the installed apps (uninstall 6.1) |
| 2 | The simulator's `tccd` is taken for the person's | Its executable path is not the system one | none |
| 3 | A wrong `app-id` tie moves another app's daemon or tool | Exact ids only, shared ids refused, fresh index at run, app gone at run, dry run in the confirmation, caps | A vendor reusing an id across two products, one installed: the shared rule refuses it only if both carry the id; the other's file is then listed under the one the person chose. Each file is named in the confirmation |
| 4 | A bundle is swapped between plan and run | Identity check at run, id read again, survey refuses hard links, set-id, other devices, other persons. After the rename the moved object is compared with the judged one; another object is put back under its old name with an exclusive rename, and the result says nothing was removed | `/Applications` can be written by any administrator, so a process of the person can swap a name between root's checks and root's rename. The swap is caught after the rename. If the put-back fails, the object stays in the person's Trash and the result says where it is |
| 5 | Root moves a person-owned bundle and gives the person more than before | The hand-over gives only to the person, clears set-id bits and access lists | none |
| 6 | A daemon keeps running from a moved bundle | Stops come first in `Q`; root checks nothing runs before the bundle moves | A job macOS restarts at once is caught by the root re-check: the bundle is skipped |
| 7 | `sfltool` is run with a destructive verb | Fixed argument list `["dumpbtm"]` in Go, source check on the one call | none |
| 8 | `sfltool` output leaks other users' items | Filtered inside the helper before anything is kept; never logged raw | none |
| 9 | A startup row id is replayed by another person | Snapshot ids bound to the person of the connection | none |
| 10 | A client names a label or path | No request carries one; `startup_change` names a snapshot and a row; `confirm` must match | none |
| 11 | A privacy read through the helper returns the whole Mac's grants | Rows only for `apps` named, or for gone clients, decided by the root engine's own index | Gone clients' ids are visible to the person; they are the person's Mac's |
| 12 | `tccutil` resets more than asked | Never without an id, never `All` unless the rows were unreadable for an installed app (built), never as root except 4.7.4 | macOS may leave entries; the read back says so |
| 13 | Restore brings back an app with a broken signature | `codesig` check after Restore, said in the result | The person may still open it; macOS's own checks then apply |
| 14 | App Management blocks the move halfway | A rename is one call: it moves all or nothing | none |

## 9. Build steps, reviews and what ships in 0.2.0

One owner per package; work on one package runs one step after another. "Review: yes" means an independent review
before the commit, fixes first. Every step that touches root, the reader, a reset, a startup change, the relay or the
engine client is reviewed.

| Step | What | Packages and files | Review | 0.2.0 |
|---|---|---|---|---|
| A1 | Person database locator (4.2), new reasons, `place`; Notifications on macOS 27 (4.5) | `core/perms` | yes | yes |
| A2 | The grant model (4.1), path-client `tool` state, leftover group (4.6), protocol fields (4.9) | `core/perms`, `core/engine`, `core/serve` | yes | yes |
| A3 | Window: Leftover permissions, Command line tools, path-client guidance, pane keys | `app/Sources/PreenUI/PermissionsView*.swift`, `PrivacySettings.swift`, `PreenKit` model | yes (pane URLs) | yes |
| A4 | Reset Leftover Permissions (4.7.2) | `core/perms`, `core/engine`, `core/serve`, `core/cmd/preen/permissions.go`, app | yes | only if H-A2 passes |
| A5 | Helper `read privacy-system` (4.4) | `core/root` (reader call), `core/helper`, `core/serve` | yes | only if H-A1 needs it |
| A6 | Root `reset-permission` (4.7.4, the uninstall design's U12) | `core/root`, `core/helper`, `core/serve`, app | yes | only if H3 needs it |
| B1 | `codesig` (5.3) | new `core/codesig` | yes | yes |
| B2 | `startup.SystemRows` (5.2), signed by, the agent `gui/<uid>` form | `core/startup` | yes | yes |
| B3 | Root snapshot and change: `root.StartupSnapshot`, `root.StartupChange` over the built actions, remove rules of 5.6, the new bootout form | `core/root` | yes | yes |
| B4 | Helper ops `startup`, `startup_change` with `confirm` | `core/helper` | yes | yes |
| B5 | Relay and the grants join (5.4, 5.7) | `core/serve`, `core/engine` | yes | yes |
| B6 | Window: root rows, chips, signed by, grants line, confirmations | `app/Sources/PreenUI/StartupView*.swift`, `PreenKit` | no | yes |
| B7 | Background items through `sfltool dumpbtm` (5.5) | `core/root`, `core/helper`, `core/serve`, app | yes | later, after H-B2 |
| C1 | Apps macOS protects (6.7), `macos` reason | `core/apps`, `core/scanner` (reason only) | yes | yes |
| C2 | Protected rows (6.4.3), `tie` load rules (6.4.5), entries (6.4.1) | `core/paths`, `core/catalogue` | yes | yes |
| C3 | Root scanner for the Applications module: bundles and id-tied parts | `core/scanner` (`RootScanner`), `core/apps` (index as root) | yes | yes |
| C4 | Root planner and executor: app grouping, stops first, bundle, files after (6.3); bundle signing facts in `pre`; signature check after Restore (6.8) | `core/plan`, `core/executor`, `core/root` | yes | yes |
| C5 | Person side: the split by 6.2, settings step before `Q`, root processes in the quit phase (6.5), the app row link by path and identity | `core/plan`, `core/executor`, `core/memory` (running set), `core/serve`, `core/engine` | yes | yes |
| C6 | Window: the one confirmation of 6.10, `macos` and `system-extension` texts, Show in Finder, App Management text | `app/Sources/PreenUI/Uninstall*.swift`, `ConfirmationView*.swift`, `app/Tools/check-sources.sh` and its test | yes (source check) | yes |
| C7 | Receipt rule (6.4.4) | `core/paths`, `core/catalogue`, `core/scanner`, new `core/receipts` | yes | later |
| C8 | Apple App Store apps (open point 2) | `core/catalogue`, `core/apps`, `core/plan` | yes | later |
| C9 | Remove Preen (6.9) | `core/perms`, `core/serve`, app | yes | later |
| D1 | Papers: README, foundation 17, todo list, this document's status | `docs/`, `README.md` | no | yes |

What 0.2.0 holds: A1 to A3, B1 to B6, C1 to C6, D1, each "built, run" only after its hand tests. A4, A5, A6 join
0.2.0 only if their hand test asks for them and passes in time.

## 10. Tests

No test reads a real privacy database, `clients.plist`, the background items store, a real process's files, runs
`tccutil`, `launchctl`, `sfltool`, `systemextensionsctl`, `pkgutil` or `codesign`, touches the real `/Library`,
`/Applications` or home, or runs as root.

- Locator (A1): a process-list seam and an open-files seam. Cases: one `tccd` with the new path; the old path; the
  simulator `tccd` beside it; two system `tccd`; none; a path with a lower-case UUID, an extra component, `/var`
  instead of `/private/var`, a `..`; a container folder owned by another user, mode 0755, a link in the chain, another
  device (seam); a file replaced during the read; an untested schema version. The database fixtures are built by the
  test (version 37 and a variant), as the existing reader tests do.
- Grants and leftovers (A2): fixtures with bundle clients of gone apps (complete and incomplete index), path clients
  with the tool present, missing and unknown, Apple ids, denied rows, extensions and VPN of gone apps.
- Leftover reset (A4): the `tccutil` seam with the exact argument lists, the refusal of installed ids, of Apple and
  Preen ids, of more than 50 ids; read back; records with `leftover: true`.
- `codesig` (B1): a seam over the Security calls answering each kind; bounds; a link refused. One test signs a
  throwaway Mach-O ad hoc in a temp folder and reads it back, in the `preentest` tag only, without touching any
  installed app.
- Root startup (B2 to B5): on the fake system root: daemons and agents with labels equal and not equal to the file
  name; program present, missing, unknown; a program in `PrivilegedHelperTools` of a gone app; locked rows; a plist
  mode 0600; secret-dropping (a token in arguments and environment never appears in a row, event or line); the
  `launchctl` seam with the new `gui/<uid>` form; snapshot person binding; `confirm` mismatch; goldens in
  `core/serve/testdata/rootrelay` (`st-*`): helper ready, failing, busy, not ready; a reply for another row.
- macOS-protected apps (C1): seams for the `restricted` flag and the volume; a link into `/System`; a bundle with the
  flag on a parent folder.
- Entries and lists (C2): load checks for `tie`; every protected row; for every new entry, a fixture tree that should
  match and one that should not, on the fake system root (root helper 14.2).
- Root uninstall (C3 to C5): an app with a daemon whose program is inside the bundle (stop before move); a person-owned
  bundle with a daemon (goes to root); a root-owned Wrapper app with its link; a failed stop (nothing of the app
  moved); a failed bundle move (files under `/Library` skipped, permissions already reset, report text); a shared id;
  a part of an app not in the plan (refused); caps; a root process of the app that is its daemon (passes) and one that
  is not (refused); the run order across both engines in a golden; a permanent run (root items to the Trash); the
  signature check after Restore (seam).
- Window: `swift test` against recorded streams; `check-sources-test.sh` cases for the Show in Finder call; `make
  screens` pictures of the Leftover permissions group, root startup rows and the confirmation.

## 11. Hand tests that need the owner

Each one is OWNER. Those that change the Mac need Kousha's yes every time. `PREEN` stands for
`/Applications/Preen.app/Contents/Helpers/preen`. Until run, the feature is "built, not run".

| # | What it proves | Exact command or steps | Changes the Mac | Pass |
|---|---|---|---|---|
| H-A0 | The system `tccd`'s database path on macOS 27 | Command H-A0 below; paste the output | no (read only, `sudo`) | One line: `/Library/Application Support/com.apple.TCC/TCC.db` |
| H-A1 | Full Disk Access opens the person's new database, and its schema version | Before step A1: command H-A1 below, only from a terminal app that already has Full Disk Access (if none has, wait for the window part). The output holds service names and counts only, no app names. After step A1: the window's Permissions filter with Preen's Full Disk Access on | no | Both open; the versions are noted (37 or another, which is then added to the tested list with a test); the window shows both sources `ok` with `place: container` |
| H-A2 | `tccutil` accepts an id that no installed app carries | Pick one leftover row with a bundle id from the Leftover permissions group (after A2), then `tccutil reset <Service> <that id>` as the person; then reopen the group | yes (removes one stale grant) | Exit 0 and the row gone: build A4. "No such bundle identifier": A4 is not built; the group stays read only |
| H3 | (uninstall design) the person's `tccutil` on a system service | As written there | yes | Decides A6 |
| H-A3 | Root reset, only if A6 is built | The test app of H3 with Screen Recording; uninstall it from the window with the helper ready | yes | Read back `gone`; both logs |
| H-B1 | Root switch off and on | The owner plants with `sudo` `/Library/LaunchDaemons/dev.koushamad.preentest.sleeper.plist` (root, 0644, `Label` equal to the name, `ProgramArguments` `["/bin/sleep","86400"]`, `RunAtLoad` true) and loads it with `sudo launchctl bootstrap system /Library/LaunchDaemons/dev.koushamad.preentest.sleeper.plist`; then in the window Startup, switch it off, then on | yes | Off: not loaded, override `disabled`; on: loaded; four log lines in each log |
| H-B2 | The shape of `sfltool dumpbtm` on macOS 27 | Command H-B2 below; paste the file it writes | no (read only, `sudo`; writes one file on the Desktop) | The keys and the type and disposition words are known; the fixtures of B7 are written from them |
| H-B3 | Remove of a broken root row | The owner plants with `sudo` a second plist `/Library/LaunchDaemons/dev.koushamad.preentest.broken.plist` (root, 0644, `Label` equal to the name) whose program is `/Library/PrivilegedHelperTools/dev.koushamad.preentest.missing`, which does not exist; not loaded. He removes it in Startup, then presses Restore on the Done screen | yes | In his Trash; Restore puts it back owned by root; log lines. Afterwards the owner removes both test plists with `sudo` and boots out the sleeper |
| H-C1 | A root-owned App Store app | The owner installs a small free App Store app he names, then uninstalls it from the window with the helper ready | yes | In his Trash, owned by him; or `app-management` with the text of 6.1, then again after switching Preen on in App Management. Decides T9 too |
| H-C2 | An app with a privileged helper tool | A throwaway app the owner names that installs a helper in `/Library/PrivilegedHelperTools`; uninstall from the window | yes | The job stopped first, the bundle then the tool in his Trash; root's log in that order |
| H-C3 | An app with a system extension | Command H-C3 below, and the window's row for that app | no | Refused with the steps and the two buttons; Show in Finder selects the bundle |
| H-C4 | Apps macOS protects | Command H-C4 below; the window's rows for Safari and Calculator | no | Safari and every app of `/System/Applications` say "macOS keeps this app" and have no tick |
| H-C5 | Restore of a small root-owned bundle | After H-C1 with an app under 256 MB, press Restore on the Done screen, then open the app | yes | Back in `/Applications`, owned by root, "Its signature checks out", the app opens |
| H-C6 | An iPhone or iPad app | Uninstall one the owner names from the window | yes | In his Trash; its container in his Trash; Restore within bounds |
| H-C7 | A running app with a root daemon | The test daemon of H-B1 tied to a test app the owner names (its `AssociatedBundleIdentifiers`), the app running; Quit and Uninstall | yes | Asked to quit, the daemon stopped by root, then moved; nothing left running |

The commands, exactly:

H-A0 (read only, `sudo`):

```sh
sudo /usr/sbin/lsof -a -p "$(pgrep -f '^/System/Library/PrivateFrameworks/TCC.framework/Support/tccd system$')" -Fn | sed -n 's/^n//p' | grep -E 'TCC\.db$'
```

H-A1 (read only; from a terminal app that has Full Disk Access):

```sh
P="$(pgrep -u "$(id -u)" -f '^/System/Library/PrivateFrameworks/TCC.framework/Support/tccd$')"
F="$(/usr/sbin/lsof -a -p "$P" -Fn | sed -n 's/^n//p' | grep '/com.apple.TCC/TCC.db$')"
echo "$F"
Q="SELECT value FROM admin WHERE key='version'; SELECT service, client_type, auth_value, count(*) FROM access GROUP BY 1,2,3;"
/usr/bin/sqlite3 "file:${F// /%20}?mode=ro&immutable=1" "$Q"
/usr/bin/sqlite3 "file:/Library/Application%20Support/com.apple.TCC/TCC.db?mode=ro&immutable=1" "$Q"
```

`sudo` does not replace Full Disk Access here: privacy protection applies to root in a terminal that lacks it.
Checked on 2026-11-16 from a session without Full Disk Access: the first two lines find the path, and both
`sqlite3` lines answer "authorization denied", as expected without the grant.

H-B2 (read only, `sudo`; values masked except the type and disposition words):

```sh
sudo /usr/bin/sfltool dumpbtm | /usr/bin/sed -E '/^[[:space:]]*(Type|Flags|Disposition|ServiceManagement migrated):/!s/^([[:space:]]*[^:]+:[[:space:]]*).*/\1<masked>/' > ~/Desktop/btm-shape.txt
sw_vers -productVersion
```

H-C3 and H-C4 (dry, as the person):

```sh
/Applications/Preen.app/Contents/Helpers/preen scan applications --json | /usr/bin/grep -c '"blocked":"system-extension"'
/Applications/Preen.app/Contents/Helpers/preen scan applications --json | /usr/bin/grep -c '"blocked":"macos"'
```

Commands with `sudo` are read only except the planting of test files, which the owner does himself. Every command
that ends in `--apply`, every window clean, and every planting needs his yes.

## 12. Known gaps

1. If Full Disk Access does not open the new container (data vault), the person's grants cannot be read on macOS 27;
   the window says so.
2. The locator depends on the person's `tccd` holding the file open; when `tccd` is not running the source is
   `unknown` until the next read.
3. Leftover permissions of gone apps may not be resettable at all (H-A2); then only the panes.
4. Path clients and "can be controlled by" Automation rows are never reset by Preen.
5. System extensions are removed only by the Finder or System Settings; macOS 26 and later may keep a network
   extension after the Finder removal.
6. Vendor folders not named by an id stay until the receipt rule (6.4.4).
7. `/Library/Preferences` stays protected; an app's `<id>.plist` there is not removed.
8. Installer receipts are never forgotten.
9. Login Items records of `SMAppService` jobs may stay after the app is gone.
10. Restore is not available for bundles over 256 MB or 100,000 entries.
11. Notifications are not readable on macOS 27.
12. Background items as macOS lists them wait for H-B2 and B7.
13. Apple's App Store apps and Preen itself are not uninstalled in 0.2.0.

## 13. Open points

1. Person's database read: keep `immutable=1` now that no `-wal` was seen? Recommendation: yes; the identity check
   after the read catches a write in progress.
2. Apple's App Store apps (Pages, Numbers, Keynote, iMovie, GarageBand, Xcode): offer them? Recommendation: later, by a
   fixed list of Apple ids in the catalogue, bundle and container only, no permission reset.
3. Leftover permission reset across several gone apps in one action. Recommendation: yes, only after H-A2, at most 50
   ids, each only its own services.
4. Root moves person-owned bundles that have a root part (6.2). Recommendation: yes; one engine per app keeps the order.
5. `sfltool dumpbtm` as a fourth root program. Recommendation: yes, later, after H-B2, display only.
6. `pkgutil --forget`. Recommendation: never (it deletes as root).
7. Show in Finder as a new allowed window call. Recommendation: yes, in one file, for the system-extension case.
8. Protected kinds' ids in the leftover reset. Recommendation: allowed once the app is gone.

## 14. Sources

Read on 2026-11-16.

- On the reference Mac: `lsof -p` of the person's `tccd`; `stat` of the paths in 3.1 to 3.4; strings of `tccd`;
  `launchctl print system`; `systemextensionsctl list` and its manual page; `sfltool` usage and manual page;
  `pkgutil --pkgs`, `--pkg-info`, `--files`, `--file-info`; `scutil --nc list`; `mount`, `df`; `csrutil status`.
- Apple DTS on removing a system extension: https://developer.apple.com/forums/thread/132992
- Objective Development, Deletion Impossible 2 (network extensions after a Finder removal on macOS 26):
  https://obdev.at/blog/deletion-impossible-2
- MacPaw, Application Permissions: https://macpaw.com/support/cleanmymac/knowledgebase/app-permissions
- MacPaw, Background Items: https://macpaw.com/support/cleanmymac/knowledgebase/manage-background-items
- MacPaw, Uninstaller: https://macpaw.com/support/cleanmymac/knowledgebase/uninstaller
- The sources of the uninstall design section 17 and the root helper design section 21.

## Rulings by the lead (2026-11-17)

The owner asked for all three parts on 2026-11-16. The lead takes the designer's eight points as recommended:

1. When an app has any part that needs root, the root engine moves its bundle too, even one the person owns. Inside
   the root plan: stop its daemons, then the bundle, then its files under `/Library`.
2. "Reset Leftover Permissions" is built only if hand test H-A2 passes: at most 50 apps per action, each app only
   for its own services.
3. The helper's `privacy-system` read is built only if hand test H-A1 shows the person's engine cannot read the
   system database.
4. Background items through `sfltool dumpbtm`: display only, after 0.2.0 and after hand test H-B2.
5. `pkgutil --forget` is never run. Receipts are read only.
6. Apple's App Store apps as an uninstall list: later, not 0.2.0.
7. "Show in Finder" becomes an allowed window call, only for apps with a system extension.
8. Ids of protected kinds (password managers, VPNs, security tools) may be reset in the leftover action once the app
   is gone.

9. (2026-11-18, after the review of wave 1) Rule 3 of 6.7 counts only the volumes macOS keeps. The first wording
   marked every app on another volume as kept by macOS, which is untrue for a home on an external disk.
10. (2026-11-18) Preen's own id gets protected rows in `/Library/LaunchDaemons`, `/Library/LaunchAgents` and
    `/Library/PrivilegedHelperTools`, although the helper is registered from inside the app and no such file
    exists: the root entries now reach these folders.
11. (2026-11-18) The root engine never reads the person's privacy database: the reader refuses when it runs as root.

12. (2026-11-18, after the review of wave 2) An id that an installed app owns by part 5's prefix rule is never a
    leftover permission (4.6 rule 1, 4.7.2).
13. (2026-11-18) With an incomplete index the root scan holds back the `app-id` parts too, not only the leftovers:
    "exactly one app carries this id" cannot be known then.
14. (2026-11-18) For the root engine a folder that carries any access list counts as not writable for the person,
    so an app in it is offered by root and cannot fall between the two engines.
15. (2026-11-18) Launch Services asked as root reads root's store, not the person's. So the person's engine checks
    every root leftover again: the relay drops a root `gone-id` item whose id the person's own Launch Services
    knows, with a note (built with step C5). Root leftovers stay `never-auto` and are never ticked.
16. (2026-11-18) A part of an app whose bundle cannot be offered is listed blocked with the bundle's reason. A
    bundle whose folders cannot be read is listed as unreadable, not as kept by macOS. A startup item tied to an
    app that cannot be stopped blocks the app's uninstall and says which lock holds it.

17. (2026-11-18, after the review of the root Startup steps) Remove of a broken root row (its program is missing)
    is offered only when the row has no installed app. A broken row of an installed app says "goes with its app".
18. (2026-11-18) Before a real Remove of a row whose app is gone, the relay asks the person's own Launch Services
    about that id too (ruling 15 for Startup). If it knows the id, nothing is sent to the helper.
19. (2026-11-18) An agent of `/Library/LaunchAgents` keeps the person's own switch. The relay takes the facts and
    Remove of the root row and the switch of the person's row, so the switch is not lost when the helper is ready.
20. (2026-11-18) Accepted as built: Remove uses the root mover and the built stop, so every moved file has a
    Restore record; a plist whose file name is not its label has no action, for agents as for daemons; Remove is
    offered by the row's shape and Launch Services is asked at the change; one action per row per snapshot, and a
    refused real change uses the row up too.
21. (2026-11-18) Removing an agent stops it in the person's session only. The dry run and the result say that it
    keeps running for other users who are logged in, until they log out.
22. (2026-11-18) Whether the helper tool of a removal is named by another plist is checked before the stop, in the
    dry run too; whether it still runs is checked after the stop and before anything moves. The `startup_rows`
    reply is at most 4 MiB.

23. (2026-11-18, after the review of the root uninstall) A name swap in `/Applications` between root's checks
    and root's rename is caught after the rename; the object is put back with an exclusive rename (threat 4).
24. (2026-11-18) For a part of an installed app, "the app is gone now" is proven by the run itself: the root
    engine moved that bundle in this run and a fresh index holds no other bundle with the id. Root's Launch
    Services is not asked for such a part. Leftovers keep part 5's rules whole; a loaded leftover is stopped
    first, as part 5 does, and a plist whose job launchd still holds never moves.
25. (2026-11-18) Jobs an app registers from inside its bundle are not stopped by root in 0.2.0. A bundle with
    such a job still running is refused with the steps to switch it off in System Settings.
26. (2026-11-18) The bundle's dry run does not ask whether the app runs: the person quits it and root stops its
    jobs between the plan and the move. The real run asks. Whether another plist names a helper tool is asked in
    the dry run too.

27. (2026-11-18, after the review of the Startup relay) On a merged agent row every lock of either engine binds
    the person's switch, and the relay refuses a switch it did not offer. A person's row of the two system folders
    is dropped only when a root row of the same plist took its place.
28. (2026-11-18) For an interpreter job the `program` grants are those of the script, never of the interpreter
    (5.4). Root rows carry no script yet, so such a root row shows its app's grants only. The Overview's startup
    rows show no grants in 0.2.0.

29. (2026-11-18) The root part of an uninstall runs only when every chosen app that goes to root had all of its
    own files removed and its settings step done. If one did not, the whole root part is skipped for that run
    with the reason `app-incomplete`, naming that app. No request carries a list of items to skip; a finer
    per-app rule comes later.

30. (2026-11-18, after the review of the person's side of a root uninstall) The settings step of an app that goes
    to root comes after every check, never before: all its own files went, it does not run again, and its bundle
    is still the one that was planned (the id and identity are read again; only the `needs-admin` verdict is
    lifted for such an app). It runs in two passes: first every such app is judged, and only when all are ready
    are any permissions reset. So an app that is not ready never costs another app its permissions.
31. (2026-11-18) The relay names an app to the root part only after the root planner's dry run accepted its
    bundle, and before a run it checks that the person's plan and the root plan still name the same apps, bundles
    and stops. A difference refuses the whole plan.
32. (2026-11-18) A root process whose program cannot be read passes the person's quit check as a job root will
    stop only when it belongs to root or to a system user.

Reviews: the owner asked for fewer rounds. Each wave of the plan gets one independent review of everything the wave
built, before its commits; blockers are fixed first, smaller points go to `docs/plans/todo.md`.
