# core

The Go side of Preen, a cleaner for macOS. It holds the engine that scans, plans and removes, the command
line, and the root helper. The window in `app/` is Swift. It deletes nothing itself and asks this code.

The module is `github.com/iRavenIO/preen/core`.

## Packages

| Path | What it does |
|---|---|
| `core/cmd/` | The three programs: `preen`, `preen-helper` and `preen-data` |
| `core/engine/` | The one front door to scans, plans and runs |
| `core/serve/` | The JSON-lines protocol of `preen serve` |
| `core/helper/` | The requests of the root helper, its floor and its firewall lists, and what it passes on of followed agents |
| `core/protect/` | The malware scan, its rules, the actions on findings and the keep list |
| `core/catalogue/` | The rules that say which locations a module may touch |
| `core/scanner/` | Finds and measures what the catalogue allows to remove |
| `core/plan/` | Turns chosen items into a plan of accepted and refused items |
| `core/executor/` | Runs a plan |
| `core/root/` | The engine's mode for work that needs an administrator |
| `core/paths/` | Decides which paths may be touched |
| `core/fsx/` | Opens, stats and walks files for the scanner |
| `core/trash/` | Moves items to the Trash; `core/trash/recycle` asks the system to do it |
| `core/records/` | Ignore lists and the operations log |
| `core/runlock/` | The lock between an update of an app and whatever else changes apps |
| `core/owed/` | The record of apps quit and not yet opened again |
| `core/apps/` | The index of installed apps |
| `core/startup/` | What starts by itself |
| `core/launchd/` | Rules about `launchctl` shared by the root engine and the startup list |
| `core/progpath/` | Looks up the program a launchd property list names |
| `core/perms/` | Which app holds which permission |
| `core/access/` | Full Disk Access and the folders behind it |
| `core/procs/` | The running programs |
| `core/memory/` | Memory use; `core/memory/appkit` asks an app to quit |
| `core/owner/` | Runs the tools that own data (`go`, `xcrun`, `ollama`) |
| `core/overview/` | Sums the steps of the Overview |
| `core/dupes/` | Files with equal content |
| `core/sizes/` | Folder sizes |
| `core/pkgdir/` | Folders that Finder shows as one file |
| `core/disk/` | Free space of a volume |
| `core/vitals/` | The figures of the menu bar |
| `core/extensions/` | Lists the extensions of apps and turns one on or off |
| `core/selfupdate/` | Finds, checks and installs a newer version of Preen itself |
| `core/updates/` | Finds newer versions of other apps; the only code that uses the internet |
| `core/wifi/` | Lists the remembered Wi-Fi networks and forgets chosen ones |
| `core/maintain/` | The maintenance tasks: Spotlight, local snapshots, Launch Services, DNS |
| `core/agentcheck/` | Reads the files that AI coding agents take as instructions and marks suspect lines |
| `agentlog/` | Reads what AI agents did on this Mac from their own session files |
| `agentlog/hold/` | The files a session of an AI agent made, held in the quarantine and put back |
| `agentlog/control/` | Pause, Continue and Stop of one session of an AI agent, and its programs for the cut of its network |
| `agentlog/seen/` | Follows the programs that AI agents really started, by the list of processes and the monitor |
| `core/codesig/` | Who signed a program |
| `core/plistx/`, `core/plistcf/` | Property lists: read them, and ask CoreFoundation whether it reads them |
| `core/datafile/` | Preen's signed data files |
| `core/dataindex/` | The index of newer data files on the server |
| `core/firewall/` | Firewall rules and the `pf` rule set made from them |
| `core/netmon/` | Open sockets and host names from DNS and TLS |
| `core/netview/` | The list of connections |
| `core/nethist/` | The history of network requests |
| `core/geo/` | Country tables and the world map |
| `core/speedtest/` | For tests: says that a measured time is over its limit |
| `core/relguard/` | Source check used by tests: a package that only reads must not write |
| `core/linkcheck/` | A test that the packages of the root engine link no AppKit |

## Use

Run these from the root of the repository.

```sh
go -C core build ./...
go -C core run ./cmd/preen help
make build
```

`make build` writes `build/preen`.

## Dependencies

- Needs macOS and the Go version in `core/go.mod`. The `Makefile` builds the programs with cgo.
- Outside modules: `cobra`, `golang.org/x/sys`, `golang.org/x/text` and `yaml.v3`.
- The window in `app/` starts `preen serve` and talks to `preen-helper`. The `Makefile` puts both into the app.

## Rules

- Removal goes through a plan made from scanned items. A plan expires and runs once.
- Nothing is followed through a link, and an item is checked again before it is removed.
- A failed move to the Trash never becomes a delete.
- The command line is a dry run unless `--apply` is given.
- Root work is never a command or a path handed over by a client.

## Test

```sh
go -C core test ./relguard ./linkcheck
make test
make vet
```

Many tests need the tag `preentest`, which adds seams that a release build does not have. `make test` runs the
Go tests plain and tagged, then the Swift tests.

## Not finished

- Real-time protection: the helper answers a monitor, but the app does not yet ship or control one.
- What is built and not yet tried is listed in [Known limits](../docs/how-preen-is-built.md#9-known-limits).
