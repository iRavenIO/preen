# Preen

Preen is a Mac cleaner. It scans, shows what it found with sizes, lets you choose, cleans, and
reports. It is made for a developer's Mac, so it knows the caches, logs, reports and leftovers
that pile up there. It hides no finding.

Preen is a preview (version 0.3.2). It is source-available: free to install and use, and its source can be
read; the terms are in the section Licence. It needs macOS 14 or later and runs on Apple silicon and Intel Macs.

New in 0.3.2 (see `CHANGELOG.md` for the whole list):

- Protection: a scan for malware and adware, with quarantine and scans on a schedule.
- Firewall: known malware, phishing and cryptomining sites are blocked from the first start, and so are
  connections to North Korea and Iran until you turn those two lists off. You choose what else to block: ads and
  trackers, kinds of content, a country or a city, or a list of your own. A blocked site can be allowed for a set
  time after Touch ID or your password. For a site of a Content list, a panel at the menu bar asks first.
- Network: a live world map of where the Mac connects, a card for each app, and the history of past requests.
- Overview: one scan that also covers malware, large files and the network.
- Files: the Downloads folder, duplicate files and folder sizes.

The firewall needs the administrator helper. It blocks by site, list and place, not by app.

New in 0.2.0:

- Permissions of every app: Preen finds your own privacy choices again on macOS 27, and lists the permissions of
  apps that are gone and of command line tools.
- Startup items of the whole Mac: with the helper, the launch daemons and agents that run for all users can be
  switched off and on, and removed when they are broken. Each says who signed its program and what it may do.
- Uninstalling apps that need an administrator: with the helper, Preen removes apps owned by the system (most App
  Store apps, iPhone and iPad apps) and apps with launch daemons and helper tools, together with their files under
  `/Library`.
- Apps that macOS keeps, such as Safari, are listed with the reason and are never offered.
- A calm window: a warning look only where you could lose data, a smallest window size, and pages that scroll up and
  down with no scroll bar.
- A fix for a crash of the Overview on macOS 26.

Version 0.2.1 fixes what the first run of 0.2.0 on a real Mac showed (see `CHANGELOG.md`): the uninstall of
apps that root owns, the order of an uninstall, the wait after a stop, and the reading of privacy permissions.

Version 0.2.2 opens Preen at login, with only its menu bar item, once it is installed in Applications. It can
be turned off in Settings. Preen has a new icon, and its source code has a new licence (see Licence).

All of this is tested by Preen's own tests and has not yet been run on a real Mac (see Status).

It comes as a window app, `Preen.app`, and as a command line, `preen`. Both use the same engine.
The engine holds every rule and does every removal. The window only shows what the engine reports
and sends what you select.

## Install

There are two ways. Use either one.

**The installer package (easiest).** Download `Preen-<version>.pkg` from the releases page and
double-click it. It puts Preen in Applications and opens it. Preen then shows a setup screen that
walks you through two steps: Full Disk Access and the optional administrator helper. Each step has
one button and a short numbered guide, and ticks itself a moment after you switch it on. macOS lets
only you switch those two on, so the installer cannot do it. When both are done, Preen offers the
first full scan.

**The disk image.** Download `Preen-<version>.dmg`, open it and drag Preen to Applications. Open it
from there. Then do the setup by hand:

1. Give Preen Full Disk Access (see "Full Disk Access" below). Without it, some folders show as
   `no-access`.
2. Optional: install the administrator helper for system caches, logs and crash reports, apps that
   need an administrator, and the startup items of the whole Mac. Open Settings, press Install
   Helper, then switch Preen on in System Settings, Login Items. macOS asks for an administrator
   password. Preen never sees it. See "The administrator helper".

Each release comes with a `.sha256` file. Compare it with `shasum -a 256 <file>`.
The helper only works when Preen runs from the Applications folder.

### Remove Preen

Open Settings and press Remove Helper. Quit Preen, then move it from Applications to the Trash.

## Build from source

You need macOS, Go 1.27, Xcode command line tools (`xcode-select --install`, the engine uses cgo)
and Swift 6 for the window app.

