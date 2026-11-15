# Part 4 design: Applications

Date: 2026-11-14
Status: built. The module is ready; a real uninstall and a real reset have not yet been run on the
reference Mac
Builds on: [foundation](2026-11-11-foundation.md) sections 5 to 9 and 17, and
[part 3](2026-11-14-part3-developer-vms-models.md)
Research: [../research/part4-behaviour.md](../research/part4-behaviour.md)

## 1. Goal

One more module, `applications`, with CleanMyMac's Uninstaller as the model:

- Uninstall an app together with the files it left around the home folder.
- Find leftovers of apps that are no longer installed.
- Reset an app: remove its data and keep the app.
- Show which apps have not been opened for six months.

This is the part with the highest risk of a wrong match. A file offered under the wrong app is
worse than a file not offered, so matching is strict and every item of this module is `review` or
`never-auto`: nothing is preselected and everything goes to the Trash.

Not in this part: anything that needs an administrator password (root-owned apps, files under
`/Library`), which waits for the helper of part 5; app updates; vendor grouping; group containers;
plug-in folders.

## 2. What the reference Mac shows

From a read-only survey (2026-11-14): 113 apps, 35.7 GiB. 37 of the bundles in `/Applications`
belong to the user and 50 to root. 43 are App Store apps, 32 of them iPhone and iPad apps whose
`Info.plist` sits in `Wrapper/<name>.app`. `/Applications/Safari.app` is a link. Cases a matcher
must get right:

- One bundle id is a leading part of others: Chrome and its seven web apps, iTerm2 and iTermAI.
- Two bundles share one bundle id, and one app is installed twice. A helper app sits inside one
  app and is also installed on its own.
- Data under a name that is not the bundle id: a sandbox container named `desktop.WhatsApp`, a
  support folder `obsidian` in lower case, GoLand's data under a shared `JetBrains` folder, Webex
  data under `Cisco Spark`.
- Most entries of `~/Library` that match no installed app are not app leftovers: build caches,
  command line tools, Apple's own ids, test data, and the person's own launch agents.
- An app's sandbox container can hold a virtual machine disk or downloaded models that another
  module lists as `never-auto` (Docker, UTM, Draw Things).

## 3. Items

An app is not one item. Each path is still one item with one identity, one result and one log
line, as in the foundation. Items of one app are tied together by new fields:

| Field | Meaning |
|---|---|
| `app_key` | One value per bundle, made by the engine for the scan session. Two bundles with the same bundle id have different keys. A leftover has none |
| `app_keys` | For a shared part (section 5, rule 4): the keys of every bundle that claims it |
| `app` | The bundle id, as read from the bundle. For a leftover: the id its name carries |
| `app_name` | Display name of the app. For a leftover: the id |
| `part` | `bundle`, `support`, `caches`, `container`, `scripts`, `saved-state`, `logs`, `web-data`, `preferences`, `launch-agent` |
| `match` | How the path was tied to the app: `bundle`, `id`, `container`, `name` |
| `holds` | Why a part is not ticked with its app: `documents`, or the title of another module's item inside it |

Groups: `installed-apps` (bundles and their parts) and `leftovers` (parts whose app is gone).

Risk is set by the scanner, per item:

- `never-auto`: the bundle and parts of a protected kind of app (section 6), a leftover whose id is
  on that list, and any part that holds another module's `never-auto` item. A part holds one when
  a catalogue entry of risk `never-auto`, in any module, can match a path inside it. The catalogue
  answers that from its patterns, without looking at the disk. Also any part or leftover of one
  gibibyte or more (`holds: large`): something that big is a disk image, a library or a set of
  installs more often than settings.
- `review`: everything else.

What ticking an app ticks ("the default items" of an app): its bundle, and its `id` and
`container` parts that are `review` and have no `holds`. Never a `name` part, never a `never-auto`
part, never a container whose `Data/Documents` is not empty (`holds: documents`). Those are shown
under the app and ticked one by one.

A part that could not be read in full is not a default item either: the plan would refuse it.

Reset is the same selection without the bundle. It is a selection, not a new action. An
uninstall never turns into a reset by itself: when the bundle of an app picked for uninstall is
blocked or refused, nothing of that app is removed and the person is pointed to reset.

Whole-module selectors do not exist here. `--all` and `--group installed-apps` select nothing in
this module and stop the command with the usage exit code and a pointer to `--app`. The window has
no tick for the whole `installed-apps` group. `--group leftovers` selects the `review` leftovers.

