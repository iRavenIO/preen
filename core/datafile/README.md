# datafile

Reads and writes Preen's signed data files. A file is trusted only after its Ed25519 signature matches the public key built into Preen. Then its kind, its minimum Preen version and its content are checked.

It is used by the engine, the helper and `core/cmd/preen-data`. It uses `core/geo`, `core/agentcheck` and `core/paths`.

## Files

| File | What it does |
|---|---|
| `format.go` | The file format: encode, decode, signature and header |
| `store.go` | Loads the built-in file or a newer update, installs an update |
| `mapped.go` | Loads a large file by mapping it |
| `places.go` | Where the built-in file and the update folder are |
| `key.go` | The built-in public key |
| `errors.go` | The reasons a file is refused |
| `cleantext.go` | Removes control and hidden characters from list text |
| `malware.go`, `blocklist.go`, `geo.go`, `agentrules.go` | The kinds and their checks |
| `seam_release.go`, `seam_test_tag.go` | A test key, only in a build with the `preentest` tag |

## Kinds

`malware`, `agent-rules`, `geoip`, `geomap`, `geocity`, `geoshapes` and one `blocklist-<id>` per firewall list.

## Use

```go
data, version, err := datafile.LoadAgentRules(datafile.DefaultPlaces(datafile.AgentRulesKind, false), "0.3.0")
```

An update replaces the built-in file only when it is valid and newer.

## Test

```sh
cd core && go test ./datafile/
cd core && go test -tags preentest ./datafile/
```