```
make build      # universal binary (arm64 and amd64) in build/preen
make app        # build/Preen.app, signed for this Mac only (ad hoc)
make app SIGN_ID="Developer ID Application: ..."   # signed with your own identity
make app-check  # check the bundle layout, the helper and the signing requirements
make test       # engine tests with and without the test tag, app tests, source check test
make vet        # go vet, gofmt, swift build, and a check that the app cannot change files
make screens    # render every window screen to docs/screens
```

`make app` builds the window, the engine and the root helper, and puts them in one bundle. The
helper and its launchd plist are inside it: `Contents/MacOS/preen-helper` and
`Contents/Library/LaunchDaemons/dev.koushamad.preen.helper.plist`. macOS runs the helper only
for an app signed with a real identity and placed in `/Applications`. An ad hoc build cannot use it.

To make the disk image people download, run `app/Tools/release.sh <version>`. It needs `SIGN_ID`
and, to notarize, `NOTARY_KEY`, `NOTARY_KEY_ID` and `NOTARY_ISSUER` in the environment. The script
says at its top what each one is.

## Status

Preen is a preview. This list says what exists and how far it has been tried.

What works in the window and on the command line:

- Overview: a full scan of the Mac, ending in one plan and one button.
- Junk files: user caches, logs, crash reports, browser caches, Trash, old installers, Mail
  downloads, iOS backups.
- Developer data, virtual machines and AI models: Xcode data, simulators, package caches, project
  build folders, virtual machine disks, local models.
- Applications: uninstall, reset (remove an app's data, keep the app) and leftovers of apps that
  are gone. With the helper: apps that need an administrator, with their daemons and helper tools.
- Permissions: which apps hold which privacy permissions, and reset; leftover permissions of apps
  and tools that are gone, and the command line tools.
- Startup: login items, launch agents and launch daemons; switch off, on, or move to the Trash.
  With the helper: the same for the items of the whole Mac, with who signed each and what it may do.
- Memory: the figures, the biggest consumers, Quit for one app, and emptying the file cache.
- The menu bar item, with CPU, battery, network and Trash.
- Files: large and old files, the Downloads folder, duplicate files and folder sizes.
- Protection: the malware and adware scan, quarantine and scheduled scans.
- Firewall (with the helper): lists by category, own lists, rules for a domain, an address, a country or a
  city, the log of blocked requests, the timed allow and the panel that asks before a site stays blocked.
- Network (with the helper): the live map, a card per app and the history of requests.
- The administrator helper, with system caches, system logs and system crash reports, apps and
  startup items of the whole Mac.

What was run on a real Mac:

- The Junk files scan.
- Installing the helper, allowing it in Login Items, and the helper's Full Disk Access line in Settings.
- The helper's scan of system caches, system crash reports and system logs, and `sudo preen root scan`.
- On macOS 27.2.1, reading the privacy permissions: with Full Disk Access Preen reads the Mac's own list
  (Accessibility, Developer Tools, Full Disk Access). macOS keeps your own list (Camera, Microphone and
  the like) to itself on that version, and Preen says so.
- The Overview scan and the Apps list with the helper on: apps that root owns are offered for removal as
  administrator, and the helper stays ready while the window comes and goes.

Everything else is tested, not yet run on a real Mac. All of 0.3.2 is in that list: Protection, the Firewall
(never run against the real pf), the Network screen, the new Files and menu bar parts. That includes a real clean, a real uninstall
and reset, Quit, `purge`, Startup changes, a clean from the Overview, Permissions reset, the menu bar
item, and every clean and restore through the helper. Most of what is new in 0.2.0 is in that list: the
leftover permissions, the changes to the startup items of the whole Mac, the uninstall
of apps that need an administrator and their Restore, the installer's pages, the smallest window, and
the crash fix on macOS 26. The hand tests are listed in `docs/design/`, those of 0.2.0 in order in
`docs/design/2026-11-17-part8-permissions-startup-uninstall-all.md` section 11. Of the fixes of 0.2.1, the
real uninstall of an app that root owns and the startup changes are in that list too; their hand tests are
in `docs/design/2026-11-20-fixes-0.2.1.md` section 9. Treat these features as new.

What is coming:

- Blocking by app: a network filter, and a mode that asks about each new connection. It needs an entitlement
  from Apple. Today the "Internet" switch of an app is saved and blocks nothing.
- A check of the instruction and memory files of AI coding assistants.
- Updates inside the app and newer block lists without a new release.
- Resetting the leftover permissions of apps that are gone, once a hand test shows macOS allows it.
- The background items as macOS lists them, read only.
- Stopping the background jobs an app registers from inside itself, so such apps can be uninstalled
  while those jobs run.
- Watching and protecting files as they change. It needs an entitlement from Apple.

The design is in `docs/design/`, the plans in `docs/plans/`, and pictures of the window screens
in `docs/screens/`.

## The administrator helper

Some files on a Mac belong to the system, and a normal app cannot change them. The helper is a
copy of Preen's engine that runs as root (the Mac's administrator account) to reach those files.
macOS starts it only when Preen needs it. You approve it once, in System Settings.

