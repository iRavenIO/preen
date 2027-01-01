# core/access

Answers two questions: does Preen have Full Disk Access, and can it read each folder that macOS keeps behind
it. `preen doctor` and `preen serve` both ask here, so they give the same answer.

## Files

| File | What it does |
|---|---|
| `access.go` | `Prober`, `Check`, `ProbeFDA`, `ProbeLocation`, the list `Locations` |
| `access_test.go`, `probe_test.go` | Tests |

## How to use it

```go
status := access.Real().Check()
fmt.Println(status.FullDiskAccess)
```

| Answer | Values |
|---|---|
| `FullDiskAccess` | `granted`, `denied`, `unknown` |
| Each location | `readable`, `not readable`, `not present` |

The locations are the Trash (`~/.Trash`), Mail downloads and iOS backups.

`ProbeFDA` tries the person's TCC database, then the folders of Safari, Mail, Messages and Cookies. One that opens means
`granted`; a refusal and none that opens means `denied`; none there means `unknown`.

## Rules

- A probe opens a folder or file and closes it at once. It reads no content. A folder is asked for one name.
- Every call that touches the machine sits in `Prober`, so a test never looks at the real one.
- A location whose path cannot be worked out counts as not readable
  (`TestCheckExpandFailureIsNotReadable`).

## Depends on

`core/paths`. Used by `cmd/preen` and `serve`.

## Test

```sh
go -C core test ./access
go -C core test -tags preentest ./access
```

`probe_test.go` needs the tag.

## Not finished

No open point.
