# Changelog

## 0.2.2

- Preen opens at login. The first time it runs from Applications it turns on "Open Preen at login" once;
  after that only the switch in Settings changes it. At a login launch only the menu bar item opens. The
  rules are in `docs/design/2026-11-15-menu-bar.md` section 9.
- A new icon: the iRaven raven, mirrored, in the Dock, the window and the menu bar.
- Licence: from this version on the source code is under the PolyForm Noncommercial License 1.0.0. The app
  and its installer keep their own short terms in `LICENSE-APP.md`. Versions up to 0.1.1 stay under the MIT
  licence, and 0.2.0 and 0.2.1 under the Microsoft Reference Source License.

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
- Licence: from this version on Preen is free to install and use, and its source can be read under the
  Microsoft Reference Source License. The app and its installer have their own short terms. See
  `LICENSE`, `LICENSE-APP.md` and `THIRD-PARTY-NOTICES`. Versions up to 0.1.1 were released under the
  MIT licence, and that stays true for those versions.

## 0.1.1

- An installer package and a first-run setup with two steps: Full Disk Access and the administrator
  helper.

## 0.1.0

- The first preview: the window app and the command line, with the administrator helper.
