# Phase 6: Cleanup parity

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 6, with Kousha's answers 10 (privacy
items are removed only when the person picks them) and 11 (app updater: yes). Every rule of
`.claude/rules/project.md` holds: scan, list with sizes, select, clean, report; the Trash by default;
running owners refused; never hide a finding.

Each section below is one step with its own commit.

## 6a. Cleanup: new groups

| Group | Where | Rule |
|---|---|---|
| `mail-attachments` | `~/Library/Mail/V*/<account>/**/Attachments/**` | Only accounts that keep a copy on a server (IMAP or Exchange, read from `~/Library/Mail/V*/MailData/Accounts.plist` where readable; unknown type: listed, not selectable, "Preen cannot tell if the server keeps a copy"). Mail must be quit (running owner rule). `review`, Trash only (the Mail rule of the project). |
| `language-files` | `.lproj` folders inside apps in `/Applications` and `~/Applications` that are not in the person's languages (`AppleLanguages` plus `Base`, every `en` form and the app's development region). An app that would be left with no language the person reads offers none. The running app is the owner. | A signed app is never changed: removing a file breaks its signature. Its language files are listed with their size and the line "Kept: removing them would break the app's signature". Only unsigned apps are selectable. Apps of the system and of the App Store are never touched. |
| `broken-preferences` | `~/Library/Preferences/*.plist` (not `ByHost`, not `com.apple.*`) that fail to parse as a property list, both in Preen's reader and in macOS's own (CoreFoundation); a file too large to read is unknown, not broken | Owner by the bundle id in the name; a running owner is refused. `review`, Trash. |
| `photos-caches` | In each Photos library the person has: the items of `resources/caches` (made again by Photos) | Photos is the running owner (shown, refused while it runs). The Photos background processes (`photoanalysisd`, `photolibraryd`, `cloudphotod`, `mediaanalysisd`) run even when Photos is closed, so they are not owners. Instead an item that any process holds open is refused, and so is every item when Preen cannot read the open files of a Photos background process, with "This may be in use now. Try again later." Derivatives are not offered: with iCloud Photos they may need the originals downloaded again to be rebuilt. Never anything under `originals`, `database` or `private`. `review`, Trash. |

Parsing a property list uses the Go reader from phase 2 (`core/protect/rules` has an XML reader; a binary
plist reader is added in `core/plistx` for this step, with fuzz tests). Every new catalogue entry has a
test with a fake home, as the other entries.

## 6a-2. The rest of the Files module (Part 7)

Duplicates, the Downloads review and the folder sizes that Space Lens draws are designed in
`docs/design/2026-11-15-part7-files.md` and planned in `docs/plans/2026-11-15-part7-files.md`, steps 9 to 14
and 16. They were not built yet, so they come first in this phase, in that plan's order (9a, 9b, 10, 11, 12a,
12b, 13, 14, 16) and with its rules. Step 15 (removing from the folder sizes) stays out: Space Lens adds no
engine rule (6c). Each step is one commit.

## 6b. Similar photos

In the Files module, a new scan "Similar photos" next to Duplicates, run only when asked. The engine lists
the pictures of the chosen folder as items of a new group `similar-photos` (scan option `images`; the walk,
the places never entered and the reading rules of the Files design; kind `image` from the name's ending;
Photos libraries are not entered). The window computes an image feature print for each listed picture
(Vision, `VNGenerateImageFeaturePrintRequest`, on the Mac), groups pictures whose distance is below a fixed
threshold, and suggests keeping the largest in each group (on a tie, the newest). Nothing is preselected,
and the window does not let every picture of a group be ticked. Removal goes through the engine's Files
plan by item id from that scan, so the engine never takes a path from the window. The prints are kept in
memory only.

## 6c. Space Lens

The map of the Files design (part 7, section 8.3): a drawn tree of the folder sizes the engine already
returns, with our own look (squares sized by bytes, one level at a time, click to go in). It adds no
engine rule.

## 6d. Privacy module

A new module, `privacy`. Every item is `never-auto`: nothing is preselected, the Overview does not select
it, and it is cleaned only when the person ticks it (answer 10).

| Group | What | How |
|---|---|---|
| `browser-history` | Safari, Chrome (and its forks), Firefox, Edge, Brave, Arc: history | The browser must be quit. Safari: `~/Library/Safari/History.db*`; Chromium: `History`, `History-journal` per profile; Firefox: `places.sqlite` is not removed (it holds bookmarks): the row says "Clear it in Firefox". Trash. |
| `browser-cookies` | Cookies of the same browsers | Browser quit; Safari `~/Library/Containers/com.apple.Safari/Data/Library/Cookies/*`; Chromium `Cookies`, `Cookies-journal`; Firefox `cookies.sqlite`. Trash. |
| `recent-items` | The recent documents, apps and servers lists | `~/Library/Application Support/com.apple.sharedfilelist/*.sfl*` for recent items; per-app lists `com.apple.LSSharedFileList.ApplicationRecentDocuments/*.sfl*`. Trash. |
| `wifi-networks` | Remembered Wi-Fi networks | Listed from `networksetup -listpreferredwirelessnetworks <device>`; removal through the root helper with a fixed op (`wifi_forget`, one network name checked against the list just read), Touch ID first (phase 1). The network the Mac is on now is shown and refused. |
| `app-permissions` | Already built (permissions screen) | Moves under this module in the sidebar. |