What it does today:

- It scans and cleans system caches, system logs and system crash reports.
- It uninstalls apps that need an administrator: apps owned by the system, and apps with launch
  daemons or helper tools. It stops their daemons first, then moves the app, then their files under
  `/Library`. Your own files of the app go first, and its permissions are reset, as for any uninstall.
- It lists the launch daemons and agents in `/Library`, says who signed each program, switches a
  daemon off and on, and removes an item whose program is gone.

What it never does:

- It moves items to your Trash. It never deletes them.
- It takes no path and no command from the app. The app names a kind of work, and the helper
  works out the places itself, from its own list.
- It answers only the signed Preen app, and only for an administrator.
- It does not skip a check. Every clean has a plan and a confirmation. The confirmation names
  the system items apart from your own.
- It will not move more than 300 items or 64 GB in one clean.
- It is a separate program. The window itself never runs as root. The design has it exit when Preen is
  done with it (tested, not yet run on a real Mac).

What it moved can be put back with Restore, in the window or on the command line. The Finder's
Put Back does not work for these items. Restore is available for an item of at most 256 MB and
100,000 files; a bigger one, such as most apps, stays in your Trash and is yours, and you can drag it
back. A restored app is checked: the result says whether its signature still checks out.

The command line twin needs `sudo`:

```
sudo preen root scan [module...]     # list the system's own places; nothing changes
sudo preen root clean [module...]    # dry run; add --apply to move items to your Trash
sudo preen root moves                # what was moved for you, and what can be done with it
sudo preen root restore ID           # put one move back (--apply to do it)
sudo preen root finish ID            # finish a move that stopped half way (--apply to do it)
sudo preen root forget-helper-floor  # let an older build of the helper run again
```

The helper refuses a build older than one that ran before. `forget-helper-floor` lifts that on
purpose. Each command also takes `--dry-run`, which needs no root.

To remove the helper, open Settings and press Remove Helper. Its log and one small file with the
highest build it ran stay in root's folder `/var/root/Library/Application Support/preen`.

## Commands

Everything is a dry run unless you say `--apply`.

```
preen scan                       # list every group and finding, with sizes
preen scan --json                # the same for scripts

preen clean                      # dry run of what a scan marks [x]
preen clean --apply              # remove those items
preen clean --json               # one JSON object instead of text
```

`preen clean` starts from the items a scan marks `[x]` (the safe ones) and then adds or
removes. Group and rule ids are the ones `preen scan` prints. Item ids and exact paths
both work for `--item`. All of these except `--all` and `--none` can be repeated.

```
preen clean --all                          # every item listed
preen clean --none --group user-logs       # start from nothing, take one group
preen clean --rule cleanup.user-caches     # also take every item of one rule
preen clean --item ~/Downloads/old.dmg     # also take one item
preen clean --except-group trash           # leave a group out
preen clean --except-rule browser.chrome-cache
preen clean --except-item ~/Library/Caches/plaincache
```

