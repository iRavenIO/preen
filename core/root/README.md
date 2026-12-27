# core/root

The part of the engine that does work which needs an administrator. It does something only when the engine runs
as root, and only one of a fixed list of typed actions. It never runs a command or takes a path that a client
made up. `core/engine` (`RootEngine`) calls it for the command line run with `sudo` and for the root helper.

## Contents

| Files | What they do |
|---|---|
| `root.go`, `person.go`, `export.go`, `ids.go` | The actions and their gate, the person acted for, names for other packages, checks of ids |
| `handle.go`, `walk.go`, `mover.go`, `build.go`, `acl.go`, `sysfile.go` | Folder handles, the walk of an item, the move into the person's Trash, the copy, access lists, the allowed folders of `/Library` |
| `moves.go`, `restore.go`, `finish.go` | What root moved, putting it back, finishing a move that stopped |
| `plugin.go` | The checks of a plug-in of `/Library`: one folder of root or the person, not Apple's |
| `uninstall.go`, `evidence.go` | The root part of an uninstall, and the evidence that an app is gone |
| `daemon.go`, `switch.go`, `startupchange.go`, `startuprows.go` | Daemons and the startup items of the system folders |
| `btmreset.go` | The reset of the list of background items, and the check that a tool is on the sealed system volume |
| `wifi.go`, `maintain.go` | Forgetting Wi-Fi networks; the DNS cache, Spotlight and local snapshots |
| `pfctl.go`, `scutil.go` | The fixed runs of `pfctl` for the firewall and of `scutil` |
| `runner.go`, `launchctl_release.go` | The run of `launchctl` and `sfltool` |
| `*_release.go`, `*_test_tag.go` | What a release build does, and the stand-ins of a test build |
| `*_test.go` | The tests |

## Use

```go
p, err := root.FromPeer(uid)
res, err := root.MaintenanceFor(ctx, store, p, maintain.TaskDNS)
```

`res.State` says what became of the action, and `store` holds a line written before it and one after it.

## Depends on

`core/apps`, `core/catalogue`, `core/codesig`, `core/launchd`, `core/maintain`, `core/memory`, `core/owner`,
`core/paths`, `core/procs`, `core/progpath`, `core/records`, `core/startup`, `core/wifi` and
`golang.org/x/sys/unix`. Used by `core/engine`, `core/helper`, `core/serve`, `core/plan`, `core/executor`,
`core/scanner`, `core/sharedlist` and `core/cmd`.

## The Trash

Root moves into the person's Trash and never renames anything out of it: the folder is the person's, so its names
prove nothing. When the name in the Trash does not lead to the checked item after a move, nothing is given, nothing is
put back, and the move fails and says where to look.

## Rules

`release_test.go` reads the source and fails when a rule is broken.

- Every import is on a list. `core/owner`, `core/procs`, `core/wifi` and `core/maintain` may each be imported
  only by the files the test names, because they run programs.
- Calls that open, rename, remove or give away a file are kept to the files the test names, so that they can be
  read in one place.
- A release build has no setter and reads nothing that moves where a path resolves.
- Each action writes its line before it acts. When the line cannot be written, nothing is done.
- `sfltool`, the Wi-Fi tools and the maintenance tools are checked to be on the sealed volume before they run.

## Plug-ins

A `MoveRequest` with `Plugin` set moves one plug-in folder of `/Library`. The path is checked by
`paths.RootChecker.CheckPlugin`, not by the lists of places, and `ExpectedOwners` is not asked: the owner is root or
the person. No folder on the way may be writable by everybody. Apple's is refused: an Apple signature, or an
identifier under `com.apple.` unless a valid Developer ID names another signer. A plug-in of anybody else is taken
whatever its signature. Everything else is the ordinary move, with
its refusals of set-id files, flags, hard links, other devices and other accounts. The record keeps `plugin`, so that
Restore checks the old place by the same rules.

## Test

Run from the root of the repository. No test changes the Mac.

```sh
go -C core test ./root
go -C core test -tags preentest ./root
```

The first runs the source rules and a read of the account's own groups. The second runs everything else.

## Not finished

- The maintenance tasks have not been run as root on a real Mac.
