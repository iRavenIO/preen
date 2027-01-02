# app/Tools

Scripts for the Mac side of Preen. They check the sources and the built app, draw the pictures, write the
licence notices and make the files that people download.

## Contents

| Path | What it does |
|---|---|
| `app/Tools/demo/` | The app with made-up data: a stand-in engine and the scripts that build and start `Preen Look.app`; see its README |
| `app/Tools/check-sources.sh` | Refuses app sources that could change files or start programs, use the on-device model outside `AppleOpinion.swift`, use Vision or ImageIO outside `PictureReader.swift` and `PicturePrint.swift`, call `Foundation.open` anywhere but in the one line of `PictureReader.swift`, load a picture from a path or address in `PreenKit` or `PreenUI` (`NSImage(contentsOf`, `NSImage(byReferencing`, `CIImage(contentsOf`, any call with `contentsOfFile` or `withContentsOf` as its first name, `CGDataProvider(url:`, `CGDataProvider(filename:`), name a way to write or to send (`FileManager`, `FileHandle`, `write`, `writev`, `pwrite`, `setxattr`, `fsetxattr`, `URLSession`) in those two picture files, or name Private Cloud Compute. The network filter's two directories have rules of their own: the imports each file may have, XPC in `HelperLink.swift` only, signatures in `CodeReader.swift` only, no writing, starting or connecting |
| `app/Tools/check-sources.pl` | The rules for each Swift file; only `check-sources.sh` runs it |
| `app/Tools/check-sources-test.sh` | Plants banned code in copies of the sources and expects a refusal |
| `app/Tools/check-bundle.sh` | Checks layout, built-in data, helper and signature of a built `Preen.app`. `Resources/data` must hold exactly the kinds that `BUILT_IN` in the `Makefile` names, each as in `data/built` when that file exists. `MacOS` and `Helpers` must hold no other program |
| `app/Tools/check-bundle-test.sh` | Makes made-up bundles and expects the check to refuse a wrong, changed or missing kind and a further program |
| `app/Tools/check-profile.sh` | Refuses a provisioning profile that does not fit a program and its entitlement |
| `app/Tools/check-profile-test.sh` | Makes throwaway signed profiles and expects each refusal |
| `app/Tools/check-monitor.sh` | Checks the system extension of the monitor, or by its name of the network filter, signed or not |
| `app/Tools/check-monitor-test.sh` | Changes copies of both built extensions and expects a refusal |
| `app/Tools/check-requirements.sh` | Proves the code-signing requirements of the helper against a built app |
| `app/Tools/make-icon.swift` | Draws the app icon, or the raven alone, from the drawings in `design/iraven`: `icon/preen.svg`, `icon/preen-small.svg` for 16 and 32 pixels, `logo/raven-ink-left.svg` |
| `app/Tools/make-notices.sh` | Writes the licence notices of the Go modules, of Go, of odin-swift, of the font in `app/Bundle/fonts` and of the sources of the data the app ships. It stops at a data kind without an entry |
| `app/Tools/make-installer-art.swift` | Draws the backgrounds of the installer window (light and dark) and of the disk image window, from the drawings in `design/iraven/installer` |
| `app/Tools/make-pkg.sh` | Makes the installer package from a signed app |
| `app/Tools/release.sh` | Makes the disk image and, when asked, the installer package, from the tagged commit |
| `app/Tools/release-test.sh` | Runs `release.sh`, `make-pkg.sh` and `make-notices.sh` with stand-ins for every tool and expects each refusal |
| `app/Tools/get-city-table.sh` | Downloads the city table from the release `data-<version>` and checks it against `data/geocity.sha256` |
| `app/Tools/get-city-table-test.sh` | Runs that script with stand-ins for `curl` and `gh` |
| `app/Tools/ci-sign.sh` | Used by the release workflow: makes the keychain of the job, runs `release.sh`, removes everything |
| `app/Tools/ci-publish.sh` | Used by the release workflow: makes a draft release, uploads, downloads and compares, then publishes |
| `app/Tools/ci-notes.sh` | Prints the section of one version from `CHANGELOG.md` |
| `app/Tools/ci-words-test.sh` | Runs the tests of `PreenUITests` that draw nothing |
| `app/Tools/ci-tested.sh` | Asks GitHub whether exactly the files of a commit have passed the 13 required jobs already |
| `app/Tools/ci-go-test.sh` | Runs one part of the engine's tests |
| `app/Tools/ci-watch.sh` | Ends a command that prints nothing for too long, and prints what it was doing. It fails when a run of Swift tests stopped before its end, also with code 0. It gives the command a terminal, so that each line comes at once |
| `app/Tools/ci-watch-test.sh` | Tests that script with small commands |
| `app/Tools/ci-test.sh` | Runs the four `ci-` scripts with stand-ins for `security`, `gh`, `go` and `release.sh` |
| `app/Tools/ci-workflows-test.sh` | Checks the safety rules of the workflows in `.github/workflows` |
| `app/Tools/safe-test.sh` | Runs a test command that cannot write into the real home |
| `app/Tools/safe-test-test.sh` | Proves that on made-up folders |
| `app/Tools/dmg-layout.sh` | Arranges the window of a mounted disk image |
| `app/Tools/brand/` | `raven-path.py`, which prints the strokes of the raven as Swift path calls |

