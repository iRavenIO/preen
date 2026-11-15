# Part 6 design: Startup items

Date: 2026-11-15
Status: design, nothing built
Builds on: [foundation](2026-11-11-foundation.md) sections 4, 7 and 9,
[part 4](2026-11-14-part4-applications.md) sections 4 and 6, [part 5](2026-11-14-part5-root.md)
section 4, [part 6 memory](2026-11-14-part6-memory.md) sections 3 and 5
Research: [../research/part6-startup-behaviour.md](../research/part6-startup-behaviour.md)

This document covers the module `startup`: login items, launch agents and launch daemons. Its
title in the window is "Startup".

## 1. Goal

A module that shows everything that starts by itself when the Mac starts or the person logs in,
and lets the person change it:

- see each item, the app it belongs to, the program it runs, and whether it is on, loaded,
  running or broken;
- switch an item off, and on again;
- remove an item whose file the person may remove.

What starts by itself is decided by launchd and by macOS's list of login and background items.
Preen changes it only through `launchctl` and the Trash, one named item at a time. Where macOS
offers no supported way to change an item from outside its app, Preen shows the item and says
where the person can change it.

This is not a scan-and-clean module. Like Memory it has its own requests and its own screen, and
nothing in it is preselected.

## 2. What the reference Mac shows

From the read-only survey (macOS 27.2.1, 2026-11-15):

- 4 agents in `~/Library/LaunchAgents`: three of the person's own (no app; two run a script through
  an interpreter), one of Steam, already switched off by an override.
- `/Library/LaunchAgents` is empty. `/Library/LaunchDaemons` holds one daemon of a command line tool
  (no app). Its program arguments hold a secret token, in a file anyone can read.
- About 8 app services registered through macOS: helpers inside ChatGPT, Karabiner, CopyClip,
  Tailscale and Docker. 6 apps carry a helper in `Contents/Library/LoginItems`.
- 4 login helper records whose app is gone (Grammarly, DeepL, a cleaner, WireGuard).
- 60 launchd overrides for the person and 32 for the system, many for apps long removed.
- 912 jobs of Apple's own in `/System/Library`.

Cases the module must get right: an agent whose program is an interpreter, a secret in the
arguments, an override with no plist, an app service with no plist outside its app, a program
under `/Library/Application Support` that belongs to an app, and a daemon with no app.

## 3. What is listed

### 3.1 Kinds

| Kind | Section | Found by | Scope |
|---|---|---|---|
| `agent` | Launch agents | the plists directly in `~/Library/LaunchAgents` | `user`: this person only |
| `agent` | Launch agents | the plists directly in `/Library/LaunchAgents` | `all-users` |
| `daemon` | Launch daemons | the plists directly in `/Library/LaunchDaemons` | `system` |
| `app-service` | Login items | services that launchd reports as registered through macOS's service management (`managed_by` service management, path "submitted by"), in `gui/<uid>` and `system`; also the plists in `Contents/Library/LaunchAgents` and `LaunchDaemons` of installed apps, so that one not loaded now is still listed | `user` or `system` |
| `login-helper` | Login items | `/private/var/db/com.apple.xpc.launchd/loginitems.<uid>.plist` of this person only, and the helpers in `Contents/Library/LoginItems` of installed apps | `user` |

A service in a launchd domain that matches a plist in a folder above is that plist's row, not a
second row. A running app's own entry (`application.<id>...`) is not a startup item and is left
out.

Sources are read without special rights:

- Folder listings and plists: one level deep, through a handle of the folder, no link followed,
  each plist read up to 1 MiB through its own handle and parsed in memory (the parser of
  `core/apps`). A plist that cannot be read or parsed is still a row, with state `unreadable`.
- launchd state: `/bin/launchctl` run as the person, as an owner command (absolute path, vetted
  binary, fixed environment, no shell, a timeout), with these forms only: `list`,
  `print gui/<uid>`, `print gui/<uid>/<label>`, `print system`, `print system/<label>`,
  `print-disabled gui/<uid>`, `print-disabled system`. `<uid>` is the engine's own real user id,
  never a value from a request. `<label>` passes the label rule of the root engine
  (`validLabel`).
- launchd's map of login helpers to apps, `loginitems.<uid>.plist` of the engine's own user id
  only: read through its folder's handle, size capped, parsed in memory, never written. Its format
  is private, so a file that does not parse gives a note and no login helper rows of gone apps.
