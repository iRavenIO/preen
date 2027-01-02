# Handover, 2027-01-02

For whoever goes on with Preen. It says what changed since 0.17.0 and what is still open.

## What changed for 0.18.0

| Topic | Issues |
|---|---|
| Once a day Preen updates the apps that are closed, after one yes | #45 |
| An open app: a message with "Quit and Install" and "Later"; else when it is closed, or after a restart of the Mac | #46 |
| Preen updates itself from the newest release on GitHub | #47 |
| Electron apps are installed too; the App Store opens at its updates; the reason for each kind of app | #48 |

Where to read: `core/selfupdate/README.md`, `core/updates/README.md` ("Which apps are updated, and why") and
`app/Sources/PreenKit/README.md` (`AutoUpdates.swift`, `SelfUpdate.swift`).

## A release now reaches every Mac

From 0.18.0 on, a tag does more than publish files: every Preen whose owner turned on the daily updates installs the new
release within about a day. So a tag must be meant for everybody. The release workflow runs Preen's own checks on the
signed package first (`TestThePublishedPackageIsTaken`); when they refuse it, nothing is published. Versions up to
0.17.0 do not update themselves: those people install 0.18.0 by hand once.

## Still open

- **The databases** (malware rules, firewall lists, country tables) update by themselves about once a day, only while
  somebody is signed in, because the server gives them only to an account. To give them to everybody the server must
  allow reading without an account. That is the owner's decision.
- **#21, the tests that depend on the Mac.** The speed report was green five times in a row. The window report needs five
  real green rounds; the count began with #49. Then the tests that measure a time become required again.

## Not tested

- The update of Preen itself on a real Mac: the helper that runs Apple's installer as root, Preen that quits and opens
  again, and the way back to the old version. The tests use stand-ins. It can first be tried from 0.18.0 to the version
  after it, with the helper approved.
- A real update of a real app by the daily run, and the buttons of a real macOS notification.
- An Electron app from a real server. The tests make the app, the feed and the zip.
- The own password at sign-in against a real server; a real VPN, a Mac that charges, a real local snapshot.
- The monitor at work. On the one Mac that was looked at, macOS refused it with "not permitted". It needs Full Disk
  Access, which the person gives in System Settings.

## How the work goes

- One pull request at a time, related issues together, one commit for each issue.
- Merge only when the 13 required jobs are green. A round takes up to an hour. GitHub's auto-merge does it for a pull
  request that was reviewed: `gh pr merge --auto --rebase NUMBER`. It is switched on for each one by hand, never for one
  of somebody else before a review. No workflow may merge.
- A Mac of GitHub sometimes loses its network. Then run only that job again.
- Only an administrator may set a tag.
