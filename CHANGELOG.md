# Changelog

## After 0.3.2

- Licence: the source code is under the Functional Source License, Version 1.1, ALv2 Future License
  (`FSL-1.1-Apache-2.0`), licensor iRaven. Preen is source-available. The app and its installer keep their own
  terms in `LICENSE-APP.md`. Versions up to 0.3.2 keep the terms they were released with.

## 0.3.2

The first version with Protection, the Firewall and the Network screen. 0.3.0 and 0.3.1 were not published.
The rules are in `docs/design/2026-12-03-phase2-protection.md`, `-phase3-network.md`, `-phase4-firewall.md`,
`-phase6-parity.md`, `-phase7-menubar.md` and `docs/design/2026-12-05-page-standard.md`.

- Protection: a scan for malware and adware in startup items, running programs, login items, browser
  extensions and the folders where such files land. A finding can be put in quarantine, removed or kept. A scan
  can run on a schedule. A login item that is a bundle is judged by the bundle's signature.
- Firewall: on by default once the helper runs, with the security lists (malware, phishing, cryptomining) and
  the geography lists (North Korea, Iran). Other lists by category (ads and trackers, content), own lists to
  block or allow with import and export, rules for a domain, an address, a country or a city, and a switch per
  rule. Every blocked request is recorded and shown with the list or rule that blocked it.
- Timed allow: a blocked site can be allowed for 30 minutes to 24 hours after Touch ID or the password. The
  rule ends by itself.
- Ask before a site stays blocked: when a browser is blocked from a site of a Content list, a panel opens under
  Preen's menu bar item with Deny and Allow. The Ask choice can be set for a category, a list, a rule or a name.
- The names of a list can be opened and searched, and one name can be let through.
- Network: a live world map with city points, a card per app with destinations and sizes, the history of past
  requests, "Clear History…", and the "Internet" switch. Blocked places and requests are red.
- Overview: it also runs the malware scan and the large files scan, ends only when every step has ended, and
  has a Network card.
- Files: the Downloads review, duplicate files and folder sizes. More to clean: Mail attachments, unused
  language files, broken preference files and Photos caches.
- Menu bar: CPU, battery, network and Trash tiles, and a notice when the disk is nearly full or memory is short.
- Every page opens one way: a page that needs a scan shows its start page, a page that reads by itself shows
  "Loading" first.
- Long lists load in pages of 200 as you scroll: the names of a list (up to 2,000, then search), the firewall
  log and the recorded requests of an app. The first read shows a loading state, not an empty list.

Limits: pf blocks an address, so a name on shared hosting can block every site at that address. An `app` rule
and the "Internet" switch are saved and say "Needs the network filter"; nothing is blocked for them yet.
Not yet run on a real Mac: the firewall against real pf and the hand tests listed in the newest handover.

## 0.2.2

- Preen opens at login. The first time it runs from Applications it turns on "Open Preen at login" once;
  after that only the switch in Settings changes it. At a login launch only the menu bar item opens. The
  rules are in `docs/design/2026-11-15-menu-bar.md` section 9.
- A new icon: the iRaven raven, mirrored, in the Dock, the window and the menu bar.

## 0.2.1

Fixes after the first run of 0.2.0 on a real Mac (macOS 27.2.1). The rules are in
`docs/design/2026-11-20-fixes-0.2.1.md`.

- Uninstall: an app that root owns is never sent to the Finder, which cannot ask for a password here. Without the
  helper's part of the scan the app is listed with its size and says "an administrator must remove this app".
- The helper: a helper that is ready stays ready while its state is read again. Before, each return to Preen's
  window told the engine for a moment that the helper was gone, which took the administrator's part out of a
  running scan and started a new scan. Once the helper is approved, every scan includes its part.
- A command the window shows for the Terminal names the engine by its full path inside the app; the package
  installs no `preen` command. With a ready helper no command is shown for a system file a gone app left.
- Uninstall: nothing of an app's data or settings is touched before its bundle is in the Trash. When the bundle
  does not move, its files and permissions are left alone, and the result names the jobs that were stopped.
- Uninstall: a permission reset that macOS took and Preen could not check is no longer called "reset".
- Startup: after a stop, Preen waits up to 25 seconds for launchd to drop the job before it says what happened.
- Startup: a daemon whose program is reached through a link can be judged and switched off. Preen does not switch
  such a daemon on again when its program is not the system's own, and says so before the switch off.
- Startup: one row for a login item that macOS reports twice; the list is read again after every change.
- Permissions: the privacy databases are reached without reading the folders macOS closes on macOS 27. When macOS
  still refuses, the row says "macOS keeps this list to itself on this version" instead of asking for Full Disk
  Access. `preen doctor` names the place, the step that failed and the error.
- The result of a run says each fact once.
- Run on a real Mac (macOS 27.2.1): the reading of the privacy permissions, the list of apps with the helper on,
  and the helper's state while the window comes and goes. Not yet run there: a real uninstall of an app that root
  owns and the startup changes (hand tests H-F3 to H-F5 in the design document).

## 0.2.0

- Permissions: Preen finds your own privacy choices on macOS 27, where macOS moved them. A new group lists the
  leftover permissions of apps and tools that are gone, and the command line tools that hold permissions.
- Startup: with the helper, the launch daemons and agents of the whole Mac. A daemon can be switched off and on, a
  broken item removed and restored. Each item says who signed its program and what it may do.
- Uninstall: with the helper, apps that need an administrator (owned by the system, iPhone and iPad apps, apps with
  launch daemons and helper tools), with their files under `/Library`. Their daemons are stopped first. A restored
  app is checked for its signature.
- Apps that macOS keeps, such as Safari, are listed with the reason and never offered.
- A calm window: a warning look only where data could be lost or a failure changed the Mac; a smallest window size
  of 900 by 600; pages scroll up and down only, with no scroll bar.
- Fixed: on macOS 26 the window stopped right after the first scan (the Overview's columns).
- The installer and the disk image: readable labels in the disk image, a clearer first and last page in the
  installer, and a setup that ticks each step as soon as it is done.
- None of the new features has been run on a real Mac yet; the hand tests are in the design documents.

## 0.1.1

- An installer package and a first-run setup with two steps: Full Disk Access and the administrator
  helper.

## 0.1.0

- The first preview: the window app and the command line, with the administrator helper.