The check also keeps the arguments of a program to `PreenMonitor/ESArguments.swift`, refuses any read of an environment, and allows the word `"rename"` in `PreenMonitorCore/FollowMessages.swift` only, as data of the helper's wire.

## Use

Run these from the root of the repository. Their output goes to `/tmp` or the screen.

```sh
app/Tools/check-sources.sh app/Sources
swift app/Tools/make-icon.swift /tmp/Preen.icns
swift app/Tools/make-icon.swift --raven /tmp/raven.png 1024
swift app/Tools/make-installer-art.swift /tmp/preen-art
app/Tools/make-notices.sh /tmp/THIRD-PARTY-NOTICES
python3 app/Tools/brand/raven-path.py
```

These need a built or signed app, or make release files.

```sh
app/Tools/check-bundle.sh build/Preen.app
app/Tools/check-monitor.sh build/dev.koushamad.preen.monitor.systemextension <build number> --unsigned
app/Tools/check-monitor.sh build/dev.koushamad.preen.network.systemextension <build number> --unsigned
app/Tools/check-profile.sh <profile> <bundle id> <entitlement key> [<value>]
app/Tools/check-requirements.sh build/Preen.app
app/Tools/release.sh <version>
```

`make-pkg.sh` needs `INSTALLER_ID` and takes an out folder as its third argument. `release.sh` needs:

- the tag `<version>` (no leading `v`) on HEAD and a clean tree. An export without `.git` needs `RELEASE_COMMIT`
  and `BUILD_NUMBER`; a shallow clone needs `BUILD_NUMBER`;
- `SIGN_ID`, a Developer ID Application identity;
- the three `NOTARY_` variables, or `UNNOTARIZED=1`, which names the files `Preen-<version>-unnotarized`;
- no `SERVER_CHOICE`, and a `THIRD-PARTY-NOTICES` that is current.

It puts the files into `build/` only after every check passed. `release.sh` puts the monitor in when
`APP_PROFILE` and `MONITOR_PROFILE` are set, and the network filter when `APP_PROFILE` and `FILTER_PROFILE` are
set. The top of each script explains its arguments. `make check` tells whether the notices are current.

Without a value `check-profile.sh` wants the entitlement to be true. With a value it wants a list that holds it.
`@TEAM@` in the value stands for the profile's team.

## Release from GitHub

Push a tag `N.N.N` whose version has a section in `CHANGELOG.md`. `.github/workflows/README.md` says what runs and
which secrets it needs.

## Dependencies

- `check-bundle.sh` runs `check-monitor.sh` for each system extension in the app. `check-bundle.sh`,
  `check-monitor.sh` and the `Makefile` run `check-profile.sh`.
- `make test` runs the test scripts and `demo/test_engine.py`, and `make monitor` and `make filter` before
  `check-monitor-test.sh`.
- The `Makefile` runs `check-sources.sh`, `check-sources-test.sh`, `make-icon.swift` and, for `app-check`,
  the bundle checks.
- `make-pkg.sh` reads `app/Bundle/pkg/`.
- `make-notices.sh` reads `core/go.mod`, `data/malware-rules.json` the licence files in `data/`,
  the `BUILT_IN` line of the `Makefile` and the checkout of odin-swift in `app/.build`.
- `check-requirements.sh` reads a reference file in `core/helper/testdata/`.
- `release.sh` runs the other packaging and check scripts.
- The numbers from `raven-path.py` are copied into `app/Sources/PreenUI/PreenMark.swift`.
- `make-icon.swift` holds no drawing and no colour: it reads the SVG files of the design.
- `make-installer-art.swift` reads the SVG files too and takes its colours from `design/iraven/tokens/tokens.json`.
  It stops at a colour in a drawing that is not one of its tokens. It leaves out the orange band of the installer
  drawings, which would lie behind the buttons. It draws the name on the disk image in Schibsted Grotesk Bold, from
  `design/iraven/fonts`, or in the system's bold font when that file cannot be read.
- The places of the icons in `dmg-layout.sh` are those of the plates in `installer/preen-dmg.svg`. Change both together.

## Rules

- The source check reads text. A banned word in a comment fails too. This errs on the safe side.
- Below `app/Sources/`, only Swift files and files named exactly `README.md` are allowed. Links are refused.
  C or assembly would escape the check.
- An exception in the check names one file and one exact form. A wider exception would let more calls pass.
- `check-profile.sh` never prints a value of a profile, except the team id with `--team`. It does not judge
  who signed the profile: macOS does that when the program starts.
- Release scripts never print the signing identity or the notary keys.
- `release.sh` and `make-pkg.sh` need no `sudo`.
- `make-notices.sh` stops at a licence it does not know, because a person must read it first.

## Test

```sh
app/Tools/check-sources-test.sh
app/Tools/check-profile-test.sh
app/Tools/check-bundle-test.sh
app/Tools/release-test.sh
python3 app/Tools/demo/test_engine.py
app/Tools/get-city-table-test.sh
app/Tools/ci-test.sh
app/Tools/ci-workflows-test.sh
app/Tools/safe-test-test.sh
make monitor && make filter && app/Tools/check-monitor-test.sh
```

The first works on copies in a temporary directory and takes a while. Add a case there for every new rule, and set
`want_cases` to match. `check-profile-test.sh`, `check-monitor-test.sh` and `release-test.sh` count their cases
in the same way. The other scripts have no automatic test of their own.

## Not finished

- The tests cover unsigned extensions and refusals only: a signed extension that passes is seen only in a real
  release.
