# core/cmd/preen-helper

The program that launchd runs as root for Preen's window. It joins the root engine, the request handler of
`core/helper` and the XPC listeners. It also runs the firewall and records the network history.

## Contents

| Path | What it does |
|---|---|
| `core/cmd/preen-helper/main.go` | Start checks, wiring, the listeners, firewall refresh and shutdown |
| `core/cmd/preen-helper/person.go` | Makes the person of a peer from its user id |
| `core/cmd/preen-helper/keeper.go` | Keeps learned addresses for the firewall |
| `core/cmd/preen-helper/citywatch.go` | Loads the city table again when its data file changes |
| `core/cmd/preen-helper/datainstall.go` | Makes the receiver of new data files, and makes the running parts use them |
| `*_test.go` | The tests |

## Use

The program is not for a shell. It does nothing unless launchd started it as root. Build it from the root of
the repository:

```sh
make helper
```

This writes `build/preen-helper` with its `Info.plist` and build number inside. `make app` puts it into
`Preen.app` with `app/Bundle/dev.koushamad.preen.helper.plist`, which names the three services.

## Dependencies

- Uses `core/helper`, `core/engine`, `core/root`, `core/firewall`, `core/datafile`, `core/geo`,
  `core/netmon`, `core/netview`, `core/records` and the `core/protect/` packages.
- Nothing imports it.

## Rules

- It runs only with process 1 as parent and user id 0.
- It closes new files to group and others, and empties its environment.
- It reads the team id from its own signature. Without a valid one it exits, so no team id is in the sources.
- A build older than one that ran before answers only `hello`, and serves no monitor.
- A failure to serve the monitor does not end the program. The app is still served.
- The network filter is served only with a firewall, never by an older build, and its failure does not end the
  program either.
- Root's home holds the monitor's keep list and, beside it, `monitor-held.json` with the findings that wait for a
  choice. A home that cannot be found is logged; then neither is kept.
- A new data file is in use without a restart: the firewall is refreshed at once, and the firewall and the history
  share one city table that is mapped anew. An older build, or one without a log in root's home, takes no new data.
- Its sources start no command and read no environment. A test in `core/helper` checks this.

## Test

```sh
go -C core test ./cmd/preen-helper
go -C core test -tags preentest ./cmd/preen-helper
```

## Not finished

- The XPC listeners can only be proved with a helper installed by launchd.
- No real monitor or network filter has connected to it.
