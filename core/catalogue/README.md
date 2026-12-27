# core/catalogue

The rules that say which places a module may touch, and the checks made when they are loaded, so that no rule can
reach a protected path.

## Contents

| Path | What it does |
|---|---|
| `catalogue.go`, `default.go` | Load and check the entries; the built-in set |
| `entries/` | The rules as YAML. `modules.yaml` names the modules and their groups |
| `pattern.go`, `found.go`, `root.go`, `source.go` | Kinds of places: patterns, build folders, root places, sources |
| `apps.go`, `claim.go` | App places; which module owns a path |
| `command.go`, `tools.go` | Items that a tool removes |
| `describe.go`, `filekinds.go` | Words for a module or group; the kind of a file by its name |
| `ready_test_tag.go` | A seam for tests |
| `cattest/`, `testdata/` | Help and data for tests |

## Use

```go
c, err := catalogue.Default()
title := c.GroupTitle("similar-photos") // "Similar photos"
```

A new group is one entry under `groups` in `entries/modules.yaml`, with `id`, `title` and `module`.

A module with `ready: false` is not offered to the window. With `command_line: true` as well, the command line scans
it, `all` included. No module of the built-in list uses that now.

`extensions` and `privacy` are ready: the window offers them, and no Overview scans or counts them. The entry of
`extensions`, in `entries/extensions.yaml`, names the source `plug-ins` and is `never-auto`. A second entry,
`extensions.system-plug-ins`, has the same source and scope root, with no paths and `expected_owners: [any]`. It is the
only source an entry of scope root may name. The entries of `privacy`, in `entries/privacy.yaml`, name a source and are `never-auto`: browser history, browser cookies and recent items.

## Dependencies

Uses `core/paths`. Used by `core/scanner`, `core/plan`, `core/engine` and others.

## Rules

- A pattern that could match a protected path or a Photos library is refused at load.
- An entry that fails a check stops the load.

## Test

```sh
go -C core test -count=1 ./catalogue
```
