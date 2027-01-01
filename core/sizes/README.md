# core/sizes

Walks one folder once and builds a tree of sizes on disk, for the view of what fills a disk.

## Files

| File | What it does |
|---|---|
| `sizes.go` | `Walk`, `Node`, `Options`, the seams `Source` and `Folder` |
| `source.go` | `NewSource`: the real file system |
| `seams_test_tag.go` | A seam for tests, in test builds only |
| `*_test.go` | Tests |

## How to use it

```go
res, err := sizes.Walk(ctx, sizes.NewSource("/private/tmp", nil), sizes.Options{}, nil)
```

The path must be absolute, with no link in it.

## Rules

| Rule | Why | Test |
|---|---|---|
| It removes nothing, reads no content and writes nothing | It only measures | no single test |
| Links are not followed | A link's target is elsewhere | `TestSymlinkNotFollowed`, `TestRealRootLinkRefused` |
| Everything below on the same volume is counted; another volume is a partial leaf of 0 bytes. Hidden files, `~/Library` and packages are included | The sizes must add up | `TestHiddenAndLibraryCounted`, `TestPackageIsALeaf` |
| Up to 8 folders are read at the same time, never more than the Mac has processors. The result is the same as with one reader | A large home takes minutes | `TestEightReadersGiveTheResultOfOne`, `TestAtMostEightFoldersAreReadAtOnce` |
| A file with several hard links belongs to its first name in the order of the listings, whichever reader comes first. Its size is added when every folder was read | The same folder gives the same answer each time | `TestAHardLinkBelongsToItsFirstName` |
| A hard link counts once; a cloud-only file counts as cloud | They do not fill the disk twice | `TestHardLinkCountedOnce`, `TestDatalessGoesToCloud` |

The tree holds at most 250,000 nodes; past that `Capped` is set. Small children are folded into one `smaller`
node. A node also carries `Holds`, the marks of what is below it that keep it out of the Trash (protected
name, sync folder, app library, virtual machine, other volume, cloud only), and `Newest`, the latest change
below it (`TestHoldsIsCarriedUp`); a `smaller` node carries them for the children it stands for
(`TestTheSmallerNodeCarriesTheMarksAndTheDate`). A cancelled walk returns no result and leaves no reader behind (`TestACancelEndsEveryReader`). `progress` is called at most every 250 ms.

## Depends on

`fsx`, `paths` and `pkgdir`. Used by `cmd/preen`, `serve` and `scanner`.

## Test

```sh
go -C core test ./sizes
```

## Not finished

Cloud-only folders are partial leaves; a second device and a real cloud-only file were
not tried.