Order and outcome of a run:

- The plan puts every part of every app before any bundle.
- A bundle is moved only when every accepted part that carries its `app_key` ended as `trashed`,
  or as `skipped` because it was `gone` or `ignored`. Any other result of a part skips the bundle
  with reason `app-incomplete`, so a failed run leaves an app that still starts.
- A part the plan refused (partial, shared, needs confirmation, ignored, protected) does not stop
  the bundle, but the plan result and the confirmation name each part that will stay behind. An
  uninstall that leaves data is never silent.
- A requested part that the plan refused because something runs (`owner-running`, or
  `owner-unknown` when the process list could not be read) does stop the bundle, at plan time and
  with the same reason: something of that app runs, so the app is not moved.
- An interrupted run leaves parts in the Trash and the bundle in place. The report says so per
  app: "not uninstalled; its files are in the Trash".

Owners. Every item of an app carries the app's owners: its bundle id, and those nested ids that
have the shape of an id, are not generic and are carried by no other bundle. A framework's id that
many apps ship must not block one app because another runs. On top of that, an item of this module is refused while any process of the user runs from an executable
inside the item's own path (an updater inside a support folder, a helper inside the bundle). The
refusal names what runs. Preen never quits anything.

Unused is a view: apps whose bundle was last opened more than six months ago, by Spotlight's date
for the bundle. An app with no recorded date is "unknown" and is never counted as unused. The
newest file time inside the bundle is not used for this.

## 4. The app index

Before matching, the scan builds an index of installed apps. Read only.

- Roots: `/Applications`, `/Applications/Utilities`, `~/Applications`. A bundle is offered only
  one level deep, or one more level inside a folder that is not a bundle. The roots are read four
  levels deep for ids, hidden names included: a bundle found deeper than it may be offered joins
  the index and is never offered. Anything deeper still makes the index incomplete.
  `/System/Applications` is read for ids only; its apps are never offered.
- Per app: bundle id (from `Contents/Info.plist`, or `Wrapper/<name>.app/Info.plist` for iPhone
  and iPad apps), file name, bundle name, display name, nested ids, whether it has an App Store
  receipt, whether it holds a system extension or a launch daemon
  (`Contents/Library/SystemExtensions`, `Contents/Library/LaunchDaemons`,
  `Contents/Library/LaunchServices`), owner uid, whether its folder can be written by the user,
  identity, last opened date. An app also carries, like nested ids, the ids of its privileged
  helpers and launchd jobs: the keys of `SMPrivilegedExecutables` in its `Info.plist`, the `Label`
  and file name of each property list directly in `Contents/Library/LaunchDaemons` and
  `LaunchAgents`, and the name of each entry directly in `Contents/Library/LaunchServices`.
- `Info.plist` is opened through the bundle's directory handle, with no link in the way, read up
  to a fixed size and parsed in memory. The same reader is used at scan time and right before a
  bundle is moved.
- Nested ids come from a bounded walk of the whole bundle, by handles and without following
  links, over every folder whose name ends in `.app`, `.appex`, `.xpc`, `.framework`, `.bundle`,
  `.plugin`, `.qlgenerator`, `.mdimporter`, `.systemextension`, `.prefPane`, `.saver`, `.kext`,
  `.dext` or `.component`, in both layouts.
- A link in a root is never offered. A link named like a bundle is read for its id when its
  target is a bundle too; the id joins the index. Any other link to a folder makes the index
  incomplete, because apps may sit behind it.
- More ids, never offered: the bundle ids of every running process of the user.
- Launch Services is asked as well: an id it can resolve to an app anywhere on the Mac counts as
  installed for the leftover search, wherever that app lives.

Complete. The index is complete only when all of these hold:

1. `/Applications` and `/System/Applications` were opened and listed to the end. The other roots
   are absent or were listed to the end.
2. Every entry of a root was classified: a bundle whose plist was read, a bundle with no plist, a
   folder that was listed to the end, or a link whose target was read.
3. Every nested walk finished, with no cap reached and no unreadable folder.
4. The list of running processes had no unreadable process.
5. Launch Services gave a definite answer for every id it was asked: found, or not found.

If it is not complete, the scan says why in a note and the `leftovers` group lists nothing. A
partial index must never turn an installed app's data into a leftover.

