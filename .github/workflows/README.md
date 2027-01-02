# .github/workflows

The tests and the release that GitHub runs.

| File | What it does |
|---|---|
| `.github/workflows/ci.yml` | The tests. Runs on a pull request, and the two files below call it. No secret |
| `.github/workflows/main.yml` | After a merge into `main`: the tests, unless the pull request has tested exactly these files. No secret |
| `.github/workflows/release.yml` | A tag `N.N.N`: checks, tests unless these files have passed them, signed and notarised build, attestation, GitHub release |
| `.github/dependabot.yml` (one level up) | Weekly updates of the actions, the Go modules and the Swift package |

## Not twice

`app/Tools/ci-tested.sh` asks GitHub whether the 13 required jobs were green for exactly these files: in a run of the
merged pull request of this repository, whose last commit held all of `main` and has the same files, or in a run on
`main`. Then no Mac job for tests runs again, neither after the merge nor for a release. The signing job has no condition
of its own: it starts when the tests passed or were left out for this reason, and never after a red, cancelled or missing
round. When it cannot be told for sure, or GitHub does not answer, the tests run. On a pull
request they always run.

## Make a release

1. Add a `## N.N.N` section to `CHANGELOG.md` and commit it.
2. Tag that commit `N.N.N`, without `v`, and push the tag.

Every tag except `data-...` starts the workflow. A tag that is not `N.N.N`, or has no section, is refused.
A release that exists is never overwritten. If a run leaves a draft, delete the draft and run it again.

## What a release holds

The `.pkg`, the `.dmg`, a `.sha256` file for each, and `SHA256SUMS` with both checksums. A `data-` tag runs nothing.

To check who built a file: `gh attestation verify <file> --repo iRavenIO/preen`.

## Secrets

| Name | What it holds |
|---|---|
| `APPLE_APPLICATION_P12_BASE64` | A `.p12` with the "Developer ID Application" certificate and its key, as base64 |
| `APPLE_APPLICATION_P12_PASSWORD` | Its password |
| `APPLE_INSTALLER_P12_BASE64` | A `.p12` with the "Developer ID Installer" certificate and its key, as base64 |
| `APPLE_INSTALLER_P12_PASSWORD` | Its password |
| `APPLE_NOTARY_KEY_P8` | The text of the App Store Connect API key file |
| `APPLE_NOTARY_KEY_ID` | The id of that key |
| `APPLE_NOTARY_ISSUER_ID` | The issuer id |
| `APPLE_TEAM_ID` | The team id |

## The kind of Mac

The Mac jobs run on `macos-26`, a Mac with Apple silicon. When GitHub has none free, set the repository variable
`MAC_IMAGE` to `macos-26-intel` (Settings, Secrets and variables, Actions, Variables) and run the jobs again. Remove
it later. The jobs that build the window (`swift`, `extensions`, `sign`) have their own variable, `MAC_IMAGE_APP`,
because an Intel Mac there builds Swift much more slowly. The build makes both architectures on either Mac.

## The engine's tests

The jobs `engine plain|tagged|race` run `app/Tools/ci-go-test.sh`; `tagged` and `race` use the build tag `preentest`
and fail when no test ran in the whole part. `engine plain executor` has no tests and only shows that the package
builds without the tag.

## Tests that measure a time

A shared Mac is often slow. In the jobs that must pass, a time over its limit is only logged; what the code returned
still counts. The job `engine speed (a report)` runs these tests with their limits. When it is red, look whether the
code became slower. It blocks no pull request, and a release does not run it.

The job `window tests (a report)` runs `PreenUITests`, the tests that draw the window: a shared Mac has no screen
session of its own. It also runs the app's tests that measure a time (`quick` in
`app/Tests/PreenKitTests/SharedMac.swift`) and the picture distances, which were measured on Apple silicon. It blocks nothing either. Run them on your Mac before a change of the window:
`app/Tools/safe-test.sh swift test --package-path app --filter '^PreenUITests\.'`.

Both jobs run under `app/Tools/ci-watch.sh`. When nothing is printed for 15 minutes, it prints what each
program is doing and ends the job. The last test that started is the one that hangs; `Call graph` in the log shows where.

The repository variable `SPEED_REPORT` with the value `off` holds both back, for a day when Macs are short. See
`core/speedtest`.

## City table

The release needs a release with the tag `data-<version>` that holds `geocity.pdat`. The version and the
checksum are in `data/geocity.sha256`. Change both together.

## Test

```sh
app/Tools/ci-test.sh
app/Tools/ci-workflows-test.sh
app/Tools/safe-test-test.sh
```
