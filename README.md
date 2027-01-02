# Preen

Preen is a free Mac app that looks for malware, strange connections and hidden orders in the files your
AI agents obey, and cleans your Mac. It shows what it found, lets you choose, and removes nothing without
your yes.

It comes as a window app, `Preen.app`, and as a command line, `preen`. Both use the same engine, which
holds every rule and does every removal.

Preen is a preview. Large parts of it have not yet been tried in daily use (see [State](#state)). The
documentation is at [preen.iraven.io/docs](https://preen.iraven.io/docs/quickstart/). Preen is open source
under the Apache License 2.0.

Everything here builds from this repository. The window app also fetches one public Swift package,
[odin-swift](https://github.com/iRavenIO/odin-swift), for the sign-in.

## What it needs

- macOS 14 or later, on Apple silicon or Intel.
- To build: Go 1.27 and the Xcode command line tools (`xcode-select --install`). The window app also
  needs Swift 6.

## Install

Download Preen from the releases page of this repository.

- **Installer package**, `Preen-<version>.pkg`, when the release has one. Open it. It puts Preen in
  Applications and opens it.
- **Disk image**, `Preen-<version>.dmg`. Open it and drag Preen to Applications. Open it from there.

Each file has a `.sha256` file beside it. Compare it with `shasum -a 256 <file>`.
To check that GitHub built it from this repository: `gh attestation verify <file> --repo iRavenIO/preen`.

Then give Preen what it needs:

1. Full Disk Access (see [Full Disk Access](#full-disk-access)). Without it some folders show as
   `no-access`.
2. Optional: the administrator helper, for the system's own files. In Settings press Install Helper,
   then switch Preen on in System Settings, Login Items. macOS asks for an administrator password.
   Preen never sees it. The helper works only when Preen runs from Applications.

Then open the Overview and press Scan. The scan removes nothing.

To remove Preen, open Settings and press Remove Helper, quit Preen, and move it to the Trash.

## Build and run

```sh
make build        # the command line: build/preen (arm64 and amd64)
./build/preen scan
```

The window app:

```sh
make app          # build/Preen.app, signed for this Mac only (ad hoc)
make app SIGN_ID="Developer ID Application: ..."
make app SIGN_ID="..." APP_PROFILE=<file> MONITOR_PROFILE=<file> FILTER_PROFILE=<file>
make app-check    # check the bundle, the helper and the signing requirements
```

- macOS runs the helper only for an app signed with a real identity and placed in `/Applications`. An
  ad hoc build cannot use it.
- Real-time protection and the network filter are system extensions. They go into the app only with a
  real identity and Apple's provisioning profiles. [app/Bundle/README.md](app/Bundle/README.md) says
  what to create.
- The city table of the map is not in the repository. Without it `make app` says "No city table: the
  map shows countries only." and builds.
- `app/Tools/release.sh <version>` makes the disk image. The top of the script says what it needs.

The city table of the world map is too large for git. `make app` builds without it. To get it:

```sh
app/Tools/get-city-table.sh
```

## Test

```sh
cd core && ../app/Tools/safe-test.sh go test ./...     # the engine, unable to write into your home
make test                    # engine, app and script tests; needs the Swift package above
make vet                     # go vet, gofmt, swift build and a check of the app's sources
make screens                 # draw the screens of the window into build/screens
```

Tests work on made-up data. No test touches your real home. GitHub runs them on every pull request; see
[.github/workflows/README.md](.github/workflows/README.md).

## Map of the repository

| Directory | What it holds |
|---|---|
| [`.github/`](.github/workflows/README.md) | The tests and the release that GitHub runs |
| [`app/`](app/README.md) | The Swift code: the window, the monitor, the network filter, their tests and the release tools |
| [`core/`](core/README.md) | The Go code: the engine, the command line, the root helper and the data tool |
| [`data/`](data/README.md) | The sources of the data files and the signed files that ship |
| [`scripts/`](scripts/README.md) | Helper scripts for working on the repository |

Where to read next: [docs/how-preen-is-built.md](docs/how-preen-is-built.md) for how the parts work
together, [core/README.md](core/README.md) for how scanning and removing work,
[app/README.md](app/README.md) for the window, [CHANGELOG.md](CHANGELOG.md) for what changed.

## What Preen does

- **Overview.** One scan of the whole Mac that ends in one plan and one button. The window opens here.
- **Junk files.** User caches, logs, crash reports, browser caches, the Trash, old installers, Mail
  downloads and iOS backups.
- **Developer data, virtual machines and AI models.** Xcode data, simulators, package caches, project
  build folders, virtual machine disks and local models.
- **Applications.** Uninstall, reset (remove an app's data, keep the app) and the leftovers of apps
  that are gone.
- **Permissions.** Which apps hold which privacy permissions, and reset.
- **Startup.** Login items, launch agents and launch daemons: switch off, on, or move to the Trash.
- **Memory.** The figures, the biggest users, Quit for one app, and emptying the file cache.
- **Files.** Large and old files, the Downloads folder, duplicates and folder sizes.
- **Protection.** A scan for malware and adware with quarantine and schedules, real-time protection,
  and a check of the files that coding agents read.
- **Firewall and Network.** Lists and rules that block sites, addresses, countries, cities or one app,
  a log of what was blocked, and a live map of where the Mac connects.
- **Agents.** What the coding agents on this Mac did, with Pause and Stop for dangerous actions.
- **Extensions, Maintenance, Updates and Privacy.** Plug-ins and extensions, rebuilding system
  indexes, newer versions of your apps, once a day by themselves if you want, saved Wi-Fi networks and histories.

Preen works without an account. The app holds the malware rules, the agent rules, the country tables
and map, and the lists against malware, phishing and cryptomining. With an account it gets the other
lists and newer data.

## Commands

A command that changes something is a dry run unless you add `--apply`. `preen help` lists all
commands, and `preen <command> --help` says more.

```sh
preen scan                                  # every group and finding, with sizes (--json for scripts)
preen scan --module developer               # also virtual-machines, ai-models, or all
preen clean                                 # dry run of what a scan marks [x]
preen clean --apply                         # remove those items
preen clean --none --group user-logs        # start from nothing, take one group
preen clean --except-item ~/Library/Caches/plaincache
preen overview                              # look at the whole Mac; removes nothing
preen clean applications --app "Name"       # dry run: uninstall (--reset keeps the app)
preen permissions                           # per app; preen permissions reset "Name"
preen startup                               # preen startup disable, enable, remove "Name"
preen memory                                # preen memory quit "Name"; sudo preen memory free
preen protect scan ~/Downloads/x            # check one file, folder or app for malware
preen agents log on                         # start the log of the coding agents
preen net                                   # connections of your apps, by app
preen firewall status                       # the firewall (needs root)
preen sizes ~/Downloads                     # sizes on disk of a folder
preen wifi                                  # the Wi-Fi networks this Mac remembers
preen updates                               # newer versions of your apps; installs nothing
preen data status                           # version, date and source of each data file
preen ignore add ~/Library/Caches/keep-me   # never offer this path again
preen roots add ~/Sites                     # where to look for project build folders
preen rules                                 # the catalogue
preen log -n 20                             # the operations log
preen doctor                                # versions, Full Disk Access, readable folders
```

The group and item names are the ones `preen scan` prints. A selector that names nothing stops the
command before anything runs.

## The administrator helper

The helper is a copy of the engine that runs as root, to reach files that belong to the system.

- It cleans system caches, system logs and system crash reports.
- It uninstalls apps that need an administrator, with their daemons, helper tools and files under
  `/Library`.
- It lists the launch daemons and agents in `/Library`, switches a daemon off and on, and removes an
  item whose program is gone.

It moves files to your Trash. It deletes only what you choose to delete: a local Time Machine
snapshot, or a file that real-time protection holds. It takes no command from the app, and it answers
only the signed Preen app and an administrator. One clean moves at most 300 items or 64 GB. The window
itself never runs as root.

Restore puts back what the helper moved, for an item of at most 256 MB and 100,000 files. A bigger one
stays in your Trash. The Finder's Put Back does not work for these items.

```sh
sudo preen root scan                 # list the system's own places; changes nothing
sudo preen root clean                # dry run; --apply moves items to your Trash
sudo preen root moves                # what was moved for you
sudo preen root restore ID           # put one move back (--apply to do it)
sudo preen root finish ID            # finish a move that stopped half way (--apply to do it)
sudo preen root forget-helper-floor  # let an older build of the helper run again
```

## Real-time protection and the network filter

The released app holds both. Each starts only after you switch it on and allow it in System Settings.
Both run on a real Mac, but neither has been tried for long.

Real-time protection checks a program before it runs, and files when they are written into the places
the malware scan looks. It needs the helper and Full Disk Access for Preen Monitor.

- It holds a file that the rules know as malware: the file does not start and does not open.
- It does not move or delete a file without your choice. You choose Quarantine, Delete or Keep.
- It lists adware and does not hold it.
- A program whose check takes longer than 2 seconds starts, and is checked afterwards.

The network filter lets a firewall rule apply to one app only.

## Delete permanently

The Trash is the default. For one run you can choose to delete instead. The choice is never
remembered and never used as root. In the window it is Delete Permanently, beside the Clean button. On
the command line:

```sh
preen clean ... --delete-permanently            # dry run
preen clean ... --apply --delete-permanently    # the real run
```

The window asks a yes that names each app, the number of items and their size. At a terminal you type
the number of items. No flag answers for you.

Only some kinds are deleted this way: caches that tools fetch again (Xcode module and documentation
caches, Maven, pnpm, CocoaPods, Playwright browsers), installers in Downloads older than 30 days, and
apps you own with their data and leftovers. Everything else in the run still goes to the Trash.

## Safety

- On the command line a dry run is the default.
- Safe items and the Trash are preselected. Review items go only when you select them.
- The Trash is emptied only after a confirmation that gives its count and size.
- A never-auto item, such as a virtual machine or a backup, needs a yes of its own.
- Protected paths, such as keychains, Mail, Messages, Photos, Calendars, Contacts, `~/.ssh` and
  `~/.gnupg`, can never be removed.
- Symbolic links are never followed, and nothing on another volume is touched.
- Right before removal each item is checked against what the scan saw. A changed item is refused.
- An item that could not be read completely is refused.
- A plan expires 15 minutes after its scan and runs once.
- A failed move to the Trash is reported as failed. It never becomes a delete.
- In a clean and in an uninstall the window asks an open app to quit, after your yes to a question
  that names it. A clean never quits an app by force, and opens it again. On the command line `clean`
  refuses an item whose app is running, and an uninstall needs `--quit`.
- Force Quit is offered only in an uninstall or on the Memory page, after its own yes.
- Every action is written to `~/Library/Application Support/preen/operations.jsonl`.

## Full Disk Access

Some folders, the Trash among them, cannot be read without Full Disk Access. To give it: System
Settings, Privacy & Security, Full Disk Access, switch on Preen, or your terminal for the command
line, then start it again.

## State

These were run on a real Mac: the Junk Files scan, installing and allowing the helper, the helper's
scan of system caches, logs and crash reports, reading privacy permissions, the Overview scan and the
Apps list with the helper on, and starting real-time protection and the network filter.

The rest is tested by Preen's own tests and, for the most part, not yet run on a real Mac. That
includes a real clean, uninstall and restore, Startup changes, the firewall against the real packet
filter, and real-time protection against real malware.

Known gaps:

- Preen installs its own newer versions only with the helper. Without it, Preen downloads and checks the package, and
  you open it yourself. Versions before 0.18.0 do not update themselves.
- Leftover permissions of apps that are gone cannot be reset; Preen opens the page of System Settings.
- Background jobs that an app registers from inside itself are not stopped.
- Group containers of apps are not matched.

## Licence

Preen is under the Apache License 2.0 (`Apache-2.0`). Copyright 2026 iRaven. See [LICENSE](LICENSE)
and [NOTICE](NOTICE). Parts made by others keep their own licences, listed in
[THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES).

The iRaven raven mark was drawn for iRaven. © iRaven. It is not covered by the Apache licence of the code.
