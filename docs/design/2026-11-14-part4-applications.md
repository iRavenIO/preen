# Part 4 design: Applications

Date: 2026-11-14
Status: design, nothing built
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
`/Library`), which waits for the helper of part 5; app updates; vendor grouping.

## 2. What the reference Mac shows

From a read-only survey (2026-11-14): 113 apps, 35.7 GiB. 37 of the bundles in `/Applications`
belong to the user and 50 to root. 43 are App Store apps, 32 of them iPhone and iPad apps whose
`Info.plist` sits in `Wrapper/<name>.app`. Cases a matcher must get right:

- One bundle id is a prefix of others: Chrome and its seven web apps, iTerm2 and iTermAI.
- Two apps share one bundle id. One app is installed twice.
- Data under a name that is not the bundle id: a sandbox container named `desktop.WhatsApp`, a
  support folder `obsidian` in lower case, GoLand's data under a shared `JetBrains` folder, Webex
  data under `Cisco Spark`.
- Most entries of `~/Library` that match no installed app are not app leftovers: build caches,
  command line tools, Apple's own ids, test data.

## 3. Items

An app is not one item. Each path is still one item with one identity, one result and one log
line, as in the foundation. Items of one app are tied together by new fields:

| Field | Meaning |
|---|---|
| `app` | The app's bundle id, as read from its bundle. For a leftover: the id the name carries |
| `app_name` | Display name of the app. For a leftover: the id |
| `part` | `bundle`, `support`, `caches`, `container`, `scripts`, `saved-state`, `logs`, `web-data`, `preferences`, `launch-agent` |
| `match` | How the path was tied to the app: `bundle`, `id`, `container`, `name` |

Groups: `installed-apps` (bundles and their parts) and `leftovers` (parts whose app is gone).

Rules that follow from one path per item:

- Ticking an app in the window ticks its `bundle`, `id` and `container` items. `name` items are
  shown under the app and are ticked one by one (section 5).
- The plan orders an app's items so that the bundle comes last. If the bundle's turn comes and any
  earlier item of the same app failed, the bundle is skipped with reason `app-incomplete`, so a
  failed run leaves an app that still starts and not a half-removed one. Skipped parts (gone,
  ignored) do not count as failed.
- Every item of an app carries the app's owners: its bundle id and the ids of the bundles nested
  in it. While any of them runs, every item of that app is refused with "quit <app>", by the plan
  and again by the executor. Preen never quits an app.
- Reset is a selection, not a new action: every part of the app except `bundle`.
- Unused is a view: apps whose bundle was last opened more than six months ago. An app with no
  recorded date is "unknown" and is never counted as unused.

## 4. The app index

Before matching, the scan builds an index of installed apps. Read only.

- Roots: `/Applications`, `/Applications/Utilities`, `~/Applications`, each one level deep, plus
  one more level inside folders that are not bundles. `/System/Applications` is read for ids only;
  its apps are never offered.
- Per app: bundle id (from `Contents/Info.plist`, or `Wrapper/<name>.app/Info.plist` for iPhone
  and iPad apps), name, display name, the ids of nested bundles (`Contents/Library/LoginItems`,
  `Contents/Helpers`, `Contents/XPCServices`, `Contents/PlugIns`, `Contents/Frameworks/*.app`),
  whether it has an App Store receipt, whether it holds a system extension
  (`Contents/Library/SystemExtensions`), owner uid, identity, size, last opened date from
  Spotlight.
- A bundle with no readable id is listed with its size and can be moved to the Trash alone. It gets
  no parts.
- Launch Services is asked as well: an id it can resolve to an app anywhere on the Mac counts as
  installed for the leftover search, wherever that app lives.
- If a root cannot be read, or Launch Services cannot be asked, the index is incomplete. Then the
  scan says so in a note and the `leftovers` group lists nothing. A partial index must never turn
  an installed app's data into a leftover.

## 5. Matching

