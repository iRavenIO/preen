# dataindex

Reads and writes `index.json`, the list of the newer data files on the server. There is no network in it. See [Data packages](../../docs/how-preen-is-built.md#6-data-packages).

| File | What it does |
|---|---|
| `index.go` | `Parse`, `Encode`, `Newer` and `PlainName` |

## Use

```go
ix, err := dataindex.Parse(raw)
for _, e := range dataindex.Newer(ix, map[string]int64{"malware": 202612240000}) {
	// e.Kind, e.Version, e.File, e.Size
}
```

## Rules

- At most 64 KiB, format 1.
- A field this build does not know is left out, at the top and in an entry.
- A format other than 1, a missing field, a key twice, a kind twice, a version below 1, a file name with a path and a size out of range refuse the whole index.
- A kind this build does not know is left out. The others are kept.
- The index is not signed. Each file it names is checked by `core/datafile`.

It depends on `core/datafile` for the known kinds. `core/cmd/preen-data` writes the index with it; `core/serve` uses `PlainName`.

## Test

```sh
cd core && go test ./dataindex/
```