A bundle with no readable id is listed with its size and refused with reason `no-id` ("move it to
the Trash in Finder"). It gets no parts. The note of the leftovers group says how many such apps
there are, since their data cannot be told from a leftover by id.

## 5. Matching

Locations searched, all inside the home, one level deep:

| Location | Part | Forms accepted | Leftover search |
|---|---|---|---|
| `~/Library/Application Support` | support | `<id>`, `<name>` | yes |
| `~/Library/Caches` | caches | `<id>` | no, Cleanup offers every entry |
| `~/Library/Containers` | container | `<id>`, container metadata | yes |
| `~/Library/Application Scripts` | scripts | `<id>` | yes |
| `~/Library/Saved Application State` | saved-state | `<id>.savedState` | yes |
| `~/Library/Logs` | logs | `<id>`, `<name>` | no, Cleanup offers every entry |
| `~/Library/HTTPStorages` | web-data | `<id>`, `<id>.binarycookies` | yes |
| `~/Library/WebKit` | web-data | `<id>` | yes |
| `~/Library/LaunchAgents` | launch-agent | `<id>.plist` | no, see below |
| `~/Library/Preferences` | preferences | `<id>.plist` | not built until the owner agrees (section 9) |

The table is catalogue data. The rules are code:

1. `id` match. The entry's name, without the form's suffix, equals the app's bundle id or one of
   its nested ids. Compared as the file system compares names. The id has at least two parts.
   Nothing else is an id match: no prefix, no "contains", no last components, no vendor part.
2. `container` match. A folder of `~/Library/Containers` whose own metadata file names the app's
   bundle id or a nested id. The metadata file is opened through the container's handle with no
   link, read up to a fixed size and parsed in memory for that one key. A container whose metadata
   cannot be read has no container match and is never a leftover; the location gets a note. A
   container whose name carries one app's id while its metadata names another id belongs to
   nobody: it is not a part and not a leftover.
3. `name` match. Only in the locations that list `<name>`. The entry's name equals the app's file
   name, bundle name or display name, with case and Unicode form folded the same way on both
   sides; the name has at least five characters; no other app, Apple's included, has that name;
   and the entry is not claimed by an id match of any app.
4. Shared. An id that two or more bundles carry, as their own or as a nested id. Its parts are
   shown under each of those apps, carry the owners of all of them, and are refused by the plan
   with reason `shared` unless the bundle of every app that carries the id is accepted in the
   same plan.
5. Generic ids. Ids that many apps ship unchanged (the defaults of app frameworks, example ids)
   are listed in the catalogue. A match on one is a `name` match in strength and is never a
   leftover.
6. An entry claimed by one installed app is never a part of another, except by rule 4, and never
   a leftover.

Leftovers. An entry is a leftover when all of these hold:

- It is in a location with "yes" above.
- Its name, without the form's suffix, has the shape of a bundle id with at least three parts.
- No bundle, nested bundle, running process or Launch Services answer has that id.
- No installed id is a leading part of it at a dot (a Chrome web app id belongs to Chrome), and
  it is not a leading part of an installed id either.
- Its first part is not `group` and does not look like a team id (ten upper-case letters and
  digits). Such names belong to app groups, which an id alone cannot tie to an app.
- It does not start with `com.apple.`, and is not on the catalogue's lists of generic ids and of
  ids that belong to command line tools and system services.
- The id shows that it was an app: an entry with exactly that id exists among the containers,
  the application scripts or the saved window states. The system makes those only for apps and
  their extensions. A command line tool or a library leaves a folder in Application Support or a
  web data store under an id of its own; without that evidence its data is never a leftover.
- No installed app without a bundle id has a word of its name in the id. Such an app (a game
  wrapper, say) cannot be looked up by id, so its data is held back by name.
- Nothing inside it changed in the last 30 days, and that could be measured in full.
- The index is complete (section 4).

Launch agents are never leftovers. A person's own agents look exactly like one: an id for a name,
no app, a file that never changes. A launch agent is offered only as a part of an installed app,
by exact id.

A leftover is decided again when the plan is made and right before the item is moved: Launch
Services is asked once more for its id, so an app installed after the scan keeps its data.

One path in two modules. An app's cache and log folders are also Cleanup items. When one scan
session covers both modules, such a path stays Cleanup's item and the app's row says it is
offered in Cleanup. In a session of this module alone it is a part of the app. Across sessions the
executor's identity check makes the second removal end as `gone`.

## 6. The bundle: one path outside the home

Until now every `delete` and `trash` item was inside the home. An app bundle in `/Applications` is
the one exception this part adds. It is narrow:

- Only the action `trash`, or in a run chosen as "delete permanently" the action
  `delete-permanently`, and only for a bundle the person owns and can remove alone: the bundle
  verdict is the plain Trash move (not the Finder) and a read-only walk shows that every entry can
  be removed (permanent-delete design sections 4 and 6.2). A bundle that needs the Finder or an
  administrator is never deleted. No bundle is ever removed or moved by root.
- Only a path of the form `<root>/<name>.app` or `<root>/<folder>/<name>.app`, where `<root>` is
  `/Applications` or `~/Applications` and `<folder>` is not a bundle. No link in any component.
- Only an item that the app index produced in this scan session, with `part: bundle`. No other
  kind of item may ever be under `/Applications`.
- Never: a bundle whose id starts with `com.apple.`, anything under `/System`, the bundle that
  holds the running engine, and Preen's own bundle id.
- The bundle rules follow `part: bundle`, not the root: a bundle in `~/Applications` gets the same
  checks as one in `/Applications`.
- The scanner, plan and executor open `/Applications` as a second root with the same handle,
  no-link and identity rules as the home. The protected-path check gets its own function for this
  root; the existing check, which refuses everything outside the home, is not loosened. The app
  roots themselves and the location folders of section 5 join the root-protected list, so none of
  them can ever be an item.
- Right before the move, through the same handles: the bundle id is read again and must equal the
  scanned one, and owner, system extension, launch daemon and device are checked again.

Bundles that are listed and refused, each with its reason:

| Case | Reason | What the person is told |
|---|---|---|
| Owned by root or another user, or its folder cannot be written by the user | `needs-admin` | Move it to the Trash in Finder; part 5 brings the helper |
| Holds a launch daemon or a privileged helper | `needs-admin` | The same |
| Holds a system extension | `system-extension` | Remove it in Finder so macOS removes the extension |
| No readable bundle id | `no-id` | Move it to the Trash in Finder |
| The app, a nested bundle, or anything inside it runs | `owner-running` | Quit what runs; the message names it |
| On another volume than its root | `other-device` | as before |
| Apple's (`com.apple.`) in an app root, Preen itself, the bundle that holds the running engine | `protected` | It is listed so that nothing found is hidden, and is never moved |

Their parts in the home can still be removed (that is a reset).

Protected kinds. Password managers, VPN clients and security tools are listed in a catalogue file
by bundle id. Their bundle and parts, and leftovers with such an id, are `never-auto`.

Files under `/Library` that belong to an app (launch daemons, privileged helpers, shared support
folders) are not items. When one is found by exact id, the app gets a note naming it, so the
person knows something stays behind.

## 7. Protocol, command line, window

- `hello` lists the module. `item` gains the fields of section 3. All additive.
- Command line: `preen scan applications` prints apps with their parts indented, then leftovers.
  `preen clean applications --app <name or id>` selects an app's default items, `--reset <name or
  id>` the same without the bundle, `--group leftovers` the leftovers. A name or id that fits more
  than one bundle selects nothing and lists them with their paths; a path names one bundle.
  `--app` and `--reset` are new kinds of selector next to those of foundation section 8.
- Window: the module's review screen lists apps, not paths. One row per app with name, last
  opened, total size and a disclosure for its parts; sort by size, name or last opened; filters
  All, Unused, App Store, Leftovers. The confirmation names each app once with the count and size
  of what goes to the Trash and what stays behind. The window shows each app's icon
  (owner's decision, 2026-11-15, as CleanMyMac does): one read-only call, `NSWorkspace.shared.icon(forFile:)`,
  in one file, which the source check allows there and nowhere else. This replaces the earlier
  "no app icons" rule here and in the Startup, Overview, Files and menu bar designs. Picture tests
  show a lettered tile and read no real bundle.

## 8. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen |
|---|---|---|
| How apps are listed | Groups All, Unused, Suspicious, Stores, Vendors, Plugins; sort by size, name, last opened | Filters All, Unused, App Store, Leftovers; same sorts. No Suspicious group, no vendors or plugins yet |
| What is selected when an app is ticked | Not documented | Bundle, id matches and container matches. Name matches, parts that hold documents or another module's items are ticked one by one |
| Uninstall or reset | Both in the older version; reset not documented in version 5 | Both. Reset is the same selection without the bundle |
| Leftovers of deleted apps | A list of their own; matching and defaults not documented | Group `leftovers`, by id shape only, never preselected, none while the index is incomplete, never a launch agent |
| System and Apple apps | Cannot be uninstalled; hidden by default; can be reset | Never offered for uninstall. Their parts are not offered either: they hold system data |
| App is running | Not documented for uninstall | Every item of the app refused until it is quit |
| Trash or delete | Not documented | The Trash by default. In a run chosen as "delete permanently": exact-matched parts, leftovers and a bundle the person can remove alone are deleted; the rest goes to the Trash (section 9) |
| Administrator password | Asked once for a helper | Never asked in this part. Such apps are listed with `needs-admin` |
| Unused | Six months | Six months; an unknown date is not unused |
| Password managers, VPNs | Not documented | `never-auto`, each confirmed alone |
| Matching | A private database of rules | Exact id, container metadata, and exact unique name as a weaker claim |
| Select everything | Select All exists | Not for installed apps. One app at a time by name, id or tick |

Sources are in the research file. These rows move into foundation section 17 when the part is
built.

Known gaps in reach, each closable later without weakening a check: preference files (section 9),
group containers, vendor folders under another name (an alias table), plug-in folders, apps
outside the roots such as Steam games (their data is protected from the leftover search by Launch
Services and the 30-day rule; step 9 measures whether that is enough on the reference Mac).

## 9. Safety summary

Foundation section 7 stays as it is, with these changes made on purpose:

- A bundle may be moved to the Trash from `/Applications` under the conditions of section 6.
- In a run chosen as "delete permanently" (design [2026-11-15-permanent-delete.md](2026-11-15-permanent-delete.md)),
  a bundle, and the parts and leftovers named below, may be deleted instead of moved, with every
  check of this part unchanged and the added checks of that design. Deleted: parts tied to one
  app by its id or container (support, container, preferences, caches, logs, saved state, web data,
  scripts), leftovers, and a bundle that passes the removability walk. Still the Trash: parts matched
  by name, shared parts, any part with `holds`, launch agents, protected kinds of app, bundles that
  need the Finder, and system files.
- One path may be offered by Cleanup and by this module, as section 5 says. Part 3's sentence
  that a plan never sees one path under two modules still holds inside one session.
- The scan reads the content of two kinds of file besides directory listings: an app's
  `Info.plist` and a container's metadata file, both by handle, size-capped, one key each.
- Agreed by the owner on 2026-11-14: `~/Library/Preferences` stays subtree protected for every
  other purpose, and exactly one kind of item inside it is allowed. It is a regular file directly
  in that folder, named `<id>.plist`, offered by this module as the `preferences` part of an id
  match or as a leftover, and moved to the Trash. Nothing else in the folder, no folder, no link,
  nothing under `ByHost`, and never by a pattern of the catalogue. The id is the app's own
  bundle id: a file named after a nested id (a helper's) is not offered, which is a known gap in
  reach. The general path check is not
  changed: a second, separate check answers for this one shape, as for bundles.

Added rules:

- Nothing in this module is `safe` or preselected, and nothing is deleted except in a run the person chose as "delete permanently".
- A wrong match is prevented by exact comparison only; a weaker match is never selected for the
  person, and no selector takes all apps at once.
- A part that holds another module's `never-auto` item is `never-auto` itself.
- An incomplete app index empties the leftovers group. A leftover is checked again before it goes.
- All parts first, bundles last, and no bundle after a failed part. In a run chosen as "delete
  permanently" the order is the other way round for an app whose bundle is deleted: the bundle goes
  first, and if it does not go, none of the app's parts is touched in that run and the report says
  the app was not uninstalled. The reason: macOS can refuse to change another developer's signed
  bundle in a way no file mode shows, so only the attempt proves it can go.
- No request names a path. Parts are found by the engine at scan time and fixed in the session.

## 10. Tests

- The system app roots are a seam of their own: test builds point them at a folder beside the
  fake home, never inside it, so a bundle path there is refused by the home check and passes only
  the new one. The test Trash accepts exactly the fake home and that folder. Release builds have
  no such setting, and the release guard test covers it.
- Owner uid and folder write access are seams, so `needs-admin` can be tested without root.
- Matcher: a table test with the survey's cases (prefix ids, shared id, shared nested id, double
  install, lower case name, short name, vendor folder, container named otherwise, Apple ids,
  wrapper apps, generic ids, the person's own launch agents, a container holding a VM disk).
- Launch Services, Spotlight and the process list are seams; no test asks the real ones.
- The module stays not ready until the end. Tests reach it through a test-only engine option that
  accepts a not-ready module.
- A dry run of the module on the reference Mac, compared with the survey, before the module is
  marked ready.
