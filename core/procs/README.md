# core/procs

Reads the running processes. It signals and changes nothing.

## Files

| File | What it does |
|---|---|
| `procs.go` | `Snapshot` of the processes of a user with their program paths, and which app owns them |
| `openfiles.go` | Which process has a file open |
| `table.go` | `Table` of the processes of the current user, and `Args`, `Folder` and `Path` of one of them |
| `version.go` | `Version` (start, user, pid version and unique numbers of a process), `TableAll` and `ExeOf`, for any user |
| `look.go` | `Look`: one process as it is now (user, start time, path), read before a signal |

## Use

```go
snap, err := procs.Snapshot()
info, err := procs.Look(pid, true)
rows, err := procs.Table()                          // one answer of the system, no paths
prog, err := procs.Args(rows[0].PID, rows[0].Start) // never the environment
```

## Rules of table.go

- A `Row` also says whether the process is frozen (`Stopped`), its process group (`PGID`), the foreground group of
  its terminal (`TPGID`) and whether it has one (`TTY`). They come from the same answer of the system.

- Only processes whose real and effective user are ours. It works without root.
- `Args`, `Folder` and `Path` take the start time and check it before and after the read. A number that another
  process now holds gives an error.
- The answer of macOS behind `Args` also holds the environment, which holds keys. The reader stops after `argc`
  strings, copies out only those, and wipes the whole buffer before it returns, also after an error.
- The place of the first argument is computed from the length of the path. Skipping zeros would take an
  environment entry for an argument when the first argument is empty.
- The buffer is as large as the largest argument area. Into a smaller one macOS copies the end of the area,
  which is environment only.
- At most 64 KiB of arguments are kept; `Cut` says when more were there.
- Two empty strings in a row end the reading: a program that wrote a shorter title over its area leaves them.
  A real list with two empty arguments in a row is therefore cut.

Not solved: a program can write over its own area so that it holds fewer strings than `argc` and no zeros
after them. Then entries of its environment are among the strings, and nothing outside the program can see
this. They have the form `NAME=value`; `core/agentlog/seen` masks those with a secret name. A secret under
another name, or a part of an entry, can stay visible.

`Parent(pid)` reads the parent and start of a process of any user, to walk a chain through processes of root.

## Rules of version.go

- The start time is read before and after, so that all of an answer belongs to one process.
- An exec gives a process a new pid version; number and start stay. A fork gives the child its own. So a process is
  followed by number and start, and its version is read again.
- The unique number of the parent stays when the parent ends.

## Depends on and is used by

Uses the system calls of macOS. Used by `core/engine`, `core/agentlog/seen`, `core/protect/act`, `core/sharedlist` and others.

## Test

```sh
go -C core test -tags preentest ./procs/
```
