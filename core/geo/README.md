# core/geo

Reads the tables that place an address on the world map: country by IP address, city by IP address, the map and
the country shapes. It can also build two of them from their sources.

## Files

| File | What it does |
|---|---|
| `geoip.go`, `prefixes.go` | `ParseGeoIP`, `Lookup`, `Local`, ranges of a country |
| `city.go`, `citybuild.go`, `fold.go` | The city table: parse, look up, search, build |
| `geomap.go` | `ParseGeoMap`: the world map |
| `shapes.go` | `ParseShapes`, `BuildShapes`: country outlines |
| `*_test.go` | Tests |

## How to use it

```go
table, err := geo.ParseGeoIP(body)
if err != nil {
	return err
}
code, ok := table.Lookup(netip.MustParseAddr("203.0.113.7"))
```

`body` is the content of a signed data file (see `core/datafile`).

## Rules

- Every length and offset is checked, although the file is signed. A damaged table must never crash Preen.
- Each kind has a size cap: 64 MiB (country), 128 MiB (city), 8 MiB (map), 4 MiB (shapes).
- Loopback, private, link-local, multicast and reserved addresses have no country
  (`TestLookupLocalAddressesHaveNoCountry`).

## Depends on

The standard library. Used by `cmd/preen-data`, `cmd/preen-helper`, `datafile`, `firewall`, `netview` and
`serve`.

## Test

```sh
go -C core test ./geo
```

## Not finished

The city index in the root helper is not measured with the real table.
