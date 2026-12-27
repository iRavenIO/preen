# core/apps

The index of installed apps: which bundles are in the app folders, their bundle ids, the bundles they hold, and
whether the index can be trusted to be complete. It also ties files in the home to an app and finds what gone
apps left behind. It only reads.

## Files

| File | What it does |
|---|---|
| `apps.go`, `read.go`, `roots.go` | `Build` and the `Index`; the folders read |
| `bundle.go`, `container.go` | `Info.plist`, launchd property lists, container metadata |
| `match.go` | `Match`: which entry belongs to which app, and leftovers |
| `inspect.go` | `InspectBundle`: the checks made again before a bundle moves |
| `macos.go`, `macoshandle.go`, `macos_release.go` | Which apps macOS keeps |
| `subject.go` | The index for a person, built by an engine that runs as root |
| `known.go`, `unused.go` | Launch Services lookup; apps unused for six months |
| `roots_release.go`, `seams_release.go`, `acl_release.go` | The real calls |
| `roots_test_tag.go`, `macos_test_tag.go`, `seams_test_tag.go`, `acl_test_tag.go` | Stand-ins of a test build |
| `*_test.go` | Tests |

## How to use it

```go
ix, err := apps.Build(context.Background())
if err != nil {
	return err
}
for _, a := range ix.ByID("com.example.app") {
	fmt.Println(a.Offered())
}
```

The folders are `/Applications`, `/Applications/Utilities`, `~/Applications` and the two under
`/System/Applications`.

## Rules

| Rule | Why | Test |
|---|---|---|
| No link is followed, except a link to an app in an app folder: that app is read for its id and never offered | A link could lead anywhere | `TestReadContainerIDLinks`, `TestLinkedAppIsReadForItsIDAndNeverOffered` |
| If a root, bundle, process list or Launch Services could not be read, `Complete()` is false | An app that was missed would look gone | `TestWrapperWithUnusablePlistMakesIndexIncomplete` |
| With an incomplete index there are no leftovers | Data of an installed app must not be offered | `TestIncompleteIndexNoLeftovers` |
| An app is offered only when offerable, not Apple's, not kept by macOS and not reached through a link | See `App.Offered` | `TestOfferedIsOfferableAndNotSystemAndNotLinked` |
| A test build reads only below the fake roots | A test must not read the real Mac | `TestLinkOutsideTheFakeRootsIsNotRead`; `TestReleaseRootsAreFixed` holds the release side |

`UnusedMonths` is 6. An app with no known date of last use does not count as unused.

## Depends on

`catalogue`, `fsx`, `paths` and `procs`. Used by `engine`, `executor`, `memory`, `overview`, `perms`, `plan`,
`protect`, `root`, `scanner`, `startup` and `updates`.

## Test

```sh
go -C core test -tags preentest ./apps
go -C core test ./apps
```

Most tests need the tag. The plain run holds the plist readers and the release guards.

## Not finished

An app on a disk that is not connected can look gone, and its files can be listed as left behind.
