# core/cmd

The programs built from the Go code. Each directory is one `main` package.

## Contents

| Path | What it does |
|---|---|
| `core/cmd/preen/` | The command line, and `preen serve` for the window |
| `core/cmd/preen-helper/` | The root helper that launchd runs |
| `core/cmd/preen-data/` | Builds and verifies Preen's signed data files |

## Use

Run these from the root of the repository.

```sh
go -C core run ./cmd/preen help
go -C core run ./cmd/preen version
go -C core run ./cmd/preen-data verify ../data/built/malware.pdat --kind malware
make build
```

`preen` offers `scan`, `clean` and `overview` for cleaning; `protect`, `startup`, `permissions`, `memory`,
`net` and `firewall` for single areas; and `sudo preen root` for administrator work. `preen help` lists all.
`clean` is a dry run unless `--apply` is given.

`preen-data build` signs a data file. It reads the signing seed from standard input only. The `make data`
target uses it and needs access to the project's secret store.

## Dependencies

- `preen` uses `core/engine`, `core/serve` and the packages behind them. It does not talk to the root helper.
- `preen-helper` uses `core/helper`, `core/engine` and `core/firewall`.
- `preen-data` uses `core/datafile`, `core/geo`, `core/agentcheck` and `core/dataindex`.
- The `Makefile` builds `preen` and `preen-helper` for both processor kinds and puts them into the app.

## Rules

- A clean, an uninstall, a reset and a firewall change are dry runs without `--apply`. The single commands of
  `sudo preen root` act at once unless `--dry-run` is given. Pausing, stopping or quitting asks first.
- Administrator work is one named action at a time.

## Test

```sh
go -C core test ./cmd/...
go -C core test -count=1 -tags preentest ./cmd/...
```

`./engine`, `./serve` and `./cmd/preen` write no test log (`testlog_test.go`), so Go keeps no result of them
and each tagged run is a real one. Go would otherwise read back millions of looked-up paths to key its cache.

## Not finished

- `preen firewall` does not show a person's own lists, because the command line does not read root's folders.