Locations searched, all inside the home, one level deep:

| Location | Part | Forms accepted |
|---|---|---|
| `~/Library/Application Support` | support | `<id>`, `<name>` |
| `~/Library/Caches` | caches | `<id>` |
| `~/Library/Containers` | container | `<id>`, container metadata |
| `~/Library/Application Scripts` | scripts | `<id>` |
| `~/Library/Saved Application State` | saved-state | `<id>.savedState` |
| `~/Library/Logs` | logs | `<id>`, `<name>` |
| `~/Library/HTTPStorages` | web-data | `<id>`, `<id>.binarycookies` |
| `~/Library/WebKit` | web-data | `<id>` |
| `~/Library/LaunchAgents` | launch-agent | `<id>.plist`, `<id>.<more>.plist` |
| `~/Library/Preferences` | preferences | `<id>.plist`. Not built until the owner agrees (section 9) |

The table is catalogue data. The rules are code:

1. `id` match. The entry's name, without the form's suffix, equals the app's bundle id or one of
   its nested ids. Compared as the file system compares names. Nothing else is an id match: no
   prefix, no "contains", no last components, no vendor part.
2. `container` match. A folder of `~/Library/Containers` whose own metadata file names the app's
   bundle id. This is the one place the scan reads a file's content, and it reads only that key.
3. `name` match. Only in the locations that list `<name>`. The entry's name equals the app's name
   or display name, ignoring case; the name has at least five characters; no other installed app
   has that name; and the entry is not claimed by an id match of any app. A name match is a
   weaker claim, so it is never ticked with the app.
4. An id shared by two installed apps: the parts are shown under both, and are refused by the plan
   with `shared` unless both bundles are in the same plan.
5. An entry claimed by one installed app is never a part of another and never a leftover.

Leftovers. An entry is a leftover when all of these hold:

- It is in a location above other than Caches and Logs. Those two stay with Cleanup, which already
  offers every entry there.
- Its name, without the form's suffix, has the shape of a bundle id with at least three parts.
- No installed app, nested bundle or Launch Services answer has that id.
- No installed id is a leading part of it at a dot (a Chrome web app id belongs to Chrome).
- It does not start with `com.apple.`, and is not in the built-in list of ids that belong to
  command line tools and system services.
- Nothing inside it changed in the last 30 days. Something still writes to a newer one.
- The index is complete (section 4).

Leftovers are found by id shape only. A folder with a plain name and no app is never called a
leftover.

