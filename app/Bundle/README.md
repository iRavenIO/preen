# app/Bundle

This directory holds the text files that the build puts into `Preen.app` and into the installer package.
It holds no code of the window or the engine.

## Contents

| Path | What it does |
|---|---|
| `app/Bundle/dev.koushamad.preen.helper.plist` | Tells launchd how to run the root helper and which two services it offers |
| `app/Bundle/helper-Info.plist.in` | Template of the Info.plist that is built into the helper program |
| `app/Bundle/monitor-Info.plist.in` | Template of the Info.plist of the monitor's system extension |
| `app/Bundle/monitor.entitlements.in` | Template of the three entitlements of the monitor |
| `app/Bundle/filter-Info.plist.in` | Template of the Info.plist of the network filter's system extension |
| `app/Bundle/filter.entitlements.in` | Template of the entitlements of the network filter |
| `app/Bundle/fonts/schibsted-grotesk-latin-wght-normal.woff2` | Schibsted Grotesk, Latin letters only, variable weight: the font of the name, titles and large numbers |
| `app/Bundle/fonts/schibsted-grotesk-LICENSE.txt` | Its licence (SIL Open Font License 1.1). `THIRD-PARTY-NOTICES` holds it too |
| `app/Bundle/app.entitlements.in` | Template of the four entitlements of an app that holds the monitor and not the filter |
| `app/Bundle/app-filter.entitlements.in` | Template of the six entitlements of an app that holds the network filter, with or without the monitor |
| `app/Bundle/pkg/distribution.xml` | Layout of the installer: pages, pictures, oldest macOS and target disk |
| `app/Bundle/pkg/welcome.html` | First page of the installer |
| `app/Bundle/pkg/conclusion.html` | Last page of the installer |
| `app/Bundle/pkg/scripts/preinstall` | Asks a running Preen to quit before the copy |
| `app/Bundle/pkg/scripts/postinstall` | Opens Preen for the person at the screen after the copy |

The helper plist names two services. `dev.koushamad.preen.helper` is for the window.
`dev.koushamad.preen.helper.monitor` is for the monitor only.

`app/Bundle/profiles/` holds the three provisioning profiles of a release. See
[profiles/README.md](profiles/README.md).

## Use

The files are not run by hand. `make app`, `make monitor`, `make filter` and `app/Tools/make-pkg.sh` read them. These commands check their
syntax and change nothing:

```sh
plutil -lint app/Bundle/dev.koushamad.preen.helper.plist app/Bundle/*-Info.plist.in app/Bundle/*.entitlements.in
sh -n app/Bundle/pkg/scripts/preinstall
sh -n app/Bundle/pkg/scripts/postinstall
```

## Dependencies

- `make helper` replaces `@BUILD_NUMBER@` in the template and links the result into the helper.
- `make monitor` replaces `@VERSION@` and `@BUILD_NUMBER@` in the monitor template.
- `make filter` does the same with the filter template. It leaves `@TEAM@` in `NEMachServiceName`: macOS wants
  that name to begin with an app group of the team.
- With profiles, `make app` replaces `@TEAM@` in the entitlement templates, and in the Info.plist of the
  filter's copy inside the app, with the team of the profiles. It stops if the mark is left. The results of the
  entitlement templates stay in `build/`.
- `make app` copies the font and its licence to `Contents/Resources/fonts/`. `app/Sources/PreenUI/BrandFont.swift`
  registers the font from there; a debug build outside the app reads it from `app/Bundle/fonts/`.
- `make app` copies the helper plist to `Contents/Library/LaunchDaemons/` in the app.
- `app/Tools/make-pkg.sh` reads everything in `app/Bundle/pkg/`.
- The installer pictures are not stored here. `app/Tools/make-installer-art.swift` draws them
  from `design/iraven/installer`.
- The helper itself is in `core/`. Its service names must match the plist.

## Rules

- The class in `NEProviderClasses` is the `@objc` name in `app/Sources/PreenFilter/FilterProvider.swift`.
  `app/Tools/check-monitor.sh` holds its own copy of the filter's keys and values too.
- `NSEndpointSecurityEarlyBoot` is never set. A fault in the monitor could then stop the Mac from starting.
- The entitlements are used only with profiles. macOS does not start a program that claims them
  without one.
- The app claims a keychain group, `<team>.dev.koushamad.preen`. Without it macOS answers -34018 and a sign-in cannot be kept; a
  Developer ID alone is not enough (measured on 2026-12-26). A build signed ad hoc has none, so nobody can sign in there.
- The app claims the network entitlement and the app group only when the filter is in it.
- All profiles are of one team. The app group is `<team>.dev.koushamad.preen`, and the filter's Mach service
  name begins with it.
- `app/Tools/check-monitor.sh` and `app/Tools/check-bundle.sh` hold their own copies of the keys, values and
  entitlements. Change them together with the templates.
- The helper and the app carry the same build number. `app/Tools/check-bundle.sh` checks this.
- The install scripts never kill a program and never fail the installation. A problem with Preen must not
  leave the installer half done.
- The install scripts do nothing when no real user is at the screen.
- The installer puts only `Preen.app` in place, in `/Applications`.
- Do not add files to `app/Bundle/pkg/scripts/`. The package tool takes that whole directory as the
  install scripts.

## What to create in Apple's developer portal

All of this exists since 2026-12-24, and a build was signed with it. The profiles stay outside the repository. The
certificate and the profiles end on 2027-02-01.

A certificate of the type "Developer ID Application". Its name is `SIGN_ID`.

App IDs, explicit (not wildcard), each with these capabilities:

| App ID | Capabilities | Needed for |
|---|---|---|
| `dev.koushamad.preen` | System Extension. For the filter also Network Extensions and App Groups | either extension |
| `dev.koushamad.preen.monitor` | Endpoint Security. Apple grants it on request only | real-time protection |
| `dev.koushamad.preen.network` | Network Extensions and App Groups | the network filter |

The app group is `<team id>.dev.koushamad.preen`. It begins with the team, not with `group.`.
macOS needs no profile for such a group, so a profile that names no group at all is accepted. One that names
only other groups is refused. The profiles in use name no group, and the build was accepted.

Profiles, each of the type "Developer ID" (distribution), made after the capabilities are set:

| Profile for | Variable | Must grant |
|---|---|---|
| `dev.koushamad.preen` | `APP_PROFILE` | `com.apple.developer.system-extension.install`. With the filter also the two rows of the filter |
| `dev.koushamad.preen.monitor` | `MONITOR_PROFILE` | `com.apple.developer.endpoint-security.client` |
| `dev.koushamad.preen.network` | `FILTER_PROFILE` | `com.apple.developer.networking.networkextension` with `content-filter-provider-systemextension`, and the app group |

The value without `-systemextension` is for development builds and is refused.

For a release that other Macs accept, `app/Tools/release.sh` also needs an App Store Connect API key for
notarization, and, for the installer package, a "Developer ID Installer" certificate.

## Test

```sh
app/Tools/check-bundle.sh build/Preen.app
```

This needs a built app. The install scripts run only during an
installation and have no automatic test.

## Not finished

- A build with the entitlements and the three profiles was signed on 2026-12-24 and passes `check-bundle.sh`. It was
  not notarized and not started, so macOS has not loaded the extensions yet.
- The installer and uninstall texts say nothing about the monitor.
