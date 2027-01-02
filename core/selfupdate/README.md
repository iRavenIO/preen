# core/selfupdate

Finds, checks and installs a newer version of Preen itself. The engine of the person looks and downloads. The helper
checks again and installs, because the app in `/Applications` belongs to root.

## Files

| File | What it does |
|---|---|
| `source.go` | The one place that names the source: the newest release of `iRavenIO/preen` on GitHub. Takes only a finished release with one package, its size and its SHA-256 |
| `fetch.go` | Downloads the package into `~/Library/Application Support/preen/self-update` and checks it. A package that is already there is not downloaded again |
| `check.go` | The checks of a package, the same for the engine and the helper |
| `install.go` | The part that runs as root: keep the version in use, run Apple's installer, look whether the new version runs, go back |
| `realpackage_test.go` | Runs the checks on the real package in the release workflow |

## What a package must pass

1. Its size and SHA-256 are those of the release.
2. `pkgutil` names Preen's own team as the signer, with an installer certificate. The team is the one that signed the
   running program, not a value in the code.
3. `spctl` says `Notarized Developer ID`. With Gatekeeper turned off it says something else, and the package is refused.
4. It holds exactly `Preen.app`, whole and signed by the same team, with Preen's identifier.
5. Its version is higher than the one in use. An older or equal version is never installed.

The helper does 2 to 5 itself. It gets the bytes, never a path, and believes nothing the app says about them. Until a
download passes, its path is not told to the window.

## The install

1. The version in use is copied to `Library/Application Support/preen/self-update` in root's home.
2. Apple's `installer` installs the package. Its scripts ask Preen to quit and open it again.
3. The helper looks for three minutes whether the new version runs, and runs for 20 seconds. If not, the kept version
   changes places with it in one step and is opened.

The kept version is removed when the new one runs, or at the next start of the helper.

With nobody at the screen the package opens nothing, so the new version then stays without this look.

## What it depends on

`core/updates` for the connection (passed in as `Web`), `core/codesig`, `core/owner` to run the system's tools,
`core/fsx` to remove its own files. `core/serve` (`self_check`, `self_fetch`) and `core/helper` (`preen` in
`data_begin`) use it.

## Test

```sh
app/Tools/safe-test.sh go -C core test ./selfupdate
```

The tests use made apps and stand-ins for the tools. The install as root on a real Mac is not covered by them.
