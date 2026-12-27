# core/fsx

The file layer of the engine. It opens, lists, measures and removes files through folder handles, and never
follows a symbolic link. A link planted below a rule's folder can then not lead the engine somewhere else.

## Files

| File | What it does |
|---|---|
| `fsx.go` | `Dir`, `OpenRoot`, `OpenDir`, `Lstat`, `Identity`, `Names`, `Path` |
| `list.go` | `List` with the type of each entry, `OpenFile` |
| `bulk.go` | Reads a folder with `getattrlistbulk` |
| `detail.go` | `ListDetail`: flags, date added, private size, clone id |
| `added.go` | `AddedTime` of one entry |
| `measure.go` | `Measure`: the size of an item on disk and nominal |
| `removable.go` | `CheckRemovable`: can the person remove every entry, without changing anything |
| `remove.go` | `RemoveItem`: the permanent removal |
| `search.go` | `SearchDir`: a handle that may search a folder and not read it |
| `policy.go` | `ApplyProcessPolicies`: no download of cloud files, no access time updates |
| `policy_test_tag.go` | Recorders for the policy calls, in a test build only |
| `*_test.go` | Tests |

## How to use it

```go
d, err := fsx.OpenRoot("/private/tmp/demo") // an absolute path with no link in it
if err != nil {
	return err
}
defer d.Close()
u, err := d.Measure(context.Background(), "item", nil)
```

On macOS `/tmp` is a link and is refused, so give the resolved path.

To remove, pass the identity that the scan recorded:

```go
stats, err := d.RemoveItem(ctx, "item", want, refuse)
```

## Rules

| Rule | Why | Test |
|---|---|---|
| A link in any part of a root path, or at an opened name, is refused (`ErrLink`) | A link could lead anywhere | `TestOpenRootRefusesLinks`, `TestOpenDirRefusesLinksAndBadNames` |
| A name is one plain component (`ErrName`) | A name must not climb out of the folder | `TestRemoveItemRejectsBadNames` |
| A link is measured and removed as a link | Its target is not part of the item | `TestLinkInsideCountsAsLink`, `TestRemoveItemLinkInsideRemovedAsLink`, `TestRemoveItemItselfALink` |
| `RemoveItem` removes only the object with the wanted identity: device, inode, type, birth time (`ErrChanged`) | The name may lead elsewhere since the scan | `TestRemoveItemReplacedByDifferentFile`, `TestRemoveItemSameInodeNewBirthIsChanged`, `TestRemoveItemSwappedForLinkAfterCheck` |
| A folder swapped during the walk is not entered | The check must hold below the top too | `TestRemoveItemMiddleFolderSwappedForLink`, `TestRemoveItemMiddleFolderSwappedForOtherFolder` |
| Nothing on another device is removed | A mount inside an item is someone else's data | `TestRemoveItemEntryOnAnotherDeviceIsLeft` |
| A name that `refuse` rejects stays, and the result says so (`ErrIncomplete`) | Protected names survive inside an item | `TestRemoveItemRefusedEntryLeft`, `TestRemoveItemRefusedTopName` |
| A removal that started is not cancelled | A half removed item is worse | `TestRemoveItemIgnoresCancelledContext` |
| `CheckRemovable` says no for flags, ACLs, folders of another user, another device, more than 1,000,000 entries | A part that cannot go means none of it goes | the `TestCheckRemovable*` tests |

Gaps that the system leaves open (see `remove.go`):

- A file renamed into place after its identity check is unlinked under that name.
- A folder renamed out of the item during the walk is still emptied through its open handle.
- The last removal of a folder takes whatever empty folder has that name.

## Depends on

`golang.org/x/sys/unix` and no package of this module. Used by `agentcheck`, `agentlog`, `apps`, `dupes`, `engine`,
`executor`, `extensions`, `memory`, `perms`, `plan`, `protect`, `scanner`, `serve`, `sizes`, `startup`,
`updates` and `vitals`.

## Test

```sh
go -C core test ./fsx
go -C core test -tags preentest ./fsx
```

The tests write only in temporary folders. Two also look at the real system without changing it:
`TestOtherDeviceIsSkipped` at `/dev`, and `TestRealProtectedSystemOpensForSearch` at a protected folder. The
second runs only without the tag; every other test runs both ways.

## Not finished

A cloud-only folder is not opened and counts as partial. A real second device and a real cloud-only file
have not been tried.
