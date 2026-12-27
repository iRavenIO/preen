# core/paths

Decides which paths Preen may never remove, and which narrow places a special group may offer. It removes and
writes nothing. It only looks at names and at file identity. When it cannot tell, it refuses.

## Files

| File | What it does |
|---|---|
| `check.go` | `Checker`, `Verdict`, the reasons, the general check and the photo library endings |
| `protected.go`, `lists.go` | The protected lists, and `Protected` which returns copies of them |
| `channels.go` | The folders of other browser release channels, found by the form of their name |
| `allow.go` | The allowances of Mail attachments, Photos library caches and language folders |
| `browser.go` | The table of browser files (browser, profile, exact name) and `CheckBrowserData`. Passwords, bookmarks and every other name stay protected |
| `recent.go` | The names of the lists of recent items and `CheckRecentList`. The folder of the lists is protected, the favourites of the Finder sidebar with it |
| `plugin.go` | The table of plug-in folders below a Library and their suffixes, and `CheckPlugin`: a real folder, a direct child, no link |
| `rootplugin.go` | `RootChecker.CheckPlugin`: one plug-in in `/Library`, owned by root or the person, below folders that not everybody can write. It opens the plug-in folders for that kind of item only; they are no places of the allow-list |
| `bundle.go` | `CheckBundle`: app bundles outside the home |
| `preference.go`, `launchagent.go` | A preference file; a launch agent file of the person |
| `home.go`, `home_osusergo.go`, `system.go` | The home folder and the system root |
| `root_release.go`, `root_test_tag.go` | Where those two point: fixed in a release build, movable in a test build |
| `rootcheck.go`, `rootlists.go` | What the engine that runs as root may read and act on |

## How to use

```go
c, err := paths.NewChecker()
if err != nil {
	return err
}
v := c.Check(p) // v.Allowed, v.Reason, v.Protected
```

`ProtectedName(name)` is for walks: `fsx` stops at a folder that holds such a name, so a parent of a photo
library cannot be removed either.

## Rules

- Photo libraries are protected with everything under them, whatever the case: `.photoslibrary`,
  `.photolibrary`, `.aplibrary`, and the two Photos leaves behind, `.migratedphotolibrary` and
  `.migratedaplibrary`. They hold originals.
- The one exception is `CheckPhotosCache`: an item of `resources/caches` of a `.photoslibrary` in Pictures.
- Paths are compared without case and across Unicode spellings, as the Mac file system does, and by device and
  inode too, so another spelling or a link does not get past a list.
- A release build has no variable that moves the home or the system root.

## What depends on it

`core/scanner`, `core/plan`, `core/executor`, `core/catalogue`, `core/serve`, `core/helper`, `core/cmd/preen`
and others. To list them: `grep -rl 'preen/core/paths"' core --include='*.go'`.

## Test

```sh
go -C core test -count=1 ./paths
go -C core test -count=1 -tags preentest ./paths
```

The tests that use a temporary home need the `preentest` tag.