Other commands:

```
preen rules                      # list the catalogue entries
preen ignore add ~/Library/Caches/keep-me   # never offer this path again
preen ignore list                # also: preen ignore remove PATH
preen log -n 20                  # the last 20 lines of the operations log
preen doctor                     # versions, Full Disk Access, readable folders
preen scan --module developer    # also virtual-machines, ai-models, or all
preen roots add ~/Sites          # where to look for project build folders
preen serve                      # JSON lines on stdin and stdout, for the app
```

A selector that names no group, rule or item stops the command before anything runs.
`preen log` shows one line per item, and after a real run one more line with the counts,
the space freed and the free space before and after.

## Delete permanently

The Trash is the default. For one run you can choose to delete instead, and nothing is kept in
the Trash. The choice is never remembered. It is made again for every run.

```
preen clean ... --delete-permanently            # dry run: says what would be deleted permanently
preen clean ... --apply --delete-permanently    # the real run
```

In the window, pick "Delete permanently" next to the Dry run switch. The window then asks for a
yes that names each app, the number of items and their size, and says it cannot be undone.

Only these kinds are deleted permanently:

- Caches that tools fetch again: Xcode module and documentation caches, Maven, pnpm, CocoaPods
  and Playwright browsers.
- Installers and disk images in Downloads that are older than 30 days.
- In Applications: an app you own and can remove alone, the data that is tied to it by its exact id
  or sandbox container, and the leftovers of apps that are gone.

Caches and logs that Preen deletes anyway stay deleted, with or without the choice.

Everything else in the same run still goes to the Trash. Never deleted permanently: items marked
never-auto (virtual machines, AI models, iOS backups), anything that holds your documents, data
shared by several apps or matched only by name, apps that need the Finder or an administrator,
files under `/Library`, startup plists, Xcode archives, Mail downloads and everything in the Files
module.

At a terminal, `--apply --delete-permanently` shows the list and asks you to type the number of
items. Any other answer stops the run with exit code 3 and deletes nothing. No flag answers for
you. Without a terminal the command refuses before it scans. It is never done as root.

If a delete stops halfway, the item is reported as failed and what was already deleted stays
deleted. A failed delete never falls back to the Trash. The log has a line before each permanent
delete, so a line without an outcome shows where a run stopped.

## What Cleanup covers

| Group | Risk | Preselected |
|---|---|---|
| User caches | safe | yes |
| User logs | safe | yes |
| Crash and diagnostic reports | safe | yes |
| Browser caches | safe | yes |
| Trash | review | no |
| Old installers and disk images in Downloads (older than 30 days) | review | no |
| Mail downloads | review | no |
| iOS device backups | never-auto | no |

Every group is listed, also when it is empty or cannot be read. Nothing found is hidden.
Only safe items that were read completely and whose app is not running are preselected.

The Trash group is part of a clean: it is ticked after a scan and a clean empties it for real,
after the confirmation that gives its count and size. Take it out with `--except-group trash`,
or untick it in the window. Trash folders on other volumes are not covered yet.

## Applications

```
preen scan applications                      # installed apps with their parts, then the leftovers
preen clean applications --app "Name"        # dry run: the app and its default parts to the Trash
preen clean applications --reset "Name"      # dry run: its default parts only, the app stays
preen clean applications --group leftovers   # dry run: the leftovers of apps that are gone
preen clean applications --app "Name" --apply
```

`--app` and `--reset` take a name, a bundle id or a bundle path, and one app each. A name that
fits more than one bundle selects nothing and lists them with their paths. `--all` and
`--group installed-apps` are refused for this module: apps are taken one at a time. Everything is
a dry run unless you add `--apply`.

### What Applications covers

- Uninstall: the app bundle and the parts Preen can tie to it (support files, caches, the sandbox
  container, scripts, saved window state, logs, web data, the app's own preference file and its
  launch agents). Everything goes to the Trash, unless you choose to delete permanently (see
  below). All parts go first and the app last; if a part did not go, the app stays in place and
  still starts. In a permanent run the app goes first, and if it does not go, none of its data is
  touched.
