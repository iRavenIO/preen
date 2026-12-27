# core/protect/ignore

The lists of findings the person chose to keep. An entry is the SHA-256 of a file and its path. Both must match,
so a changed file or a copy elsewhere is raised again.

A finding with no file or hash of its own is kept by a key in place of both. The check of agent files does this for
a cron line: `cron:` and the hash of the line, so a changed line is raised again. A list without keys is still read.

There are two lists in `~/Library/Application Support/Preen/`:

| List | Used by | Opened with |
|---|---|---|
| `protect-ignore.json` | The malware scan | `Open`, `OpenAt` |
| `agents-ignore.json` | The check of agent files | `OpenAgents`, `OpenAgentsAt` |

They are not shared: keeping a file from the malware scan says nothing about the instructions in it.

## Files

| File | What it does |
|---|---|
| `ignore.go` | The list file: read, check, add, replace, remove |
| `digest.go` | Entries as digests, for the request to the root helper |
| `home_release.go`, `home_test_tag.go` | Where the home is; only a test build can change it |

## Use

```go
st, err := ignore.OpenAgentsAt(home)
if err != nil {
	return err
}
err = st.Replace(ignore.Entry{SHA256: sum, Path: path}) // one hash per path
```

`Add` keeps every entry it is given. `Replace` also takes off the other entries of the same path.

## Depends on

`core/paths`. Used by `core/serve`, `core/cmd/preen` and the Protection packages.

## Rules

- The file has mode 0600 and is written whole, then renamed into place.
- No link is followed. A list that is a link, or in a folder others can change, is not used.
- A damaged or too large list is an error, never an empty list.
- At most 20000 entries and 4 MiB.

## Test

```sh
go -C core test -count=1 ./protect/ignore/
```

## Not finished

- Two programs that write one list at the same time can lose one of the changes.
