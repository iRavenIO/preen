# app

This directory holds the Mac side of Preen, a cleaner for macOS. It is a Swift package with three programs:
the window that the person uses, a monitor that watches for harmful software, and a network filter.

The work on files is done elsewhere. The Go engine and the root helper in `core/` scan, plan and remove. The
window shows what the engine found, asks the person, and tells the engine what to do.

## Contents

| Path | What it does |
|---|---|
| `app/Package.swift` | Declares the targets, their links and the oldest macOS they run on (14) |
| `app/Sources/` | The code of the window and the monitor |
| `app/Tests/` | The tests of that code |
| `app/Bundle/` | Property lists and installer files that go into the built app and package |
| `app/Tools/` | Scripts that check, draw, package and release |

## Targets

| Target | Kind | What it is |
|---|---|---|
| `PreenKit` | Library | State and logic of the window, and the clients of the engine and the helper |
| `PreenUI` | Library | The SwiftUI screens |
| `PreenAccount` | Library | Sign-in and newer data from an Odin installation; the only part that talks to a server |
| `Preen` | Program | The app: windows, menu bar and system observers |
| `PreenMonitorCore` | Library | The decisions of the monitor, without any call to macOS security events |
| `PreenMonitor` | Program | The Endpoint Security monitor |
| `PreenFilterCore` | Library | The decisions of the network filter, without any call to macOS networking |
| `PreenFilter` | Program | The network filter, a system extension. Built, never run |

## Use

Run these from the root of the repository.

```sh
swift build --package-path app
swift test --package-path app --filter PreenMonitorCoreTests
app/Tools/check-sources.sh
```

`make app` builds `build/Preen.app` with the engine and the helper inside. It signs ad hoc unless `SIGN_ID`
is set.

The monitor goes into the app as a system extension only with a real `SIGN_ID` and two provisioning
profiles, `MONITOR_PROFILE` for the monitor and `APP_PROFILE` for the app. Without the two the app has no
extension, and the build says so. `make monitor` builds the unsigned extension in `build/`, and `make filter`
the unsigned network filter. The filter goes into the app in the same way, with `FILTER_PROFILE` and
`APP_PROFILE`, and is turned on in the Firewall screen.

The `Makefile` builds against the macOS 26.5 SDK when that SDK is installed. It says why: the SwiftUI of
the macOS 27 SDK needs a macro plugin that the command line tools do not ship.

## Dependencies

- Needs the Swift toolchain and the macOS frameworks. The package names one outside Swift package, `odin-swift`, a public one, fetched from GitHub and used only by `PreenAccount`.
- At run time the window needs the engine at `Preen.app/Contents/Helpers/preen`, built from `core/`.
- For system places it talks to the root helper, also built from `core/`.
- The monitor talks only to the root helper.
- The `Makefile` at the root builds the app from this package.

## Rules

- The window never deletes files itself. All removal belongs to the engine, so one set of safety checks
  covers every removal. `app/Tools/check-sources.sh` enforces this.
- Sources are Swift. A `README.md` is the one other file the check accepts below `app/Sources/`.
- The window starts one program, the engine, from one file. The same check holds this.

## Test

```sh
swift test --package-path app
app/Tools/check-sources-test.sh
```

The first command runs every Swift test. The second proves that the source check refuses what it should.
`make test` runs these, the Go tests and the tests of the profile and monitor checks.

## Not finished

- Sign-in and newer data are built and hidden: there is no server. They were tested with fakes and a made-up
  server only.
- No build with the monitor in it was ever made: there is no profile yet.
- The Protection page has the row that turns real-time protection on and off. It was tested with fakes only:
  without the monitor in the app it shows that this copy has no real-time protection.
- The card of the files that real-time protection found, with Quarantine, Delete and Keep, is on the Protection
  page, with the kept files under it. It was tested with fakes only. The menu bar lines about stopped and started
  files lead to that page.
- The monitor has never run against real macOS events.
- The network filter is built and goes into a signed app when the profiles are given. It has never run on a
  Mac.

What is built and not yet tried is listed in [Known limits](../docs/how-preen-is-built.md#9-known-limits).