- Reset: the same parts without the app.
- Leftovers: data of apps that are no longer installed, found by the shape of the app's id and
  only when something shows that the id belonged to an app. Nothing is preselected, and nothing is
  offered while the list of installed apps cannot be trusted or when something inside changed in
  the last 30 days.
- Files for all users: launch daemons, launch agents, privileged helper tools and support folders
  under `/Library` that are named by an app's id are listed as `System file`, under the app or among
  the leftovers. They need an administrator. With the helper, the window removes them with their app:
  choosing the app takes them along, and the confirmation names them. If one of them cannot go, the
  app is not uninstalled in that run. Leftovers of apps that are gone are listed and never ticked for
  you. On the command line, which has no helper, `preen scan applications` prints the commands for an
  app that is gone (`sudo preen root stop-daemon` and `sudo preen root remove-system-file`); for an
  installed app the files go after the app is uninstalled.
- Last opened and Unused: an app not opened for six months is unused. An app with no last-opened
  date is never called unused.

What is refused, and why:

- Apps that macOS keeps (Safari, the apps in `/System/Applications`) are listed with "macOS keeps
  this app" and are never offered. Apple's other apps are not uninstalled either, and their parts are
  not offered, because they hold system data.
- An app that is running is refused until you quit it, or until you let Preen ask it to quit (see
  below).
- An app that holds a system extension is refused: macOS removes the extension only when you drag
  the app to the Trash in the Finder. The window has Show in Finder and a button to Login Items and
  Extensions in System Settings.
- An app with no bundle id, or that belongs to another account on this Mac, is listed with the
  reason and left alone.
- An app that needs an administrator (owned by the system, as most App Store apps and all iPhone and
  iPad apps are, in a folder you cannot write to, or with a launch daemon or helper tool) is removed
  by the helper when it is on. The helper stops the app's daemons first, moves the app to your Trash
  and gives it to you, then moves its files under `/Library`. If macOS refuses because of App
  Management, the window says so and opens that page of System Settings. An app whose background
  job, registered from inside the app, still runs is refused with the steps to switch it off in
  System Settings.
- Without the helper, an app owned by another user that has nothing else against it is moved by
  asking macOS to recycle it, which is what dragging it to the Trash does. macOS should show its own
  password dialog; Preen never sees the password. The app is never ticked for you. This has not been
  tried on a real app yet. If the dialog does not appear, or you cancel it, the app stays where it is
  and the item fails with the message macOS gave.
- Password managers, VPNs and similar apps are `never-auto`: each is confirmed on its own.
- A part that several apps share stays unless every one of those apps is in the same run.
- A part that holds documents, or something of another module, is ticked on its own, never with
  its app.
- A weak match (the folder is only named like the app) is shown but never ticked for you.

Known gaps:

- Uninstalling an app that needs an administrator, with the helper or through macOS, has not been
  tried on a real app yet.
- Folders under `/Library/Application Support` named by the maker rather than by the app's id stay.
- Background jobs that an app registers from inside itself are not stopped by the helper yet.
- Apps with no last-opened date are never shown as unused.
- Preference files of an app's helpers, whose id differs from the app's, are not offered.
- Group containers are not matched yet.
- The window has the filters All, Unused and Leftovers; the App Store filter of the design is not built yet.

### Uninstall an app that is open

An app that is open is not uninstalled unless you allow Preen to ask it to quit. In the window the
tick of an open app shows "Running" and "will be quit first", and the button reads "Quit and
Uninstall". On the command line add `--quit`.

```
preen clean applications --app "Name"                    # dry run: says what would be quit, stopped and reset
preen clean applications --app "Name" --apply            # refused while the app runs: add --quit
preen clean applications --app "Name" --apply --quit     # asks a yes at the terminal, then quits and uninstalls
preen clean applications --app "Name" --apply --quit --yes   # the same, with the yes said in advance
preen clean applications --app "Name" --apply --quit --keep-settings   # leaves its permissions alone
```

