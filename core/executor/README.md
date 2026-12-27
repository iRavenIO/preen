# executor

`core/executor` runs a plan of `core/plan`. It is the code that removes things. It looks at each item again right
before it removes it, and every doubt ends the item as skipped or failed.

## Files

| File | What is in it |
|---|---|
| `executor.go` | `Executor`, `Run`, `Result`, `Summary`, the checks and the removal of an item |
| `files.go` | The last look at a Files item, the open files, the copy of equal files that stays |
| `similar.go` | The kept picture of a group of similar photos |
| `plugin.go` | A plug-in: the whole folder to the Trash |
| `browser.go` | Sets of files: browser data and recent items |
| `command.go` | Items removed by a tool's command |
| `ownerquit.go` | Quitting running owners and opening them again |
| `uninstall.go`, `uninstall_system.go` | Jobs and permissions of an app, and the system calls for them |
| `root.go`, `rootapps.go`, `rootside.go` | The root engine's runs, and the person's side of them |

## How to use

`New(Deps)` gives an `Executor`. `Run(ctx, plan, dryRun, emit)` reports one `Result` per item and returns a
`Summary`. A dry run makes the checks and removes nothing. From a terminal:

```sh
go -C core run ./cmd/preen clean
```

## Rules, and why

- A delete goes only through the handle of the parent folder, with no link followed, so that a changed path cannot
  send it elsewhere. A move to the Trash is made by path, because the system offers no other way: the parent folder
  and the item are checked again right before it, and the moved object right after it. A command item is removed by
  its own tool.
- Before a folder is deleted permanently it is measured again. When it now takes more room on disk or holds more
  bytes than at the scan, when an entry is newer than the newest one the scan saw, or when it cannot be measured in
  full, it is not deleted: it goes to the Trash with every check of that way, as `changed-to-trash`, and counts as
  trashed, not as freed. A move that fails leaves it in place. The parts of an app whose bundle went to the Trash
  this way go there too. An app bundle is compared by size only, because the scan keeps no newest time for it.
  Not seen: a change that neither grows the folder nor leaves a newer time (a time set back by hand), a change in a
  bundle that does not make it larger, a change made after this look, and a change to an item that is one file.
- A Files item goes only to the Trash. A failed move to the Trash never becomes a delete.
- A copy of equal files moves only while a copy that stays is still as it was hashed.
- A picture of similar photos moves only while a kept picture of its group is still there: a local regular file
  with the scanned device, inode, size, modification time and change time. It is asked before every removal. When
  none is left, nothing more of that group is removed (`no-kept-picture`); other groups go on.
- The picture to remove must have its scanned change time too.
- Its Live Photo film and the other file of its shot are not touched.

## A set of files

`browser.go` moves the history or cookies of one profile, or lists of recent items, to the Trash, never as root and
never as a delete.

Recent items have no owner and no look for a program that holds a file. When a list moved in a real run,
`Deps.EndListService` is called once, after all items. When it fails or is not set, `Summary.Note` says "Log out and
in again to see the change."

For browser data:

- No owner of the item runs, the profile folder is the scanned one (device and inode), and the set is read again. The
  sizes, times and inodes of the scan are not compared, because a browser writes these files when it quits.
- No program may hold a file of the set. It looks for up to 5 seconds, and refuses when it cannot look. When
  `com.apple.Safari.History` is the holder, the words say to log out and in, then clean.
- Files move in the order of the set, each only if it is still the one just read. The owners are asked again before
  every file. The first failure stops the set, and the result names what moved and what did not.
- A file that changed on its way is in the Trash. The detail names it as "changed on the way and is in the Trash",
  never among the files that stayed. The result and a `failed` line of the log hold its place.
- When macOS does not let Preen look into the Trash, the item is `trashed` with the reason `unverified`.
- The operations log has one `trashed` line for each moved file, with its place in the Trash. A set that moved whole
  and was checked has no line of its own. Any other set has one more line with the outcome, without a place or a size.

`plugin.go` moves a plug-in folder as a whole, never as root and never by another way than the Trash. The ignore list,
`paths.CheckPlugin` and the identity are checked again, the identity once more right before the move. Nothing inside is
followed and no program is quit. When the move fails, nothing is deleted.

A plug-in in `/Library` is run by the root executor (`rootPlugin` in `root.go`): it asks the root mover for the whole
folder, into the person's Trash.

## Test

The removal tests need the `preentest` tag and use a temporary home and Trash.

```sh
go -C core test -count=1 -tags preentest ./executor/...
```

## Depends on it

`core/engine`, `core/serve`, `core/helper` and `core/cmd/preen`.
