# Changelog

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