- Preen asks the app to quit the way Quit in the Dock does. An app with unsaved work may ask you to
  save. Nothing of the app is removed while anything of it still runs.
- If the app stays open, the window shows a card with Try Again, Force Quit and Skip. The command
  line asks the same at a terminal. Force Quit is only on your own confirmation: it is typed at the
  terminal, `--yes` never stands for it, and unsaved work in the app is lost. Without a terminal the
  app is skipped. A question left unanswered for two minutes also skips the app. A skipped app is
  not removed.
- Preen never quits Finder, the Dock and the other apps that hold the session together, Apple's
  apps, Preen itself, a password manager or VPN app, or the terminal that runs `preen`. These are
  refused with the reason ("quit it yourself").
- `--yes` goes only with `--apply --quit`; on its own it is a usage error. It does not answer the
  question about a never-auto item, which is still asked one at a time.

What goes with an uninstall:

- Its login items and launch agents are stopped first, through launchd, so they do not start the
  app again. Only jobs that Preen ties to the app are stopped: a program inside the app, a registered parent
  app, or the app's exact id.
- Its permissions are reset with `tccutil`, for the app's own ids and for the permissions it
  holds, and each reset is read back. A permission that only System Settings can remove (for
  example Location Services, or Local Network) is not reset. Preen lists it as "left for you in
  System Settings". Use `--keep-settings` to leave all of them.
- A reset cannot be undone. The permission is forgotten; if you install the app again it asks again.
- If Preen cannot read the privacy databases for the app, it resets everything macOS holds for the
  app's own id, and the confirmation says so ("all permissions macOS holds for ..."). The
  permissions of the app's helpers may remain.

What a dry run prints (from `core/cmd/preen/testdata/clean-quit-dry.txt`): under each item the line
"would first ask Acme Foo to quit; running now: Acme Foo; would stop: com.acme.foo.helper; would
reset: Camera, Screen recording", then a section "Quit" and a section "Permissions and settings"
that ends with "left for you in System Settings: Location Services, Microphone, Local Network".
A refused app prints the item as `quit-refused` with the reason, and "would stay installed".
A real run prints the same sections in the past tense: "was asked to quit and quit", "stopped its
job", "reset: Camera (checked), Screen recording (checked)".


## Overview

```
preen overview                   # look at the whole Mac, step by step; nothing is removed
preen overview --json            # the same as one JSON object
preen overview --skip memory     # leave one step out (repeatable): a module id, memory or startup
```

The Overview runs every ready module, then Memory and Startup, one step after another. Each step
prints one line as it ends. A step that fails or runs too long is reported and the next one goes on.
Exit code 1 means a step failed, timed out or was busy; the summary is still printed in full.

The summary says what can be freed now, what is worth a look, the apps not opened for six months,
the memory held by apps you could quit, the broken startup items, the free space, and the command
for each next step (`preen clean all --apply`, `preen startup remove --apply -- LABEL`,
`preen memory quit NAME`). Without Full Disk Access the groups it cannot read say so.

The window opens on the Overview. It scans every group, Startup included, and ends in one plan with
one button: the storage items you ticked and the broken startup items you can remove, all named in
one confirmation.

## Memory

```
preen memory                  # the figures and the biggest consumers
preen memory --json
preen memory quit "Name"      # ask one app to quit, after a yes at the terminal
preen memory quit "Name" --force
sudo preen memory free        # empty the file cache
```

### What Memory covers

- Figures: installed memory, used, app, wired, compressed, cached files, free, swap and the
  memory pressure, worked out from the kernel's counters. "Used" and "cached files" are Preen's
  own formulas, which the help text states; they are not Apple's definitions.
- Consumers: every process of yours with its memory footprint, grouped under the app it belongs
  to, so a browser's helpers are one row. Processes of other users and of root are counted but not
  listed, and Preen never guesses their size.
- Quit: asks one named app to quit the normal way, the same request the Dock's Quit sends, and
  reports what happened. Preen never quits anything by itself. A row that is not an app, a
  background program, the system apps that hold the session together, Preen and the program that
  runs it get no Quit. A row whose app itself does not run, while only a helper of it does, says
  so.
