# core/trash/recycle

Asks macOS to recycle an app bundle, the way dragging it to the Trash does. For an app the person cannot move
alone, macOS shows its own password dialog. Preen never sees the password. It sits beside `core/trash`, in its
own package, because it links AppKit.

## Files

| File | What it does |
|---|---|
| `recycle_release.go` | `Default`: the call of `NSWorkspace recycleURLs` |
| `recycle_test_tag.go` | `Default` of a test build: the stand-in of `core/trash` |
| `release_test.go` | Tests of the release build |

## How to use it

```go
to, err := recycle.Default().Recycle("/Applications/Example.app")
```

`Recycle(absPath string) (trashedTo string, err error)` waits up to 120 seconds for the answer.

| Error | Meaning |
|---|---|
| `trash.ErrRecycleTimeout` | No answer in time. The item may or may not have moved: the caller looks |
| `trash.ErrRecycleNoPlace` | Answered without a place in the Trash. The item may have moved: the caller looks |
| `trash.ErrRecycleRoot` | The caller runs as root |
| any other | The message of the system, a refusal or a cancelled dialog included |

## Rules

| Rule | Why | Test |
|---|---|---|
| A real or effective user id of 0 is refused | An app is never moved by root | `TestReleaseRecyclerRefusesRoot` |
| The path must be clean and pass `paths.CheckBundle` | Only an app bundle goes this way | `TestReleaseRecyclerRefusesPathsThatAreNotClean` |
| It never tries another way after a failure | A failed move never becomes a delete | `TestRecycleFailAndTimeoutMoveNothing` in `core/trash` (stand-in) |
| Packages of the root engine must not import it | A root process links no AppKit | `TestRootPackagesLinkNoAppKit` in `core/linkcheck` |

The system is given the path as it is. No link is resolved, so a link is recycled as a link.

## Depends on

`core/trash` and `core/paths`, and AppKit. Only `core/cmd/preen` imports it.

## Test

```sh
go -C core test ./trash/recycle
```

With `-tags preentest` the package has no test of its own. The stand-in is tested in `core/trash`:

```sh
go -C core test -tags preentest ./trash
```

## Not finished

The real recycle and its password dialog have no automated test.
