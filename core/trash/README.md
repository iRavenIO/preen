# core/trash

Moves one item to the Trash. The engine, the startup list, the agent check and the updates use it instead of
deleting. `core/trash/recycle` holds the second way, for app bundles.

## Files

| File | What it does |
|---|---|
| `trash.go` | The interfaces `Mover` and `Recycler`, and the errors of a recycle |
| `trash_release.go` | `Default`: the move through `NSFileManager`, so Finder can "Put Back" |
| `trash_test_tag.go` | The stand-ins of a test build (tag `preentest`) |
| `trash_test.go`, `release_test.go` | Tests |

## How to use it

```go
to, err := trash.Default().Move("/Users/someone/Library/Caches/x")
```

`Mover.Move(absPath string) (trashedTo string, err error)`. On an error the item is normally still where it was; the mover does not
check it, so the caller looks before it says so. `trashedTo` is empty when the system gave no place; the item has
moved then.

## Rules

| Rule | Why | Test |
|---|---|---|
| The path must be absolute and clean, with no NUL | The system must get the item that was checked | `TestRefusesRootItselfAndRelativeAndTrash` (stand-in), `TestReleaseMoverRefusesPathsThatAreNotClean`, `TestReleaseRecyclerRefusesPathsThatAreNotClean` |
| A link is moved as a link | Its target must stay | `TestLinkMovedAsLink` |
| This package deletes nothing. A failed move is an error | A failed move to Trash never becomes a delete | `TestFailedTrashMoveLeavesItemAndNeverDeletes` in `core/executor` |
| A test build moves only inside a fake home and a fake system root, and only when a fake home is set | A test must never reach the real Trash or `/Applications` | `TestRefusesWithoutTestRoot`, `TestRefusesOutsideRoot`, `TestRefusesLinkLeadingOutside` |
| A release build uses the system | The stand-in must not ship | `TestReleaseUsesTheSystem` |

The release mover does no check of what the path may be. The caller checks the path and the identity of the
item before the move, and looks at the result after it.

## Depends on

`core/paths`, in a test build for the fake roots. It links Foundation. Used by `agentcheck/act`, `engine`,
`executor`, `serve`, `startup`, `updates` and `trash/recycle`.

## Test

```sh
go -C core test -tags preentest ./trash
go -C core test ./trash
```

The first command runs the move tests. The plain run holds only the tests of `release_test.go`, which ask the system to
move nothing. Neither one touches the real Trash.

## Not finished

The real move has no automated test.