- Force Quit is a separate action. It is offered only after a Quit left the app running, it
  always asks its own yes at a terminal (`--yes` never answers it), and it warns that unsaved work
  is lost.
- Free up: empties the file cache with `/usr/sbin/purge`, which needs an administrator. Today that
  is `sudo preen memory free`; the window shows the button and says so. With the helper installed the window does the same without `sudo` (tested, not yet run on a real Mac). The result shows free
  memory and cached files before and after. The effect is temporary: macOS fills the cache again
  as you work.

## Permissions

```
preen permissions                      # per app: each permission, its state and how it is removed
preen permissions --by-service         # per permission: which apps hold it
preen permissions --app "Name"         # one app, by name, bundle id or folder
preen permissions --service Camera     # one permission, by its name (Camera, ScreenCapture, ...)
preen permissions --leftovers          # only the leftover permissions and the command line tools
preen permissions --json               # one JSON object
preen permissions reset "Name"         # dry run: each tccutil line, nothing changed
preen permissions reset "Name" --apply # asks a yes at the terminal, then resets
preen permissions reset "Name" --apply --yes            # the yes said in advance
preen permissions reset "Name" --apply --service Camera # only this permission (repeatable)
```

`preen permissions` reads the privacy databases and the lists of macOS and changes nothing. A line
has the permission, its state (allowed, denied, has settings) and how it is removed: "Preen can
reset it", or "only in System Settings (the page)". Apps that are gone are listed under "Apps no
longer installed". Local Network cannot be read by Preen, so every output says where to look in
System Settings.

Without Full Disk Access Preen cannot read the privacy databases. It then shows every permission it
would have read from them as "unknown" with the reason ("Give Preen Full Disk Access to see them"),
never as none. The rows it can read without the databases (such as Location Services) are still
listed. An uninstall falls back to the one reset for the app's own id described above. Grant the access as described under Full Disk Access.

`preen permissions reset NAME` resets the permissions of one app that stays installed. The app asks
again the next time it needs them, and may not work fully until you allow them again. Nothing is
deleted. A reset cannot be undone, and Preen cannot give a permission back. It is a dry run unless
you add `--apply`. `--yes` goes only with `--apply`. Without a terminal, `--apply` needs `--yes`.
It is never done as root. A permission that only System Settings can remove is listed under "Left
for you in System Settings", not reset. A reset is "reset and checked" only when the permission is
gone from the list afterwards.

In the window, Applications has a Permissions filter that lists the apps by permission, and the
opened row of an app shows its permissions with a button "Reset Permissions", which asks for a
confirmation first. For a permission that only System Settings can remove, the row has a button that
opens the right page of System Settings.

On macOS 27 your own privacy choices are no longer in your home folder. Preen finds where macOS keeps
them now and reads them with Full Disk Access; if macOS does not let it, the window says so. The
system's choices are read as before.

Leftover permissions: the Permissions filter also lists the permissions of apps and tools that are no
longer on this Mac, and the command line tools that hold permissions. Preen cannot reset them in this
version: each row has the button to the right page of System Settings, and for a command line tool the
steps (select it in the list and press the minus button). Apple's own entries are never listed as
leftovers.

## Startup

```
preen startup                          # login items, launch agents and launch daemons
preen startup --json
preen startup disable "Name"           # switch one off and stop it now (a dry run without --apply)
preen startup enable "Name"            # switch it on again and load it
preen startup remove "Name"            # stop it and move its plist to the Trash
sudo preen root disable-daemon LABEL   # the same for a launch daemon
sudo preen root enable-daemon LABEL
```

Every change is a dry run until you add `--apply`. `remove` always asks for a typed yes at a
terminal. Preen moves a plist to the Trash and never deletes it. Jobs of Apple's in
/System/Library are macOS and are not listed.