- The app index of part 4, built the same way and with the same completeness rule.

Why `launchctl` and not launchd's files: its output is not an API either, but it is the interface
launchd offers to administrators, and its exit status (0 known, 113 unknown) is reliable. Parsing
is strict and fails closed: any text the parser does not expect makes that figure `unknown`,
never "off" or "not loaded".

### 3.2 Fields of a row

| Field | Meaning |
|---|---|
| `id` | Opaque row id inside one snapshot. What an action names |
| `kind`, `scope` | From 3.1 |
| `label` | The plist's `Label`, or the service label launchd reports |
| `plist` | The plist's path, when there is one. Shown, never taken back in a request |
| `app`, `app_name`, `match` | The app it belongs to (3.3), and how it was tied |
| `program` | The program it runs: `Program`, else the first entry of `ProgramArguments`, else `BundleProgram` resolved inside its app. For an interpreter (a fixed list: the shells in `/bin`, `/usr/bin/python3`, `perl`, `ruby`, `osascript`, `/usr/bin/env`), also the first later argument that is an absolute path: the script |
| `program_state` | `present`, `missing`, or `unknown`. `missing` only when an absolute path leads to nothing on the system's own volumes (the root engine's `programPresent` rule); anything in doubt is `unknown` |
| `starts` | When it starts, from the plist: at load, kept alive, every N seconds, at set times, on a path change, on demand. Display only |
| `enabled` | `on`, `off`, or `unknown`. The launchd override for the label in its domain wins; with none, the plist's `Disabled` key; with neither, `on` |
| `loaded` | `yes`, `no`, `unknown`, from the exit status of `print <domain>/<label>`. `loaded_from` is the plist path launchd reports, when it can be read |
| `running` | The pid when launchd reports one (`list` for the person's domain, `print` for the system). Otherwise none or `unknown` |
| `broken` | True when the program is `missing`, or the app it is tied to by launchd or by its record is not installed and Launch Services does not know it |
| `change` | Who can change it: `you`, `administrator`, `system-settings`, `with-app`, `nobody` |
| `why_not` | The reason an action is not offered: one of the codes of section 6 |

What is never read, shown, logged or sent: the plist's `EnvironmentVariables`, every argument but
the program and the script, and the environment and arguments blocks of `launchctl print`. Plists
anyone can read hold secrets (seen on the reference Mac). The parser takes the named keys it needs
and drops the rest; the engine never forwards raw `launchctl` text.

### 3.3 The app an item belongs to

Exact rules only, in this order; the first that answers wins:

1. `program`: the program path lies inside an installed app bundle (the outermost bundle of the
   path, compared with the index by path).
2. `registered`: launchd's parent bundle id for an app service, or the app of a login helper
   record, is an installed app's id.
3. `declared`: `AssociatedBundleIdentifiers` in the plist names exactly one installed app. If it
   names several, the row shows all of them and `match` is `declared-several`.
4. `id`: the label, or the plist's name without `.plist`, equals an installed app's bundle id or
   one of its nested ids. Nested ids already carry the labels of jobs inside the bundle and the
   keys of `SMPrivilegedExecutables` (part 4 section 4).

Nothing else ties an item to an app: no prefix, no vendor part, no name. Apple's private
attribution file is not used. An item tied to no app shows "no app"; that is normal for the
person's own agents and for command line tools.

An app named by rule 2 or 3 that is not installed makes the row `broken` ("its app is gone"), but
only when the index is complete (part 4 section 4); with an incomplete index the row says the app
could not be checked.

## 4. What is NOT listed, and why

| Not listed | Why |
|---|---|
| Apple's jobs in `/System/Library/LaunchAgents` and `LaunchDaemons` | They are macOS. They sit on the sealed system volume. The count is in a note |
| Apple's app services and labels starting `com.apple.` in the domains | Same. One in `/Library` is listed, and locked (`apple`) |
| Open at Login entries | They are kept by macOS where only root can read them, and no supported call lists another app's entries. AppleScript through System Events would need the Automation permission and a script interpreter or Apple Events from the app, which Preen forbids. The section shows a note and a button to the Login Items page of System Settings. A read through the root engine is open question 2 |
| launchd overrides with no plist and no service | They do nothing now. The count is in a note. Preen does not edit launchd's databases |
| Other users' agents and records | Preen never reads another user's home or records. `all-users` agents are listed because they run for this person too |
| Kernel and system extensions, privileged helper tools | Not started by these lists. Extensions are shown by part 4; helper tools by part 5 |
| Cron jobs, `periodic`, login hooks | Cron is not launchd; `periodic` is gone (foundation section 2); login hooks are long unsupported. Known gap for cron |

## 5. Actions

Three actions, each on one row of a snapshot: `disable`, `enable`, `remove`.

### 5.1 Which action, for which item

| Row | Disable | Enable | Remove |
|---|---|---|---|
| `agent`, `user` | you | you | you: the plist goes to your Trash |
| `agent`, `all-users` | you, for yourself only | you | administrator, only when its app is gone (5.5) |
| `daemon` | administrator (new root actions, 5.5) | administrator | administrator, only when its app is gone (5.5) |
| `app-service` | System Settings | System Settings | with its app (part 4) |
| `login-helper` of an installed app | System Settings | System Settings | with its app |
| `login-helper` of a gone app | none | none | none: shown as broken, with the reason |

A daemon is off for everyone. An `all-users` agent switched off by the person stays on for other
users; the confirmation says so.

### 5.2 Disable (as the person)

1. Every check of section 6, made again.
2. `launchctl disable gui/<uid>/<label>`. This writes the override; it lasts across restarts.
3. If the label is loaded in `gui/<uid>` from the plist of the row: `launchctl bootout
   gui/<uid>/<label>`. This stops the program now. Loaded from another plist: the action is refused
   at step 1 (`loaded-elsewhere`) and nothing is run.
4. Read again: the override must be `disabled` and the label not loaded. Otherwise `failed`.

Disable stops the program now, not only from the next login. One line why: the person who switches
an item off expects it gone now, and a kept-alive agent would otherwise run until logout. The
confirmation names the program that stops. Reversible by Enable.

Results: `done`; `failed` with `disable-failed` (nothing changed) or `stop-failed` (off from the
next login, still running now; the detail says so); `refused` with a reason.

### 5.3 Enable (as the person)

1. Every check of section 6, made again.
2. `launchctl enable gui/<uid>/<label>`.
3. If not loaded: `launchctl bootstrap gui/<uid> <plist>`, where `<plist>` is the path of the row's
   plist, opened again and checked against the snapshot's identity. A plist whose `RunAtLoad` is
   false is loaded and waits for its trigger, as at login.
4. Read again: override `enabled`, label loaded. A bootstrap that fails leaves the item enabled
   from the next login, and the result says so (`load-failed`).

### 5.4 Remove (as the person, `agent` in `~/Library/LaunchAgents` only)

1. Every check of section 6, made again, and the plist is owned by the person (`not-yours`
   otherwise).
2. If loaded from this plist: `launchctl bootout gui/<uid>/<label>`. If that fails, nothing is
   moved (`stop-failed`).
3. The plist is moved to the person's Trash by the existing Trash mover, with the foundation's
   rules: parent opened again with no link, identity checked before and after, a failed move never
   becomes a delete. `~/Library/LaunchAgents` stays root protected; the startup module gets its own
   narrow check for exactly one shape: a regular file directly in that folder, named `*.plist`,
   that a row of this snapshot names. The general path check is not loosened.
4. No override is written. One line why: overrides outlive their items (60 here, many for removed
   apps); a person who wants an item kept off when its app writes it again uses Disable.

Put Back restores the file; Enable then loads it. The result says both. When the row is tied to an
installed app, the confirmation adds that the app may write it again on its next launch.

### 5.5 Through the root engine

New typed actions of `preen root`, in the style of part 5 section 4. No command, no free path.

| Action | Arguments | What it does |
|---|---|---|
| `disable-daemon` | label | `launchctl disable system/<label>`, then `bootout system/<label>` when it is loaded from its plist |
| `enable-daemon` | label | `launchctl enable system/<label>`, then `bootstrap system /Library/LaunchDaemons/<label>.plist` when it is not loaded |

The root engine checks, from scratch, all of these:

- the existing gate: effective user root, a usable person, the "asked" line written first;
- `validLabel`; not `com.apple.`; not Preen's own (section 6);
- the plist is exactly `/Library/LaunchDaemons/<label>.plist`, opened through the folder's handle
  with no link, a regular file owned by root and not writable by group or others, read and parsed,
  and its `Label` equals the file name (the rule of part 5 step 2a). The path is built from the
  label; no request carries it;
- it builds the app index itself and ties the plist to an app by the rules of 3.3. A protected app
  (section 6) is refused. An incomplete index is refused (`index-unsure`), since the lock may
  depend on it;
- for disable: the loaded state through the existing `loadedFromPlist`; loaded from another plist
  is refused before anything runs;
- afterwards the state is read again, as in 5.2 and 5.3.

The program `launchctl` stays the one program the root engine starts.

Removal under `/Library` adds no new action. A `daemon` or an `all-users` agent whose app is gone
is removed by the existing `stop-daemon` and `remove-system-file`, with every rule of part 5
unchanged: the id has three parts, no installed app carries it, Launch Services does not know it,
its program is gone, and it is moved to the person's Trash. An item of an installed app, or one
whose program still exists (the command line tool's daemon here), is refused there, and the row
says "goes with its app" or gives the refusal. Disable is offered instead.

`disable` of an `all-users` agent needs no root: the override is the person's own.

Until the helper of part 5 exists, the window shows the exact command
(`sudo preen root disable-daemon <label>`) with a Copy button, and the command line prints it.

### 5.6 Shown, with instructions only

- App services and login helpers of installed apps: macOS offers no supported call to change
  another app's registration. The row says "switch it off in System Settings, General, Login Items"
  and the window's button opens that page through `SMAppService.openSystemSettingsLoginItems()`.
  Remove says "goes with its app" and points to the Applications module. One line why `launchctl
  disable` is not used on them: macOS's list would then disagree with launchd, and its behaviour
  there is not known (open question 1).
- Login helper records of a gone app: nothing runs (the helper is gone with its app). The row is
  `broken`, and says there is no supported way to remove the record; it is a few bytes. Preen never
  edits launchd's private files.
- Open at Login: the note and the button of section 4.

## 6. Safety rules

Locked rows. Listed, with the reason, and no action is ever done on them:

| Reason | Rows |
|---|---|
| `apple` | label starts with `com.apple.`; or the program is under `/System`, `/usr` (but not `/usr/local`), `/bin`, `/sbin`, `/Library/Apple`; or the app is Apple's |
| `preen` | label is Preen's bundle id or starts with it at a dot; the program is inside Preen's bundle, is the running engine, or is Preen's helper |
| `protected` | tied to an app of the protected-apps catalogue (password managers, VPNs, security tools). Switching those off weakens the Mac without a sign; the person changes them in the tool itself. The catalogue entry for Tailscale is corrected to its real id |
| `this-session` | its running program is the engine or one of the engine's ancestors (the app, the terminal), by the ancestor walk of the memory module; or it runs and the chain could not be read |
| `loaded-elsewhere` | launchd loaded the label from another plist than the row's |
| `link` | the plist is a link |
| `state-unknown` | `enabled` or `loaded` is `unknown`: Preen does not act on a guess |
| `index-unsure` | the app index is incomplete and the row's lock depends on its app |
| `no-session` | there is no `gui/<uid>` domain (the engine runs without a login session) |
| `not-yours` | Remove only: the plist in the home is not owned by the person |

Checked again right before acting, all of it: the snapshot is known and at most 15 minutes old; the
row was not already acted on in this snapshot; the plist is opened again through the folder's
handle with no link, and has the snapshot's identity (device, inode, type, creation time); its
`Label` is read again and equals the row's; the app tie and the locks above are worked out again
from a fresh read; the launchd state is read again. Anything different refuses the action with
`changed`, and the window takes a fresh snapshot.

No request carries a path, a label or a domain. A request names a snapshot and a row. The engine
builds every `launchctl` argument list itself from a checked label, the engine's own user id and a
plist path the engine found. On the command line a name selects one row of a fresh snapshot
(section 7).

Every action writes an "asked" line to the operations log before it runs anything and an outcome
line after, as memory's quit does. If the asked line cannot be written, nothing runs. The record
kind is `startup`: time, action, label, kind, scope, plist path, app, the `launchctl` forms run and
their exit status, state (`asked`, `done`, `failed`, `refused`), reason, detail, and for a removal
the place in the Trash. Arguments of the job are never written. Root actions write the existing
`root` record.

Preen never switches anything off by itself, by a list, or after a scan. There is no selection of
several rows and no "all".

## 7. Protocol, command line, window

Protocol (additive; `hello` lists the capability `startup`):

- Request `startup`: takes a snapshot. Event `startup`: the snapshot id, its time, the rows, the
  section notes (Apple's count, stale overrides count, Open at Login note, an incomplete index).
- Request `startup_change`: `snapshot`, `row`, `action` (`disable`, `enable`, `remove`), `dry_run`.
  `dry_run` is required, as for `execute`. Event `startup_done`: the result with state, reason,
  detail, the row's new state, and the place in the Trash for a removal. A dry run makes every check
  and runs nothing.
- The engine keeps the last eight snapshots for 15 minutes. An older one is answered with
  `unknown-snapshot`.

Command line:

| Command | What it does |
|---|---|
| `preen startup` | The three sections with each row's label, app, program, state and who can change it; the notes. `--json` |
| `preen startup disable NAME` | Dry run: every check, and what would run |
| `preen startup disable NAME --apply` | Asks yes at the terminal, then disables. `--yes` stands for that yes |
| `preen startup enable NAME [--apply] [--yes]` | The same for enable |
| `preen startup remove NAME [--apply]` | The same for remove. The yes is always typed at a terminal; `--yes` does not stand for it, as for Force Quit |

`NAME` is a label, a plist file name, or an app's name or bundle id, and must select exactly one
row; otherwise the matches are listed and nothing is done (exit code 2). A row that needs an
administrator prints the `sudo preen root ...` line and exits 2. A row for System Settings prints
where to go and exits 2.

Window: a sidebar entry "Startup" under the Memory entry. One screen:

- Three sections: Login items, Launch agents, Launch daemons. Filters All, On, Off, Broken.
  Search; sort by name or app.
- A row: app name (or label when there is none), label, program, and chips for running, off,
  broken, "missing program". No app icons (the app does not load other bundles' resources).
- A switch per row for disable and enable where the person can change it; a Remove button where
  Remove is offered; a lock with the reason in words otherwise. A row for System Settings has an
  "Open Login Items settings" button. A row for an administrator shows the command with Copy.
- Confirmation before each action, naming the item, its app, the program that stops, and for an
  app's item "some apps need their items to work". For an `all-users` agent: "only for you".
- After each action the list is read again.
- The app needs one more allowed call in its source check: `SMAppService.openSystemSettingsLoginItems()`,
  in one file.

## 8. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen | Source |
|---|---|---|---|
| Where the lists live | Version 5: Login Items and Background Items in the Performance tool. Older: Login Items and Launch Agents in Optimization | A module of its own, "Startup", with three sections | https://macpaw.com/support/cleanmymac/knowledgebase/explore-login-items ; https://macpaw.com/support/cleanmymac-x/knowledgebase/optimization |
| Agents and daemons apart | Version 5 lists one Background Items list | Split by kind and scope, because who can change each differs | https://macpaw.com/support/cleanmymac/knowledgebase/manage-background-items |
| Switch off without removing | Older: an Enable or Disable status per item, click to switch. Version 5: not documented | A switch per row, reversible | https://macpaw.com/support/cleanmymac-x/knowledgebase/optimization |
| Remove | Select, Remove; the older help says it cannot be undone | One row at a time, the plist to the Trash, Put Back restores it | same; foundation section 7 |
| Items tied to an app | Older: some items have no checkbox and go only with their app, but can still be switched | The same: app services, login helpers and system files of installed apps go with their app; the switch is offered where macOS allows it | https://macpaw.com/support/cleanmymac-x/knowledgebase/optimization |
| Broken login items | A group of System Junk, all selected | A Broken filter here, never selected. A broken plist can be removed; a launchd record cannot | https://macpaw.com/support/cleanmymac/knowledgebase/system-junk-cleanup-list |
| Warning | "Some apps need their background items" | Said in every confirmation for an app's item, with the app's name | https://macpaw.com/support/cleanmymac/knowledgebase/manage-background-items |
| Select All | Exists in version 5 | None. One row per action, each checked and logged | same |
| Administrator | A root helper, its use here not documented | The root engine's typed actions; until the helper, the `sudo` line | https://macpaw.com/support/cleanmymac/knowledgebase/cleanmymac-agent |
| Explanation of unknown items | An AI explanation on macOS 26 | None. The row shows the facts: app, program, when it starts | https://macpaw.com/support/cleanmymac/knowledgebase/explore-login-items |
| Reveal in Finder, Get Info | Context menu | The plist path is shown. Reveal is a known gap (the app's own rule limits its file calls) | same |

These rows move into foundation section 17 when the module is built.

## 9. Safety summary

- Reading needs no special rights and changes nothing.
- Preen changes one item per click or command, never by itself, never by a list.
- An action names a checked row of a snapshot, never a path, label or domain.
- Apple's items, Preen's own, protected apps' items and items of the running session are listed
  and locked.
- Every check is made again right before acting; a state Preen cannot read is not acted on.
- Disable and enable go through `launchctl` only. Removal is a move to the Trash, after the job is
  stopped; a failed stop moves nothing.
- Root does only `disable-daemon`, `enable-daemon` and the existing actions of part 5, unchanged.
- Arguments and environment of jobs are never shown, logged or sent.
- launchd's private files and the BTM store are never written.
- Every action is in the operations log, asked and outcome.

## 10. Tests

- Seams: the `launchctl` runner (it answers from a table of recorded exit statuses and texts), the
  three folders (test builds point them into the fake home and the fake system root), the app index
  (the part 4 test seams), the Trash mover (the existing stand-in), the user id, the ancestor
  chain. No test runs `launchctl`, reads the real folders or launchd's files, or moves a real file.
- The recorded `launchctl` texts are written by hand in the shapes of the research file. Nothing
  is pasted from a real Mac: real output holds environments and arguments.
- Parsers: every expected shape, and for each a broken form that must give `unknown`.
- Rows: each kind of 3.1, each attribution rule and its order, interpreters, `missing` against
  `unknown` programs, overrides against the `Disabled` key, the merge of a domain service with its
  plist, the secret-dropping rule (a plist with a token in its arguments and environment must not
  show the token anywhere in a row, an event or a log line).
- Actions: each lock; each re-check (identity, label, loaded elsewhere, state changed); the exact
  argument lists run, in order; each failure path (disable fails, bootout fails, bootstrap fails,
  move fails); asked-then-outcome lines; nothing run when the asked line fails; a dry run runs
  nothing.
- Root actions: as part 5, as the person with the effective user behind a seam.
- Protocol goldens and command line goldens; the window against recorded streams.
- On the reference Mac, without the owner: `preen startup` compared with the survey. With the owner
  at the keyboard: disable, enable and remove of an agent the check installs itself; the root
  actions under `sudo`.

## 11. Known gaps

- Open at Login entries are not listed (section 4, open question 2).
- Whether macOS allows an item in the background (the BTM switch) is not shown. A supported call,
  `statusForLegacyPlist`, is reported to answer wrongly since macOS 14.5; it can be added once it
  is tried here.
- A daemon whose file name is not its label is listed and can be read, but cannot be switched by
  the root actions (the rule of part 5).
- Cron jobs are not listed.
- No Reveal in Finder.
- An app can switch its item on again; Preen does not watch for it. The row shows the state at the
  last read.

## 12. Open questions for the owner

1. Should Preen also switch app services off with `launchctl disable`, behind macOS's Login Items
   list? Recommendation: no. Open System Settings instead; the behaviour is unsupported and not
   known.
2. Once the helper of part 5 exists, may the root engine read the BTM store (`sfltool dumpbtm`),
   read only, the person's records only, to list Open at Login? Recommendation: yes, as a later
   step, failing closed on any unknown text.
3. Disable stops the program now as well as at the next login. Agreed? Recommendation: yes.
4. No selection of several rows and no "remove all broken", unlike CleanMyMac's Select All.
   Agreed for this version? Recommendation: yes.
5. Broken login helper records of gone apps stay listed with no action, since only launchd's
   private file holds them. Agreed? Recommendation: yes.

Settled for the build on 2026-11-15, each as recommended above, until the owner says otherwise:
app services are not switched off through `launchctl` (System Settings is opened); reading the
background items store as root waits for the helper of part 5; Disable stops the program now;
there is no selection of several rows; broken login helper records stay listed with no action.
