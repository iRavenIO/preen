# plan

`core/plan` turns a selection of scanned items into a plan: what the engine is willing to remove, how, and what it
refuses, each with a reason. It removes nothing. `core/executor` runs the plan.

## Files

| File | What is in it |
|---|---|
| `plan.go` | `Request`, `Plan`, `Planner`, `Make`, the per-item checks, plan expiry and single use |
| `select.go` | `Selection`: what a command line or window selector picks |
| `filesnode.go` | The second look at a folder-size item; refuses a permanent delete of one |
| `files.go` | Rules of the Files module: count, recent change, open files, copies of equal files |
| `similar.go` | The plan of similar photos: groups with pictures to keep and to remove |
| `permanent.go` | Which items may be deleted permanently |
| `plugin.go` | Plug-ins: whole folders, Trash only |
| `browser.go` | Items that are sets of files: browser data and recent items |
| `apps.go`, `bundle.go`, `system.go` | App parts, app bundles, system files |
| `command.go`, `sources.go` | Items removed by a tool's command, and the cleanup sources |
| `quit.go`, `ownerquit.go`, `settings.go` | Quitting apps and owners, permissions and settings of an app |
| `scope.go`, `ignore.go` | The module scope of a plan and the ignore list |
| `rootplan.go`, `personroot.go` | The plan of the root engine, and the person's side of it |
| `cmdtest` | Helpers for tests of command items |
| `testdata` | A recorded plan |

## How to use

`New(Deps)` gives a `Planner`. `Make(Request)` checks the items of a finished scan session and returns a `Plan`.
`Take(id)` hands the plan out once, within the age limit of a scan. Ages are taken
from the wall clock, so the time the Mac sleeps counts; an expired plan stays expired. From a terminal, a dry run makes a plan and
removes nothing:

```sh
go -C core run ./cmd/preen clean
```

## Sets of files

`browser.go` takes the history or the cookies of one browser profile, and the lists of recent items: items that
are sets of files. It stands before every other check.

- Never as root. Always to the Trash, also with `delete-permanently`, and only with a yes for that item.
- An item with members that is not of the groups `browser-history`, `browser-cookies` or `recent-items`, or that names
  a file outside the tables of `core/paths` (`browser.go`, `recent.go`), is refused.
- A running browser is refused unless `QuitOwners` names it. A blocked item (hot journal, Firefox history) is refused
  with its own words.
- `Accepted.Notes` are the sentences the confirmation states. A history set also has the item's own note there.

`plugin.go` takes a plug-in . It goes to the Trash, also under a permanent choice, needs its own yes
and is refused when the person's engine runs as root. A plug-in in `/Library` is planned by the root engine only
(`checkRootPlugin`); the dry run of the root mover makes the checks of the file system. The ignore list, the path (`paths.CheckPlugin`) and the identity are
looked at again. The plan states "An app that has this plug-in open uses it until it is quit." and "The Trash keeps it
until you empty it.". For an audio driver (`HAL`) it also states "Sound may stop until you log out and in again."
(`PluginNotes`).

## Old photo libraries

An item blocked as `old-library` is refused with the words of the scan, for the Trash and for a permanent delete.
The path rules refuse a library and everything inside it also when the mark is missing.

## Similar photos

`Request.Similar` holds groups of item ids, `keep` and `remove`, of a scan that listed pictures. The whole request
is refused when a group has no picture to keep or to remove, an id is unknown, is not a picture, or stands twice,
two pictures of a group are of one shot, there are more than 1000 groups or 20000 ids, or the request holds any other
selection. Each picture to remove passes the checks of a file item, goes only to the Trash, and carries the kept
pictures of its group (at most 32) for the executor. A picture named as an ordinary item is refused. The command
line has no such plan.

A plan is made from a scan that ended at most 15 minutes ago (`ScanTTL`). A plan of similar photos from a scan that
listed pictures accepts 2 hours (`SimilarScanTTL`), because comparing thousands of pictures and choosing takes
longer, and both sides of a group are checked again before each move. Every other request on that session keeps 15
minutes. The plan itself still has to run within 15 minutes.

## Rules, and why

- Every doubt refuses the item. A refused item costs nothing; a wrong removal can cost data.
- A path never comes from a client. A request names item ids of a scan.
- A plan expires and runs once, so that it is not run against a Mac that has changed.
- Files items, pictures included, are never deleted permanently: they are the person's own.

## Test

```sh
go -C core test -count=1 ./plan/...
go -C core test -count=1 -tags preentest ./plan/...
```

## Depends on it

`core/engine`, `core/serve`, `core/executor`, `core/helper` and `core/cmd/preen`.

## Not finished

No open point.