In the window each item shows what it may do, from the privacy permissions of its program or its app
("Its program has Full Disk Access"). With the helper on, the items of `/Library/LaunchDaemons` and
`/Library/LaunchAgents` carry an Administrator mark and say who signed their program. A launch daemon
can be switched off and on there without `sudo`; an item whose program is gone can be removed, and
Restore puts it back (it starts again at the next restart, or for an agent at the next login). An
item that belongs to an installed app goes with its app. Items of Apple, of Preen, of password
managers and VPN apps are listed and locked.

## Menu bar

Preen has an item in the menu bar, in the same app. Its panel shows the memory pressure and what is
used, the free space and what the last Overview found, with Free Up for memory, Full Scan, Open
Preen, Settings and Quit Preen. Free Up is the only action that changes anything, and it works as
on the Memory screen. Full Scan only reads. Nothing in the menu cleans, uninstalls or force quits.

The item is on by default. Settings has "Show Preen in the menu bar". With it on, closing the window
keeps Preen running in the menu bar and the Dock icon goes; Open Preen brings the window back. With
it off, closing the last window quits, as before.

## Full Disk Access

Some folders, the Trash among them, cannot be read without Full Disk Access. Without it
the group shows as `no-access` instead of looking empty, and `preen doctor` says which
folders it could not read.

To grant it: System Settings, Privacy & Security, Full Disk Access, switch on the app
that runs Preen (Preen itself for the window app, the terminal for the command line), then
start that app again. The window app shows this on its first launch and opens the right
page of System Settings.

Reading `~/Downloads` also makes macOS ask for its own consent when Full Disk Access is
missing. Preen only looks there when you start a scan; until you answer, the scan waits, and
the window says so.

## Safety

- A dry run is the default. Nothing is removed without `--apply`.
- Only safe items are preselected. Review items are removed only when you select them,
  and they go to the Trash so you can put them back (unless you choose to delete permanently
  for a kind that allows it).
- The Trash is ticked like the other safe groups. A clean empties it only after the confirmation
  that names its count and size.
- A never-auto item needs a yes for that single item, at a terminal. No flag, `--all`
  included, answers for you.
- An item whose app is running is refused ("quit the app to clean"). Preen never quits
  an app by itself. It asks an app to quit in two places only, each after your yes: the Memory
  screen, where you press Quit on one named app, and an uninstall in the window, whose
  confirmation says that the app will be asked to quit.
- Protected paths (keychains, Mail, Messages, Photos, Calendars, Contacts, `~/.ssh`,
  `~/.gnupg` and similar) can never be removed, whatever the catalogue, an ignore list
  or a request says.
- Symbolic links are never followed, and nothing on another volume is touched.
- Right before removal each item is checked against what the scan saw (device, inode,
  type, creation time). If it changed, it is refused.
- Partial items, where something inside could not be read, are refused.
- A plan expires 15 minutes after its scan and runs once.
- If moving an item to the Trash fails, the item is reported as failed. It is never
  deleted instead.
- Deleting permanently is a choice for one run, never remembered, never done as root, and
  confirmed by a count you type. It covers only the kinds listed under Delete permanently.
- An app is quit only inside an uninstall you confirmed for that named app, politely first. Force Quit
  is a separate typed or clicked yes. Nothing of an app is removed while anything of it runs.
- Permissions are reset only with `tccutil`, only for the app's own ids, never as root, and each reset
  is read back.
- Every action is appended to the operations log at
  `~/Library/Application Support/preen/operations.jsonl`.

## Licence

Preen is source-available: it is free to install and use, and its source can be read.

- The app and its installer: anyone may download the official installer or disk image, install Preen
  and use it free of charge on a Mac they own or control. No one may redistribute, resell, change or
  repackage it. See `LICENSE-APP.md`.
- The source code: the Functional Source License, Version 1.1, ALv2 Future License (SPDX id
  `FSL-1.1-Apache-2.0`). Anyone may use, change and share it for any purpose other than a competing
  commercial product or service. Two years after a version is made available, that version can also be
  used under the Apache License, Version 2.0. See `LICENSE`.
- Parts made by others keep their own licences. See `THIRD-PARTY-NOTICES`.

These terms apply to the versions after 0.3.2. Each earlier version keeps the terms it was released with.