The same path can appear in a Cleanup scan and in an Applications scan (an app's cache folder).
Each scan is its own session and the executor checks identity, so the second removal ends as
`gone`. This is accepted.

## 6. The bundle: one path outside the home

Until now every `delete` and `trash` item was inside the home. An app bundle in `/Applications` is
the one exception this part adds. It is narrow:

- Only the action `trash`. A bundle is never deleted.
- Only a path of the form `<root>/<name>.app` or `<root>/<folder>/<name>.app`, where `<root>` is
  `/Applications` (or `~/Applications`, which is inside the home anyway) and `<folder>` is not a
  bundle. No link in any component.
- Only an item that the app index produced in this scan session.
- Never: a bundle whose id starts with `com.apple.`, anything under `/System`, the bundle that
  holds the running engine, and Preen's own bundle id.
- The scanner, plan and executor open `/Applications` as a second root with the same handle,
  no-link and identity rules as the home. The protected-path check gets its own function for this
  root; the existing check, which refuses everything outside the home, is not loosened.
- Right before the move the bundle id is read again and must equal the one the scan saw.

Bundles that are listed and refused, each with its reason:

| Case | Reason | What the person is told |
|---|---|---|
| Owned by root or another user | `needs-admin` | Move it to the Trash in Finder; part 5 brings the helper |
| Holds a system extension | `system-extension` | Remove it in Finder so macOS removes the extension |
| App or one of its nested bundles runs | `owner-running` | Quit the app |
| On another volume than its root | `other-device` | as before |

Their parts in the home can still be removed (that is a reset).

Protected kinds. Password managers, VPN clients, security tools and input methods are listed in a
catalogue file by bundle id. Their bundle and parts are `never-auto`: each needs its own yes.
Every other item of the module is `review`.

Files under `/Library` that belong to an app (launch daemons, privileged helpers, shared support
folders) are not items. When one is found by exact id, the app gets a note naming it, so the
person knows something stays behind.

## 7. Protocol, command line, window

- `hello` lists the module. `item` gains `app`, `app_name`, `part`, `match`. All additive.
- Command line: `preen scan applications` prints apps with their parts indented, then leftovers.
  `preen clean applications --app <name or id>` selects an app's ticked-by-default items,
  `--reset <name or id>` the same without the bundle, `--group leftovers` the leftovers. A name
  that fits more than one app selects nothing and says so.
- Window: the module's review screen lists apps, not paths. One row per app with name, last
  opened, total size and a disclosure for its parts; sort by size, name or last opened; filters
  All, Unused, App Store, Leftovers. The confirmation names each app once with the count and size
  of what goes to the Trash. The window shows no app icons: the app may not load other bundles'
  resources by the source check, and that rule stays.

## 8. Decisions taken from CleanMyMac's behaviour

| Question | CleanMyMac | Preen |
|---|---|---|
| How apps are listed | Groups All, Unused, Suspicious, Stores, Vendors, Plugins; sort by size, name, last opened | Filters All, Unused, App Store, Leftovers; same sorts. No Suspicious group, no vendors or plugins yet |
| What is selected when an app is ticked | Not documented | Bundle, id matches and container matches. Name matches are ticked one by one |
| Uninstall or reset | Both in the older version; reset not documented in version 5 | Both. Reset is every part without the bundle |
| Leftovers of deleted apps | A list of their own; matching and defaults not documented | Group `leftovers`, by id shape only, never preselected, none while the index is incomplete |
| System and Apple apps | Cannot be uninstalled; hidden by default; can be reset | Never offered for uninstall. Their parts are not offered either: they hold system data |
| App is running | Not documented for uninstall | Every item of the app refused until it is quit |
| Trash or delete | Not documented | Always the Trash |
| Administrator password | Asked once for a helper | Never asked in this part. Root-owned apps are listed with `needs-admin` |
| Unused | Six months | Six months; an unknown date is not unused |
| Password managers, VPNs, input methods | Not documented | `never-auto`, each confirmed alone |
| Matching | A private database of rules | Exact id, container metadata, and exact unique name as a weaker claim |

Sources are in the research file. These rows move into foundation section 17 when the part is
built.

## 9. Safety summary

Foundation section 7 stays as it is, with two changes that this document makes on purpose:

- A bundle in `/Applications` may be moved to the Trash under the conditions of section 6.
- Open, waiting for the owner: `~/Library/Preferences` is subtree protected, so an app's
  preference file cannot be removed today. Allowing exactly `~/Library/Preferences/<id>.plist`
  for an id match would narrow a protected path. It is not built without the owner's yes.

Added rules:

- Nothing in this module is `safe`, preselected or deleted.
- A wrong match is prevented by exact comparison only; a weaker match is never selected for the
  person.
- An incomplete app index empties the leftovers group.
- The bundle goes last, and not at all after a failed part.
- No request names a path. Parts are found by the engine at scan time and fixed in the session.

## 10. Tests

- The app roots are a seam like the home: test builds point `/Applications` at a folder under the
  fake root, and the test Trash accepts that root. Release builds have no such setting.
- Matcher: a table test with the survey's cases (prefix ids, shared id, double install, lower case
  name, short name, vendor folder, container named otherwise, Apple ids, wrapper apps).
- Launch Services and Spotlight are seams; no test asks the real ones.
- A dry run of the module on the reference Mac, compared with the survey, before the module is
  marked ready.
