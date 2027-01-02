# core/updates

Finds newer versions of other apps. See
[how Preen is built](../../docs/how-preen-is-built.md#what-goes-over-the-network). It is the first part of Preen that
uses the internet. It can do one update: download the new app, check it, quit
the installed app, put the new one in its place and move the old one to the
Trash.

## Files

| File | What it does |
|---|---|
| `fetch.go` | `Client`, `Client.Feed` and `Client.Archive`: the only network code of the engine |
| `electron.go` | Reads `app-update.yml` of an Electron app, and the version and the archive of its feed |
| `feed.go` | `ParseFeed`: the RSS feed of Sparkle |
| `proxy.go` | Reads the system's settings: whether a proxy is set |
| `version.go` | `Compare`: two versions, as Sparkle compares them |
| `apps.go` | The apps that can be checked, from their `Info.plist` |
| `check.go` | `Check`: list the apps, ask the feeds, give each app a state |
| `show.go` | `Sort` and `Result.Versions`: how a list is shown |
| `prepare.go` | `Prepare`: the checks of the installed app, the download, the signature, the checks of the new app |
| `unpack.go` | Unpacking a `zip` or `dmg`, the choice of the app, the walk over its files |
| `replace.go` | `Replace` and `BlockedBy`: the quit, the change of places, the Trash, the opening |
| `journal.go` | The journal of a replacement, and how `Sweep` settles one |
| `work.go` | The work folder, its lock, its removal, and `Sweep` |
| `tools.go` | The three programs: `ditto`, `hdiutil`, `spctl` |
| `seams_test_tag.go` | `NewForTest`, `NewDepsForTest` and `NewReplaceDepsForTest`, in a test build only |

## How to use it

```go
list, err := updates.Check(ctx, updates.New(), home, func(done, total int) {})
```

`Check` asks the servers, so call it only after the person asked for it.

```go
d, err := updates.NewDeps(home)
p, err := updates.Prepare(ctx, d, result.App, *result.Release, func(done, total int64) {})
defer p.Close() // removes the work folder
```

`Prepare` also asks a server, so call it only after the yes of the person.
```go
r := updates.NewReplaceDeps(executor.SystemApps(), log, trash.Default(), memory.ReopenApp, protected)
out := updates.Replace(ctx, r, p) // closes p
left, err := updates.Sweep(d, trash.Default())
```

`Replace` also needs the yes of the person. `Sweep` runs at the beginning of a
check and of an update, never when the engine starts.

## States of a check

| State | Meaning |
|---|---|
| `newer` | A higher version fits this Mac and can be installed. `Release.Major` marks a major upgrade; the newest one that is not major comes first |
| `newer-in-app` | A higher version that Preen may not or cannot install: a link only, informational, or above `minimumUpdateVersion` |
| `needs-newer-macos` | A higher version exists only for a newer macOS |
| `not-for-this-mac` | A higher version is shut out by the newest macOS or the processor it names |
| `current` | No item outside channels names a higher version |
| `not-secure` | The feed, or a redirect of it, is not HTTPS |
| `failed` | The feed could not be read, or has an item with no version and nothing newer |
| `own-updater` | An Electron app with a higher version, whose feed names no zip with a size and a SHA-512, or gives the release to a part of the people only. The updater of the app does it |
| `store` | The app came from the App Store |
| `cannot-check` | No feed, or no `CFBundleVersion` to compare |

On a Mac with a proxy (HTTPS, SOCKS, automatic configuration or discovery)
`Check` returns `ErrProxy` and sends nothing. For a `newer` row `Developer` is
who signed the installed app.

Before `Prepare`, `BlockedBy` says whether what runs stands in the way:
`protected`, `other-copy`, `other-user`, `background`.

## One update

The steps, in this order. A failure gives an `*Error` with a reason and
removes the work folder.

| Step | What is checked | Reasons |
|---|---|---|
| Installed app | Not root; where the list looks; no link; owned by the person; not locked; its folder writable; same volume as the work folder; `Info.plist` as listed; Developer ID with a team; update key; archive, signature and size in the feed; `zip` or `dmg` | `needs-admin`, `locked`, `other-volume`, `changed`, `broken`, `not-signed`, `no-key`, `no-archive`, `kind` |
| Work folder | `~/Library/Application Support/Preen/updates/<random>`, mode 0700; free space four times the archive | `no-space`, `failed` |
| Download | Exactly the size of the feed, into a new file | `download`, `wrong-file`, `proxy`, `not-secure`, `no-space` |
| Signature | EdDSA over the whole archive with the key of the installed app, or the SHA-512 of the feed for an Electron app (`wrong-file`), before anything looks into it; once more after unpacking | `signature`, `changed` |
| Unpack | `ditto` or `hdiutil`; one app with the same bundle id at the top, or in the one folder of a zip; it gets the name of the installed app | `unpack`, `licence`, `installer`, `not-found`, `unsafe-content` |
| New app | No setuid, setgid, device, pipe, socket or link that leads out; strict signature; same team; Gatekeeper; version of the feed and higher; macOS; processor | `unsafe-content`, `not-signed`, `team`, `gatekeeper`, `version`, `needs-newer-macos`, `processor`, `changed` |

`cancelled` can come from any step. No error holds a path or an address.

## Replacing the app

`Replace` gives `installed`, `unchanged` with a reason, or `unknown`.

| Step | What happens | Ends with |
|---|---|---|
| Quit | The quit of an uninstall, never by force; a member that stays, a refusal or another copy stops it. A cancel counts until here | `still-running` (only when a quit was asked), `background`, `other-copy`, `failed`, `cancelled` |
| Check again | Both apps: device and inode, code directory hash and Team ID. Nothing of them runs | `changed` |
| Journal | `journal.json` in the work folder, mode 0600, on the disk before anything moves | `failed` |
| Change places | Nothing of the app runs; one `renameatx_np` with `RENAME_SWAP` through handles of the two parent folders; both places read again | `still-running`, `app-management`, `changed`, `unknown` |
| Last check | The new app at its final place: strict signature, same code directory hash and Team ID. When it fails, the places change back | `changed`, `unknown` |
| Trash | The old app, from the work folder. When that fails, the places change back | `trash`, `unknown` |
| End | The journal and the work folder go; the app opens again when its own program ran, also after `unchanged`; when it did not, the apps inside it that were quit are opened again | |

`ReplaceDeps.OnlyClosed` is for an update that nobody asked for at that moment: it asks nothing to quit. When anything
of the app runs, at the start or right before the change of places, it ends with `open`, and `Keep` leaves the checked
update for later.

The old app is never deleted. At every moment it is at its place, in the work
folder or in the Trash. A failed opening changes only `reopened`.

`Sweep` settles a work folder with a journal, whatever its age: the new app in
place and the old one in the folder sends the old one to the Trash, when
the new one passes the strict check and has the same team; the old app
in place and the new one in the folder removes the folder. So does the new app in place with
no app left in the folder: the old one had already gone to the Trash. Anything else, a
journal that cannot be read or a Trash that fails leaves all and returns a
`Leftover`. A folder with a journal is not removed by any other path.

## Rules and reasons

The addresses and feeds are written by strangers.

- HTTPS only, TLS 1.2 or later, the certificates of the system, at most 5
  redirects, each to HTTPS.
- The server gets `Host`, `User-Agent: Preen` and `Connection: close`. No
  cookie, no `Referer`, no login. A server learns nothing of the Mac.
- No proxy is used. A proxy resolves the name itself, so the address could not
  be checked, and it can ask for a password. When the system has one, nothing
  is asked: a direct way would show the server an address the person hides.
- The address is checked when the connection is made, and the connection goes
  to that exact address. An app's file must not make Preen talk to a router.
  One refused address refuses the whole name. An address in a network of this
  Mac is refused too, also when it looks public.
- Port 443 only, or the port the address of the app names.
- A packed answer is refused, so a small answer cannot grow past the limit.
- A feed has no DTD, so no entities of its own.
- A feed with nothing to compare gives `failed`, never `current`.
- An archive address that is not HTTPS is dropped. The item still counts.
- Apple's apps (name and signature) and Preen are left out. Links are not
  followed. Nothing runs as root.

## Which apps are updated, and why

| Kind of app | Decision | Reason |
|---|---|---|
| Sparkle feed | Installed | The EdDSA signature of the archive, then the checks of the new app |
| Electron (`app-update.yml`) | Installed | There is no signature of the archive. Its SHA-512 comes from the same server, so it only finds a damaged download. The new app decides: signed by the same developer team as the installed one, taken by Gatekeeper, the same identifier, a higher version. A server in wrong hands could at most offer a real, newer app of that developer. What is weaker than for Sparkle: the zip is unpacked before anything in it is checked. It is unpacked by `ditto`, as the person, in a folder of its own |
| App Store | The person, in the App Store | macOS gives other apps no supported way to start these updates. Preen opens the page Updates of the App Store and says whether it updates by itself |
| Needs an administrator (`needs-admin`) | Not installed | Such apps are put there by an installer package and mostly have an updater with its own root part. Replacing one as root would open a way for a download to write as root, for few apps. They stay in the list with the reason |
| No feed (`cannot-check`) | Shown | Preen does not guess an address |

## Limits

A feed: 2 MiB, 15 seconds, 4 at the same time, 2000 items, 32 levels of XML.
An `Info.plist`: 1 MiB. A list: 500 apps.

## Depends on

`apps` (the folders of apps), `codesig` (the signature checks), `memory` (the
quit), `trash`, `fsx`,
`owner` (runs the three programs), `plistx` and `scanner` (signatures and text
that is safe to show). `core/serve` (`updates_check`, `update_install`) and `core/cmd/preen`
(`preen updates`) depend on it.

## Tests

```
go -C core test ./updates/
go -C core test -fuzz FuzzParseFeed -fuzztime 20s ./updates/
go -C core test -fuzz FuzzCompare -fuzztime 20s ./updates/
```

`Prepare` is tested on made apps in temporary folders with the real `ditto` and
`hdiutil`; the signature check and `spctl` are stand-ins. The image tests are
skipped where `hdiutil` cannot make an image. An image with a licence cannot be
made with `hdiutil` here, so that answer of `imageinfo` is a stand-in.

The tests use a local server. Their dialer refuses every other address, so no
test reaches the internet. `guard_test.go` fails when another file of the
engine imports a package that can open a connection.

`Replace` and `Sweep` are tested with the real change of places in temporary
folders; the quit, the Trash, the signature check and the opening are
stand-ins. No test replaces a real app.

## Not built

Any command line for an update. A network's own NAT64 prefix is
not known, so an address behind one is not seen as local. An attach of an image
that is cut off at the very moment of mounting can leave it mounted until
`Sweep`. An engine that ends after the old app went to the Trash and before the
journal is removed leaves a folder that `Sweep` only names. An engine that ends
during the last check leaves the new app in place; `Sweep` compares identities
only and does not run that check again.