Full Disk Access is needed for Safari's files; without it the row says so, as other rows do.

## 6e. Maintenance

A new screen, Maintenance. Each task: what it does, when it helps, how long it takes, the last time it ran.
Nothing runs on its own. Each root task goes through the helper with its fixed op and Touch ID first.

| Task | Runs | Where |
|---|---|---|
| Flush DNS cache | `/usr/bin/dscacheutil -flushcache`, then HUP to `mDNSResponder` | helper |
| Reindex Spotlight | `/usr/bin/mdutil -E /` | helper |
| Rebuild Launch Services | `lsregister -kill -r -domain local -domain system -domain user` (the path inside CoreServices) | engine, as the person |
| Time Machine local snapshots | List with `tmutil listlocalsnapshots /`; delete one the person picks with `tmutil deletelocalsnapshots <date>` (the date checked against the list) | helper |
| Free up memory | Already built (Memory screen) | helper |

Every tool is called by absolute path, vetted as a sealed system binary, with fixed arguments, an empty
environment and a time limit, as `owner.Run` does.

## 6f. Extensions manager

A new screen, Extensions, grouped by kind. Listing only reads.

| Kind | Where | Remove |
|---|---|---|
| Safari extensions | `pluginkit -m -A -v -p com.apple.Safari.web-extension` and `…content-blocker` | Part of an app: the row offers "Turn off" (`pluginkit -e ignore -i <id>`, as the person, undone with `-e use`) or uninstalling the app. |
| Chrome, Edge, Brave extensions | `Extensions/<id>/<version>/manifest.json` per profile | Browser quit; the extension folder to the Trash, and the row says the browser may install it again if sync is on. |
| Firefox add-ons | `extensions/*.xpi` per profile | Browser quit; Trash. |
| Spotlight importers | `~/Library/Spotlight`, `/Library/Spotlight` | Trash (root places through the helper). |
| Preference panes | `~/Library/PreferencePanes`, `/Library/PreferencePanes` | Trash, as above. |
| Quick Look plugins | `~/Library/QuickLook`, `/Library/QuickLook` | Trash, as above. |
| Internet plug-ins, audio plug-ins | `~/Library/Internet Plug-Ins`, `/Library/Internet Plug-Ins`, `~/Library/Audio/Plug-Ins/*`, `/Library/Audio/Plug-Ins/*` | Trash, as above. |

Each row shows the name, the version, the developer (signature Team ID where signed), the size, and
whether the phase 2 rules flag it.

## 6g. App updater

A new screen, Updates.
- **Finding updates.** For each app in `/Applications` and `~/Applications`:
  - Sparkle apps (`SUFeedURL` in `Info.plist`): the engine fetches the feed over HTTPS only (an `http`
    feed is listed as "not checked: the feed is not secure"), at most 1 MiB, 10 second limit, and reads the
    newest item's version. No other data is sent (no system profile, even if the feed asks for it).
  - App Store apps (`_MASReceipt` present): "Open in App Store".
  - Others: "Preen cannot check this app".
- **Installing.** Sparkle apps only, and only when the feed item has an EdDSA signature and the app has
  `SUPublicEDKey`: the engine downloads the archive (HTTPS, size from the feed, at most 2 GiB), checks the
  EdDSA signature against the app's own key, unpacks it into a private folder, checks that the new app's
  code signature is valid and its Team ID equals the installed app's, the app must be quit, then moves the
  old app to the Trash and puts the new one in its place. Any check that fails stops the update and leaves
  the old app as it was. Apps that need an administrator to replace go through the helper's existing
  uninstall path for the old copy.
- The person runs each update by hand; there is no automatic updating in this phase.

## Tests

Each group with a fake home and fixtures written in the test; the property list reader fuzzed; the
updater against a local HTTPS test server with a test EdDSA key, with tests for a bad signature, another
Team ID, an `http` feed, an oversize download, the app running. No test touches the real home, the real
network, or runs a real maintenance tool.

Hand tests (built, not run): H-P6-1 a Sparkle app updated; H-P6-2 a Time Machine local snapshot listed
and one deleted; H-P6-3 Safari history cleared with Full Disk Access.
