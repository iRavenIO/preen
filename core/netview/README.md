# core/netview

The list of network connections, one row per connection: app, address, country, city, port, service, protocol
and direction. It also turns connections into the records of the network history. `preen net` and `preen serve`
share it.

## Files

| File | What it does |
|---|---|
| `netview.go` | `Take`, `TakeAll`, `Geo`, `Row`, `Report` |
| `flows.go` | `Flows`, `ToFlows`: input of `core/nethist` |
| `history.go` | The wire forms of the live view and the history |
| `*_test.go` | Tests |

## How to use it

```go
report, err := netview.Take(ctx, netview.DefaultSource(), netview.LoadGeo(version))
```

`Take` reads the processes of the person only. `TakeAll` reads all and is the view of the root helper.

## Rules

| Rule | Why | Test |
|---|---|---|
| It only reads | A look must change nothing | no single test |
| `Take` shows only the person's own processes | Other users' connections are not theirs to see | `TestTakeUsesOnlyOwnUID` |
| Without data files, countries are left out and a line says so | A guess would be wrong | `TestTakeNotesWithAndWithoutGeo` |
| The licence line of DB-IP goes with the country data | CC BY 4.0 asks for it | `LicenceLine` in `netview.go` |

## Depends on

`datafile`, `geo`, `memory`, `nethist` and `netmon`. Used by `cmd/preen`, `cmd/preen-helper`, `engine`,
`helper` and `serve`.

## Test

```sh
go -C core test ./netview
```

## Not finished



## App paths

A `net_snapshot` row has `app_path`: the outermost `.app` bundle of the process, absolute, at most 1024
bytes, only when it is there. The window shows its icon and does nothing else with it. It is never guessed
from a name. The history keeps a path too, but not one under a home folder that is not the person's; the
root helper has no person at record time, so it keeps no path under any home. `net_live` events name their
app (`app`, `name`), so that a place on the map names every app.
